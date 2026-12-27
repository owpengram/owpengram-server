package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/admin"
)

// Operator accounts are written here rather than through callAdminAPI like the
// domain mutations are, on purpose. They are not a Telegram entity: they are
// the console's own authentication, and routing them through the domain API
// would mean the console cannot fix its own locked-out operators whenever that
// service is unreachable -- exactly when you need to. Reads already go straight
// to Postgres for the same reason, so this keeps one owner for one table.
//
// They do follow the panel's command convention: every mutation is a
// /api/actions/* route that takes a reason, runs as a dry run first and returns
// an admin.CommandResult. Granting somebody the run of the console deserves the
// same "here is what this will do, confirm it" step as freezing an account.
//
// Executions go through runOperatorCommand (admin_command_runner.go), which
// binds the mutation, the admin_commands row and the audit row into one
// transaction, makes command_id idempotent and serialises the last-manager
// guard, so a command cannot half-land in the trail.

// requireAdminsManage is the single gate for every operator-account route, so
// none of them can be registered without it by accident.
func (s *server) requireAdminsManage(next http.Handler) http.Handler {
	return s.scopedRoute(permissionAdminsManage, next)
}

// errAdminUsernameTaken maps the unique-index violation to something the panel
// can show, without leaking the constraint name.
var errAdminUsernameTaken = errors.New("username is already taken")

// errLastManagerStanding guards against an edit that would leave nobody able to
// administer operators. The break-glass credential could still recover it, but
// that is a recovery path, not a thing to walk into by accident.
var errLastManagerStanding = errors.New("this would leave no enabled account able to manage operators")

// errUsernameReserved guards the break-glass name, which authentication
// resolves before the table is consulted.
var errUsernameReserved = errors.New("this username is reserved for the built-in operator")

// The main administrator is an operator whose session holds full access ("*"):
// a named account with the "Full access" toggle on, or the built-in operator
// with its default TELESRV_ADMIN_UI_PERMISSIONS. admins.manage alone is not
// enough for the steps below, because an account that can only manage
// operators must not be able to remove -- or quietly become -- the people
// above it.
var (
	errNotMainAdmin     = errors.New("only an operator with full access can do this")
	errCannotDeleteSelf = errors.New("you cannot delete the account you are signed in with")
	errLastMainAdmin    = errors.New("this is the last enabled operator with full access, so it cannot be removed")
)

// sessionIsMainAdmin reports whether the request's session holds full access.
func sessionIsMainAdmin(ctx context.Context) bool {
	return permissionsFromContext(ctx).Has(permissionAll)
}

// writeForbidden answers in the same shape requirePermission does, so the
// panel shows the refusal the way it shows any other missing right.
func writeForbidden(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusForbidden, map[string]any{
		"error":      err.Error(),
		"code":       "FORBIDDEN",
		"permission": permissionAll,
	})
}

// createAdminConsoleUser inserts a new operator. token_epoch starts at 1; there
// are no sessions to invalidate yet. Kept for the store-level callers and
// integration tests; the routed mutation executes the same write inside
// runOperatorCommand's transaction.
func (s *server) createAdminConsoleUser(ctx context.Context, username, password string, permissions []string, enabled bool) (AdminConsoleUser, error) {
	var q pgxRunner
	if s != nil && s.read != nil {
		q = s.read.pool
	}
	return createAdminConsoleUserOn(ctx, q, username, password, permissions, enabled)
}

// updateAdminConsoleUser changes permissions and/or enabled state. Kept for
// the store-level callers and integration tests; the routed mutation executes
// the same write inside runOperatorCommand's transaction.
func (s *server) updateAdminConsoleUser(ctx context.Context, id int64, permissions []string, enabled bool) (AdminConsoleUser, error) {
	var q pgxRunner
	if s != nil && s.read != nil {
		q = s.read.pool
	}
	return updateAdminConsoleUserOn(ctx, q, id, permissions, enabled)
}

// setAdminConsoleUserPassword replaces the hash and bumps the epoch, so a
// password change signs out whoever was using the old one. Kept for the
// store-level callers and integration tests; the routed mutation executes the
// same write inside runOperatorCommand's transaction.
func (s *server) setAdminConsoleUserPassword(ctx context.Context, id int64, password string) error {
	var q pgxRunner
	if s != nil && s.read != nil {
		q = s.read.pool
	}
	return setAdminConsoleUserPasswordOn(ctx, q, id, password)
}

// guardManagerRemoval refuses an edit that would leave nobody able to manage
// operators. Kept for integration tests that drive it directly off the pool;
// the routed mutation runs guardManagerRemovalTx inside the command
// transaction instead, serialised on the advisory lock.
func (s *server) guardManagerRemoval(ctx context.Context, id int64, permissions []string, enabled bool) error {
	var q pgxRunner
	if s != nil && s.read != nil {
		q = s.read.pool
	}
	return guardManagerRemovalOn(ctx, q, id, permissions, enabled)
}

