package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// operatorRequest builds a POST to an operator action as the given session,
// with the context requireAuthAPI would have filled in.
func operatorRequest(t *testing.T, path string, body adminUserActionRequest, claims sessionClaims) *http.Request {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal action: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
	ctx := context.WithValue(req.Context(), actorKey{}, claims.Actor)
	ctx = context.WithValue(ctx, claimsKey{}, claims)
	ctx = context.WithValue(ctx, permissionsKey{}, newPanelPermissions(claims.Permissions))
	return req.WithContext(ctx)
}

// The full-access checks run before the command runner, so they are provable
// without a database: an account that can only manage operators is turned
// away from deleting, and from handing out (or taking) full access.
func TestOperatorFullAccessChecksRefuseManagersOnly(t *testing.T) {
	srv := &server{read: &readStore{}}
	manager := sessionClaims{Actor: "mgr", UserID: 7, Epoch: 1, Permissions: []string{permissionAdminsManage}}
	cases := []struct {
		name    string
		path    string
		handler func(http.ResponseWriter, *http.Request)
		body    adminUserActionRequest
	}{
		{"delete", "/api/actions/delete-admin-operator", srv.handleDeleteAdminUserAPI,
			adminUserActionRequest{Reason: "r", ID: 3}},
		{"create with full access", "/api/actions/create-admin-operator", srv.handleCreateAdminUserAPI,
			adminUserActionRequest{Reason: "r", Username: "newroot", Password: "pw", Permissions: []string{permissionAll}}},
		{"grant full access", "/api/actions/set-admin-operator-access", srv.handleUpdateAdminUserAPI,
			adminUserActionRequest{Reason: "r", ID: 7, Permissions: []string{permissionAll}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler(rec, operatorRequest(t, tc.path, tc.body, manager))
			if rec.Code != http.StatusForbidden {
				t.Fatalf("code=%d body=%s, want 403", rec.Code, rec.Body.String())
			}
			var out map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			if out["code"] != "FORBIDDEN" {
				t.Fatalf("body=%v, want code FORBIDDEN", out)
			}
		})
	}
}

