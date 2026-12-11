package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appauth "telesrv/internal/app/auth"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/memory"
)

type importAuthHarness struct {
	t              *testing.T
	authKeys       *memory.AuthKeyStore
	authorizations *memory.AuthorizationStore
	users          *memory.UserStore
	authService    *appauth.Service
	userID         int64
	nextMsg        int64
}

func newImportAuthHarness(t *testing.T, permKeys ...[8]byte) *importAuthHarness {
	t.Helper()
	ctx := context.Background()
	h := &importAuthHarness{
		t:              t,
		authKeys:       memory.NewAuthKeyStore(),
		authorizations: memory.NewAuthorizationStore(),
		users:          memory.NewUserStore(),
		nextMsg:        100,
	}
	user, err := h.users.Create(ctx, domain.User{AccessHash: 7, Phone: "15550009101", FirstName: "Import"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	h.userID = user.ID
	for _, id := range permKeys {
		if err := h.authKeys.Save(ctx, store.AuthKeyData{ID: id}); err != nil {
			t.Fatalf("save auth key %x: %v", id, err)
		}
	}
	h.authService = appauth.NewService(h.users, h.authorizations, nil, h.authKeys, nil, "12345")
	return h
}

// router returns a Router with empty process caches over the same durable
// stores: a fresh one is the restart-equivalent.
func (h *importAuthHarness) router() *Router {
	return New(Config{}, Deps{
		Auth:  h.authService,
		Users: appusers.NewService(h.users),
		Files: &fakeFiles{},
	}, zaptest.NewLogger(h.t), clock.System)
}

func (h *importAuthHarness) login(authKeyID [8]byte) {
	h.t.Helper()
	if err := h.authorizations.Bind(context.Background(), domain.Authorization{AuthKeyID: authKeyID, UserID: h.userID}); err != nil {
		h.t.Fatalf("bind login %x: %v", authKeyID, err)
	}
}

func (h *importAuthHarness) dispatch(r *Router, authKeyID [8]byte, req bin.Encoder) (any, error) {
	h.t.Helper()
	var b bin.Buffer
	if err := req.Encode(&b); err != nil {
		h.t.Fatalf("encode %T: %v", req, err)
	}
	h.nextMsg++
	result, err := r.Dispatch(context.Background(), authKeyID, h.nextMsg, &b)
	if err != nil {
		return nil, err
	}
	return dispatchCanonicalValue(result), nil
}

func (h *importAuthHarness) export(r *Router, parent [8]byte) []byte {
	h.t.Helper()
	got, err := h.dispatch(r, parent, &tg.AuthExportAuthorizationRequest{DCID: 2})
	if err != nil {
		h.t.Fatalf("auth.exportAuthorization: %v", err)
	}
	exported, ok := got.(*tg.AuthExportedAuthorization)
	if !ok || exported.ID != h.userID {
		h.t.Fatalf("auth.exportAuthorization = %#v", got)
	}
	return exported.Bytes
}

func (h *importAuthHarness) importOn(r *Router, child [8]byte, token []byte) error {
	h.t.Helper()
	got, err := h.dispatch(r, child, &tg.AuthImportAuthorizationRequest{ID: h.userID, Bytes: token})
	if err != nil {
		return err
	}
	if _, ok := got.(*tg.AuthAuthorization); !ok {
		h.t.Fatalf("auth.importAuthorization = %#v, want *tg.AuthAuthorization", got)
	}
	return nil
}

// authorizedCall is a getFile-style business RPC that requires an authorized key.
func (h *importAuthHarness) authorizedCall(r *Router, authKeyID [8]byte) error {
	_, err := h.dispatch(r, authKeyID, &tg.UploadSaveFilePartRequest{FileID: 1, FilePart: 0, Bytes: []byte{1}})
	return err
}

func TestImportAuthorizationSurvivesRestartAndIsNotASession(t *testing.T) {
	parent := [8]byte{0x81}
	child := [8]byte{0x82}
	h := newImportAuthHarness(t, parent, child)
	h.login(parent)

	r := h.router()
	if err := h.authorizedCall(r, child); !tgerr.Is(err, "AUTH_KEY_UNREGISTERED") {
		t.Fatalf("child before import err=%v, want AUTH_KEY_UNREGISTERED", err)
	}
	if err := h.importOn(r, child, h.export(r, parent)); err != nil {
		t.Fatalf("auth.importAuthorization: %v", err)
	}
	if err := h.authorizedCall(r, child); err != nil {
		t.Fatalf("child after import: %v", err)
	}

	// Restart-equivalent: brand-new Router, nothing cached in process.
	restarted := h.router()
	if err := h.authorizedCall(restarted, child); err != nil {
		t.Fatalf("child after restart: %v, want still authorized", err)
	}

	// The secondary key is not a session of its own.
	list, err := h.authorizations.ListByUser(context.Background(), h.userID)
	if err != nil {
		t.Fatalf("list authorizations: %v", err)
	}
	if len(list) != 1 || list[0].AuthKeyID != parent {
		t.Fatalf("authorizations = %+v, want only the parent login", list)
	}
	got, err := h.dispatch(restarted, parent, &tg.AccountGetAuthorizationsRequest{})
	if err != nil {
		t.Fatalf("account.getAuthorizations: %v", err)
	}
	if auths, ok := got.(*tg.AccountAuthorizations); !ok || len(auths.Authorizations) != 1 {
		t.Fatalf("account.getAuthorizations = %#v, want exactly one session", got)
	}
}

func TestImportAuthorizationRevokedWithParentLogout(t *testing.T) {
	parent := [8]byte{0x91}
	child := [8]byte{0x92}
	h := newImportAuthHarness(t, parent, child)
	h.login(parent)

	r := h.router()
	if err := h.importOn(r, child, h.export(r, parent)); err != nil {
		t.Fatalf("auth.importAuthorization: %v", err)
	}
	if err := h.authorizedCall(r, child); err != nil {
		t.Fatalf("child after import: %v", err)
	}

	if _, err := h.dispatch(r, parent, &tg.AuthLogOutRequest{}); err != nil {
		t.Fatalf("parent auth.logOut: %v", err)
	}
	// Same process: the child's positive cache entry must have been dropped.
	if err := h.authorizedCall(r, child); !tgerr.Is(err, "AUTH_KEY_UNREGISTERED") {
		t.Fatalf("child after parent logout err=%v, want AUTH_KEY_UNREGISTERED", err)
	}
	// And durably.
	if err := h.authorizedCall(h.router(), child); !tgerr.Is(err, "AUTH_KEY_UNREGISTERED") {
		t.Fatalf("child after parent logout + restart err=%v, want AUTH_KEY_UNREGISTERED", err)
	}
	// The protocol key itself stays, so the client gets an RPC-level 401 and
	// re-imports instead of looping on a transport -404.
	if _, found, err := h.authKeys.Get(context.Background(), child); err != nil || !found {
		t.Fatalf("child protocol key found=%v err=%v, want retained", found, err)
	}
	// A token minted before the logout can no longer be imported.
	if err := h.importOn(h.router(), [8]byte{0x93}, signExportAuthToken(h.userID, parent)); !tgerr.Is(err, "DC_ID_INVALID") {
		t.Fatalf("import from logged-out parent err=%v, want DC_ID_INVALID", err)
	}
}

func TestImportAuthorizationRevokedWithParentResetAuthorization(t *testing.T) {
	current := [8]byte{0xa1}
	parent := [8]byte{0xa2}
	child := [8]byte{0xa3}
	h := newImportAuthHarness(t, current, parent, child)
	h.login(current)
	h.login(parent)

	r := h.router()
	if err := h.importOn(r, child, h.export(r, parent)); err != nil {
		t.Fatalf("auth.importAuthorization: %v", err)
	}
	if err := h.authorizedCall(r, child); err != nil {
		t.Fatalf("child after import: %v", err)
	}
	parentAuthz, found, err := h.authorizations.ByAuthKey(context.Background(), parent)
	if err != nil || !found {
		t.Fatalf("parent authorization found=%v err=%v", found, err)
	}
	if _, err := h.dispatch(r, current, &tg.AccountResetAuthorizationRequest{Hash: parentAuthz.Hash}); err != nil {
		t.Fatalf("account.resetAuthorization: %v", err)
	}
	if err := h.authorizedCall(r, child); !tgerr.Is(err, "AUTH_KEY_UNREGISTERED") {
		t.Fatalf("child after parent reset err=%v, want AUTH_KEY_UNREGISTERED", err)
	}
	if err := h.authorizedCall(r, current); err != nil {
		t.Fatalf("resetting session itself: %v, want still authorized", err)
	}
}

func TestImportAuthorizationChildLogoutKeepsParent(t *testing.T) {
	parent := [8]byte{0xb1}
	child := [8]byte{0xb2}
	h := newImportAuthHarness(t, parent, child)
	h.login(parent)

	r := h.router()
	if err := h.importOn(r, child, h.export(r, parent)); err != nil {
		t.Fatalf("auth.importAuthorization: %v", err)
	}
	// TDesktop sends auth.logOut to every guest DC on logout.
	if _, err := h.dispatch(r, child, &tg.AuthLogOutRequest{}); err != nil {
		t.Fatalf("child auth.logOut: %v", err)
	}
	if err := h.authorizedCall(h.router(), child); !tgerr.Is(err, "AUTH_KEY_UNREGISTERED") {
		t.Fatalf("child after its own logout err=%v, want AUTH_KEY_UNREGISTERED", err)
	}
	if err := h.authorizedCall(h.router(), parent); err != nil {
		t.Fatalf("parent after child logout: %v, want still authorized", err)
	}
}

func TestImportAuthorizationFromSecondaryFlattensToRootLogin(t *testing.T) {
	parent := [8]byte{0xc1}
	child := [8]byte{0xc2}
	grandchild := [8]byte{0xc3}
	h := newImportAuthHarness(t, parent, child, grandchild)
	h.login(parent)

	r := h.router()
	if err := h.importOn(r, child, h.export(r, parent)); err != nil {
		t.Fatalf("import child: %v", err)
	}
	// Export from the secondary connection, import on a third key.
	if err := h.importOn(r, grandchild, h.export(r, child)); err != nil {
		t.Fatalf("import grandchild: %v", err)
	}
	if err := h.authorizedCall(h.router(), grandchild); err != nil {
		t.Fatalf("grandchild after restart: %v", err)
	}
	if _, err := h.dispatch(r, parent, &tg.AuthLogOutRequest{}); err != nil {
		t.Fatalf("parent auth.logOut: %v", err)
	}
	for _, id := range [][8]byte{child, grandchild} {
		if err := h.authorizedCall(r, id); !tgerr.Is(err, "AUTH_KEY_UNREGISTERED") {
			t.Fatalf("key %x after root logout err=%v, want AUTH_KEY_UNREGISTERED", id, err)
		}
	}
}

func TestImportAuthorizationOnUnknownKeyKeepsConnectionScopedBinding(t *testing.T) {
	parent := [8]byte{0xd1}
	unsaved := [8]byte{0xd2} // no durable auth_keys row (e.g. unbound temp key)
	h := newImportAuthHarness(t, parent)
	h.login(parent)

	r := h.router()
	if err := h.importOn(r, unsaved, h.export(r, parent)); err != nil {
		t.Fatalf("auth.importAuthorization: %v", err)
	}
	if err := h.authorizedCall(r, unsaved); err != nil {
		t.Fatalf("same-process call after non-durable import: %v", err)
	}
}