// validatePermissions refuses anything outside the assignable vocabulary. The
// wildcard is not in that list (see assignablePermissions) but is explicitly
// allowed here too: a named operator can hold "*" the same way the
// break-glass login does, via the "Full access" toggle in the admin panel.
func validatePermissions(permissions []string) error {
	assignable := assignablePermissions()
	for _, p := range permissions {
		if p == permissionAll {
			continue
		}
		found := false
		for _, allowed := range assignable {
			if p == allowed {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("unknown permission %q", p)
		}
	}
	return nil
}

// retiredPermissions are names an older version could assign that no longer
// guard anything (the feature behind them was removed). Saved operator
// accounts may still carry them, so they are dropped quietly on the next save
// instead of making that account impossible to edit with "unknown permission".
var retiredPermissions = map[string]struct{}{
	"donations.manage": {}, // crypto donations, removed 2026-11-30
}

// normalisePermissions trims, de-duplicates and collapses to the wildcard when
// it is present, so "*" plus a list cannot be stored as something that reads
// narrower than it is.
func normalisePermissions(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, retired := retiredPermissions[p]; retired {
			continue
		}
		if p == permissionAll {
			return []string{permissionAll}
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

// --- HTTP surface -----------------------------------------------------------

// adminUserActionRequest carries the panel's usual command envelope alongside
// the operator fields. ID is absent when creating.
type adminUserActionRequest struct {
	CommandID   string   `json:"command_id"`
	Reason      string   `json:"reason"`
	Confirm     bool     `json:"confirm"`
	ID          int64    `json:"id"`
	Username    string   `json:"username"`
	Password    string   `json:"password"`
	Permissions []string `json:"permissions"`
	Enabled     *bool    `json:"enabled"`
}

func (s *server) handleListAdminUsersAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	users, err := s.read.ListAdminConsoleUsers(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var viewerID int64
	if claims, ok := claimsFromContext(r.Context()); ok {
		viewerID = claims.UserID
	}
	// Display only; an unreadable time is shown as "never" rather than
	// failing the whole list.
	systemLastLogin, _ := s.read.operatorLastLogin(r.Context(), breakGlassUsername)
	writeJSON(w, http.StatusOK, map[string]any{
		// Who is looking, so the panel can offer Delete only to a main
		// administrator and never on their own row. Display only: the delete
		// route checks both again.
		"viewer": map[string]any{
			"id":          viewerID,
			"full_access": sessionIsMainAdmin(r.Context()),
		},
		// The built-in operator has no database row, so it would otherwise be
		// invisible here -- a list of who can sign in that omits the account
		// with the most rights is worse than no list. It is reported first and
		// flagged as system; the panel renders it read-only, and every mutation
		// below refuses it anyway.
		"system": map[string]any{
			"username":      breakGlassUsername,
			"permissions":   newPanelPermissions(s.cfg.Permissions).List(),
			"enabled":       true,
			"system":        true,
			"last_login_at": systemLastLogin,
		},
		"rows": users,
		// The vocabulary the panel offers when editing an account, so the list
		// of assignable rights lives in one place instead of being duplicated
		// in the frontend and drifting from what the routes actually check.
		"available_permissions": assignablePermissions(),
	})
}

// handleCreateAdminUserAPI runs as a dry run unless confirmed.
func (s *server) handleCreateAdminUserAPI(w http.ResponseWriter, r *http.Request) {
	var body adminUserActionRequest
	if !s.decodeAdminUserAction(w, r, &body, true) {
		return
	}
	meta := s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "admin-operator-create")
	const action = "create-admin-operator"
	enabled := body.Enabled == nil || *body.Enabled
	permissions := normalisePermissions(body.Permissions)
	username := strings.TrimSpace(body.Username)
	if newPanelPermissions(permissions).Has(permissionAll) && !sessionIsMainAdmin(r.Context()) {
		writeForbidden(w, errNotMainAdmin)
		return
	}
	// Credential-free params: the password is bound into the request envelope
	// only as the fingerprint computed by runOperatorCommand.
	params := map[string]any{"username": username, "permissions": permissions, "enabled": enabled}

	fn := func(ctx context.Context, tx pgx.Tx) (admin.CommandResult, error) {
		// Validate on the dry run too, so "this will fail" is discovered before
		// the operator is asked to confirm rather than after.
		if err := validateAdminUsername(username); err != nil {
			return admin.CommandResult{}, err
		}
		if strings.EqualFold(username, breakGlassUsername) {
			return admin.CommandResult{}, errUsernameReserved
		}
		if err := validateAdminPassword(body.Password); err != nil {
			return admin.CommandResult{}, err
		}
		if err := validatePermissions(permissions); err != nil {
			return admin.CommandResult{}, err
		}
		if meta.DryRun {
			return admin.CommandResult{
				Status: "ok",
				DryRun: true,
				Message: fmt.Sprintf("Would create operator %q with %d permission(s), %s.",
					username, len(permissions), enabledWord(enabled)),
				Details: params,
			}, nil
		}
		user, err := createAdminConsoleUserOn(ctx, tx, username, body.Password, permissions, enabled)
		if err != nil {
			return admin.CommandResult{}, err
		}
		return admin.CommandResult{
			Status:  "ok",
			Message: fmt.Sprintf("Created operator %q.", user.Username),
			Details: map[string]any{"id": user.ID, "username": user.Username, "permissions": user.Permissions, "enabled": user.Enabled},
		}, nil
	}

	result, err := s.runOperatorCommand(r.Context(), meta, action, params, body.Password, fn)
	writeCommandResultAPI(w, result, err)
}

// handleUpdateAdminUserAPI changes rights and/or enabled state, dry run first.
func (s *server) handleUpdateAdminUserAPI(w http.ResponseWriter, r *http.Request) {
	var body adminUserActionRequest
	if !s.decodeAdminUserAction(w, r, &body, true) {
		return
	}
	meta := s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "admin-operator-access")
	const action = "set-admin-operator-access"
	enabled := body.Enabled == nil || *body.Enabled
	permissions := normalisePermissions(body.Permissions)
	params := map[string]any{"id": body.ID, "permissions": permissions, "enabled": enabled}
	mainAdmin := sessionIsMainAdmin(r.Context())
	if newPanelPermissions(permissions).Has(permissionAll) && !mainAdmin {
		writeForbidden(w, errNotMainAdmin)
		return
	}

	fn := func(ctx context.Context, tx pgx.Tx) (admin.CommandResult, error) {
		if body.ID <= 0 {
			return admin.CommandResult{}, errAdminUserNotFound
		}
		if err := validatePermissions(permissions); err != nil {
			return admin.CommandResult{}, err
		}
		// Only a main administrator may change another main administrator:
		// otherwise an account trusted with admins.manage alone could disable
		// or demote the people above it.
		if err := guardFullAccessTarget(ctx, tx, body.ID, mainAdmin); err != nil {
			return admin.CommandResult{}, err
		}
		// The guard runs for the dry run too, and inside the command
		// transaction with the advisory lock when confirmed.
		if err := guardManagerRemovalTx(ctx, tx, body.ID, permissions, enabled); err != nil {
			return admin.CommandResult{}, err
		}
		if meta.DryRun {
			return admin.CommandResult{
				Status: "ok",
				DryRun: true,
				Message: fmt.Sprintf("Would set operator #%d to %d permission(s), %s. Takes effect on their next request.",
					body.ID, len(permissions), enabledWord(enabled)),
				Details: params,
			}, nil
		}
		user, err := updateAdminConsoleUserOn(ctx, tx, body.ID, permissions, enabled)
		if err != nil {
			return admin.CommandResult{}, err
		}
		return admin.CommandResult{
			Status:  "ok",
			Message: fmt.Sprintf("Updated %q. The new access applies from their next request.", user.Username),
			Details: map[string]any{"id": user.ID, "username": user.Username, "permissions": user.Permissions, "enabled": user.Enabled},
		}, nil
	}

	result, err := s.runOperatorCommand(r.Context(), meta, action, params, body.Password, fn)
	writeCommandResultAPI(w, result, err)
}

// handleSetAdminUserPasswordAPI resets a password, dry run first.
func (s *server) handleSetAdminUserPasswordAPI(w http.ResponseWriter, r *http.Request) {
	var body adminUserActionRequest
	if !s.decodeAdminUserAction(w, r, &body, true) {
		return
	}
	meta := s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "admin-operator-password")
	const action = "set-admin-operator-password"
	// The password is never put in Details -- not even back to the operator
	// who just typed it -- so params here carry only the target id.
	params := map[string]any{"id": body.ID}
	mainAdmin := sessionIsMainAdmin(r.Context())

	fn := func(ctx context.Context, tx pgx.Tx) (admin.CommandResult, error) {
		if body.ID <= 0 {
			return admin.CommandResult{}, errAdminUserNotFound
		}
		if err := validateAdminPassword(body.Password); err != nil {
			return admin.CommandResult{}, err
		}
		// Resetting a main administrator's password is taking over their
		// account, so it needs full access too.
		if err := guardFullAccessTarget(ctx, tx, body.ID, mainAdmin); err != nil {
			return admin.CommandResult{}, err
		}
		if meta.DryRun {
			return admin.CommandResult{
				Status:  "ok",
				DryRun:  true,
				Message: fmt.Sprintf("Would set a new password for operator #%d. Their existing sessions would be signed out.", body.ID),
				Details: params,
			}, nil
		}
		if err := setAdminConsoleUserPasswordOn(ctx, tx, body.ID, body.Password); err != nil {
			return admin.CommandResult{}, err
		}
		return admin.CommandResult{
			Status:  "ok",
			Message: fmt.Sprintf("Password changed for operator #%d. Their existing sessions are signed out.", body.ID),
			Details: params,
		}, nil
	}

	result, err := s.runOperatorCommand(r.Context(), meta, action, params, body.Password, fn)
	writeCommandResultAPI(w, result, err)
}