// TestDeleteAdminOperatorIntegration drives the delete command end to end
// against Postgres: the guards, the row, the session and the audit trail.
// Like TestGuardManagerRemovalIntegration it empties admin_console_users,
// which verificationReadStore only allows on a database named "*test*".
func TestDeleteAdminOperatorIntegration(t *testing.T) {
	store, pool := verificationReadStore(t)
	key := []byte("0123456789abcdef0123456789abcdef")
	srv := &server{read: store, cfg: uiConfig{SessionKey: key}}
	ctx := context.Background()

	resetTable := func() {
		t.Helper()
		if _, err := pool.Exec(ctx, `TRUNCATE admin_console_users RESTART IDENTITY`); err != nil {
			t.Fatalf("truncate admin_console_users: %v", err)
		}
	}
	resetTable()
	t.Cleanup(resetTable)

	unique := time.Now().UnixNano() & 0x7fffffff
	var commandIDs []string
	t.Cleanup(func() {
		for _, id := range commandIDs {
			_, _ = pool.Exec(context.Background(), `DELETE FROM admin_audit_logs WHERE command_id = $1`, id)
			_, _ = pool.Exec(context.Background(), `DELETE FROM admin_commands WHERE command_id = $1`, id)
		}
	})
	insertOperator := func(name string, permissions []string, enabled bool) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
INSERT INTO admin_console_users (username, password_hash, permissions, enabled)
VALUES ($1, 'not-a-real-hash', $2, $3)
RETURNING id`, name, permissions, enabled).Scan(&id); err != nil {
			t.Fatalf("insert operator: %v", err)
		}
		return id
	}
	claimsFor := func(name string, id int64, permissions []string) sessionClaims {
		return sessionClaims{Actor: name, UserID: id, Epoch: 1, Nonce: "n", Permissions: permissions}
	}
	del := func(as sessionClaims, target int64, confirm bool) (int, map[string]any) {
		t.Helper()
		unique++
		commandID := "test-delete-op-" + strconv.FormatInt(unique, 10)
		if !confirm {
			commandID = "dry-" + commandID
		}
		commandIDs = append(commandIDs, commandID)
		rec := httptest.NewRecorder()
		srv.handleDeleteAdminUserAPI(rec, operatorRequest(t, "/api/actions/delete-admin-operator",
			adminUserActionRequest{CommandID: commandID, Reason: "integration", Confirm: confirm, ID: target}, as))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	exists := func(id int64) bool {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*)::int FROM admin_console_users WHERE id = $1`, id).Scan(&n); err != nil {
			t.Fatalf("count operator: %v", err)
		}
		return n == 1
	}
	all := []string{permissionAll}

	t.Run("self delete is refused", func(t *testing.T) {
		resetTable()
		root := insertOperator("rootop", all, true)
		insertOperator("rootop2", all, true)
		code, out := del(claimsFor("rootop", root, all), root, true)
		if code == http.StatusOK || out["error"] != errCannotDeleteSelf.Error() {
			t.Fatalf("code=%d body=%v, want self-delete refusal", code, out)
		}
		if !exists(root) {
			t.Fatal("operator deleted itself")
		}
	})

	t.Run("last full-access operator is refused even for the built-in login", func(t *testing.T) {
		resetTable()
		root := insertOperator("rootop", all, true)
		builtIn := claimsFor(breakGlassUsername, 0, all)
		code, out := del(builtIn, root, true)
		if code == http.StatusOK || out["error"] != errLastMainAdmin.Error() {
			t.Fatalf("code=%d body=%v, want last-main-admin refusal", code, out)
		}
		if !exists(root) {
			t.Fatal("last main admin was deleted")
		}
	})

	t.Run("last manager is refused", func(t *testing.T) {
		resetTable()
		mgr := insertOperator("mgrop", []string{permissionAdminsManage}, true)
		code, out := del(claimsFor(breakGlassUsername, 0, all), mgr, false)
		if code == http.StatusOK || out["error"] != errLastManagerStanding.Error() {
			t.Fatalf("code=%d body=%v, want last-manager refusal", code, out)
		}
	})

	t.Run("a manager cannot reset a main admin's password", func(t *testing.T) {
		resetTable()
		root := insertOperator("rootop", all, true)
		mgr := insertOperator("mgrop", []string{permissionAdminsManage}, true)
		unique++
		commandID := "test-pw-op-" + strconv.FormatInt(unique, 10)
		commandIDs = append(commandIDs, commandID)
		rec := httptest.NewRecorder()
		srv.handleSetAdminUserPasswordAPI(rec, operatorRequest(t, "/api/actions/set-admin-operator-password",
			adminUserActionRequest{CommandID: commandID, Reason: "integration", Confirm: true, ID: root, Password: "takeover"},
			claimsFor("mgrop", mgr, []string{permissionAdminsManage})))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code == http.StatusOK || out["error"] != errNotMainAdmin.Error() {
			t.Fatalf("code=%d body=%v, want main-admin refusal", rec.Code, out)
		}
	})

	t.Run("delete revokes the session, audits, and frees the name", func(t *testing.T) {
		resetTable()
		root := insertOperator("rootop", all, true)
		victim := insertOperator("victimop", []string{permissionAccountsRead}, true)

		// A live session of the victim, checked through the real gate.
		cookieValue, err := signSession(key, sessionClaims{
			Actor: "victimop", UserID: victim, Epoch: 1, Nonce: "n",
			Exp: time.Now().Add(time.Hour).Unix(), Permissions: []string{permissionAccountsRead},
		})
		if err != nil {
			t.Fatalf("sign session: %v", err)
		}
		gate := srv.scopedRoute(permissionAccountsRead, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		hit := func() *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodGet, "/api/accounts", nil)
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookieValue})
			rec := httptest.NewRecorder()
			gate.ServeHTTP(rec, req)
			return rec
		}
		if rec := hit(); rec.Code != http.StatusNoContent {
			t.Fatalf("session before delete: code=%d, want 204", rec.Code)
		}

		rootClaims := claimsFor("rootop", root, all)
		if code, out := del(rootClaims, victim, false); code != http.StatusOK || out["error"] != nil {
			t.Fatalf("dry run code=%d body=%v", code, out)
		}
		if !exists(victim) {
			t.Fatal("dry run deleted the operator")
		}
		code, out := del(rootClaims, victim, true)
		if code != http.StatusOK || out["error"] != nil {
			t.Fatalf("delete code=%d body=%v", code, out)
		}
		if exists(victim) {
			t.Fatal("operator still exists after delete")
		}

		rec := hit()
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("session after delete: code=%d, want 401", rec.Code)
		}
		if !strings.Contains(rec.Header().Get("Set-Cookie"), sessionCookieName+"=;") {
			t.Fatalf("deleted operator's cookie was not cleared: %q", rec.Header().Get("Set-Cookie"))
		}

		var actor, action, username string
		if err := pool.QueryRow(ctx, `
SELECT actor, action, result->'details'->>'username'
FROM admin_audit_logs
WHERE command_id = $1`, commandIDs[len(commandIDs)-1]).Scan(&actor, &action, &username); err != nil {
			t.Fatalf("load audit row: %v", err)
		}
		if actor != "rootop" || action != "delete-admin-operator" || username != "victimop" {
			t.Fatalf("audit row actor=%q action=%q username=%q", actor, action, username)
		}

		// The name is free again, and the new account is a different id, so
		// the old cookie stays dead.
		reborn := insertOperator("victimop", []string{permissionAccountsRead}, true)
		if reborn == victim {
			t.Fatal("a new operator reused the deleted id")
		}
		if rec := hit(); rec.Code != http.StatusUnauthorized {
			t.Fatalf("old cookie after name reuse: code=%d, want 401", rec.Code)
		}
	})
}