// guardFullAccessTarget refuses a change to an operator holding full access
// unless the acting session holds full access too. It row-locks the target, so
// the answer still holds when the mutation that follows runs.
func guardFullAccessTarget(ctx context.Context, tx pgx.Tx, id int64, actorIsMainAdmin bool) error {
	target, err := adminConsoleUserForUpdateOn(ctx, tx, id)
	if err != nil {
		return err
	}
	if !actorIsMainAdmin && newPanelPermissions(target.Permissions).Has(permissionAll) {
		return errNotMainAdmin
	}
	return nil
}

// handleDeleteAdminUserAPI removes an operator account, dry run first.
//
// Only a main administrator (full access) may do it; admins.manage gets the
// request this far but not further. The account the request is signed in with
// cannot delete itself, and the last enabled full-access account -- like the
// last account able to manage operators -- cannot be deleted at all.
//
// The row is hard-deleted (see deleteAdminConsoleUserOn): that ends its
// sessions on their next request, frees the username for a new operator, and
// leaves the audit trail untouched because it records actors by name. The
// command's own audit row keeps who was deleted -- id, username, rights,
// when it was created -- so the trail still says who that name belonged to.
func (s *server) handleDeleteAdminUserAPI(w http.ResponseWriter, r *http.Request) {
	var body adminUserActionRequest
	if !s.decodeAdminUserAction(w, r, &body, false) {
		return
	}
	if !sessionIsMainAdmin(r.Context()) {
		writeForbidden(w, errNotMainAdmin)
		return
	}
	meta := s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "admin-operator-delete")
	const action = "delete-admin-operator"
	params := map[string]any{"id": body.ID}
	var selfID int64
	if claims, ok := claimsFromContext(r.Context()); ok {
		selfID = claims.UserID
	}

	fn := func(ctx context.Context, tx pgx.Tx) (admin.CommandResult, error) {
		if body.ID <= 0 {
			return admin.CommandResult{}, errAdminUserNotFound
		}
		// The built-in operator has id 0 and no row, so this only ever
		// matches a named account deleting itself.
		if selfID != 0 && selfID == body.ID {
			return admin.CommandResult{}, errCannotDeleteSelf
		}
		target, err := adminConsoleUserForUpdateOn(ctx, tx, body.ID)
		if err != nil {
			return admin.CommandResult{}, err
		}
		if err := guardOperatorDeletionTx(ctx, tx, target); err != nil {
			return admin.CommandResult{}, err
		}
		details := map[string]any{
			"id":            target.ID,
			"username":      target.Username,
			"permissions":   target.Permissions,
			"enabled":       target.Enabled,
			"created_at":    target.CreatedAt,
			"last_login_at": target.LastLoginAt,
		}
		if meta.DryRun {
			return admin.CommandResult{
				Status: "ok",
				DryRun: true,
				Message: fmt.Sprintf("Would delete operator %q (#%d). They are signed out on their next request; their past actions stay in the audit log.",
					target.Username, target.ID),
				Details: details,
			}, nil
		}
		if err := deleteAdminConsoleUserOn(ctx, tx, target.ID); err != nil {
			return admin.CommandResult{}, err
		}
		return admin.CommandResult{
			Status:  "ok",
			Message: fmt.Sprintf("Deleted operator %q (#%d). Their sessions are over; the username is free again.", target.Username, target.ID),
			Details: details,
		}, nil
	}

	result, err := s.runOperatorCommand(r.Context(), meta, action, params, "", fn)
	writeCommandResultAPI(w, result, err)
}

// decodeAdminUserAction shares the store check, body decode and reason
// requirement across the operator mutations.
func (s *server) decodeAdminUserAction(w http.ResponseWriter, r *http.Request, body *adminUserActionRequest, routine bool) bool {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return false
	}
	if err := decodeJSON(r, body); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return false
	}
	// Creating an operator and editing access or a password are routine edits
	// (command_tier.go); deleting one still needs a reason.
	if !routine && strings.TrimSpace(body.Reason) == "" {
		writeAPIError(w, http.StatusBadRequest, "a reason is required")
		return false
	}
	return true
}

func enabledWord(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}
