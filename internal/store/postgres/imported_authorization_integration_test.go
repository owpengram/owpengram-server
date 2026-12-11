package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

func TestImportedAuthorizationLifecyclePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	keys := NewAuthKeyStore(pool)
	auths := NewAuthorizationStore(pool)
	userID := createRevokeTestUser(t, ctx, pool, "imported-authz")

	newKey := func(expiresAt int) [8]byte {
		id := randomUpdateRetentionAuthKey(t)
		if err := keys.Save(ctx, store.AuthKeyData{ID: id, ExpiresAt: expiresAt}); err != nil {
			t.Fatalf("save auth key %x: %v", id, err)
		}
		t.Cleanup(func() { _ = keys.Delete(ctx, id) })
		return id
	}
	parent, child, grandchild := newKey(0), newKey(0), newKey(0)
	tempKey := newKey(int(time.Now().Add(time.Hour).Unix()))
	if err := auths.Bind(ctx, domain.Authorization{AuthKeyID: parent, UserID: userID}); err != nil {
		t.Fatalf("bind parent: %v", err)
	}

	if err := auths.BindImported(ctx, child, parent, userID); err != nil {
		t.Fatalf("bind imported child: %v", err)
	}
	// Restart-equivalent: a fresh store instance resolves the durable binding.
	if got, found, err := NewAuthorizationStore(pool).ImportedUserID(ctx, child); err != nil || !found || got != userID {
		t.Fatalf("imported child user=%d found=%v err=%v, want %d", got, found, err, userID)
	}
	// Idempotent re-import.
	if err := auths.BindImported(ctx, child, parent, userID); err != nil {
		t.Fatalf("re-import child: %v", err)
	}
	// Export from the secondary connection flattens to the root login.
	if err := auths.BindImported(ctx, grandchild, child, userID); err != nil {
		t.Fatalf("bind imported grandchild: %v", err)
	}
	var grandParent int64
	if err := pool.QueryRow(ctx, `SELECT parent_auth_key_id FROM imported_authorizations WHERE auth_key_id = $1`,
		authKeyIDToInt64(grandchild)).Scan(&grandParent); err != nil {
		t.Fatalf("load grandchild parent: %v", err)
	}
	if grandParent != authKeyIDToInt64(parent) {
		t.Fatalf("grandchild parent = %x, want root %x", authKeyIDFromInt64(grandParent), parent)
	}

	// Imports are not sessions.
	list, err := auths.ListByUser(ctx, userID)
	if err != nil {
		t.Fatalf("list authorizations: %v", err)
	}
	if len(list) != 1 || list[0].AuthKeyID != parent {
		t.Fatalf("authorizations = %+v, want only parent", list)
	}

	// Rejections.
	if err := auths.BindImported(ctx, tempKey, parent, userID); !errors.Is(err, store.ErrAuthKeyNotPermanent) {
		t.Fatalf("import on temp key err=%v, want ErrAuthKeyNotPermanent", err)
	}
	if err := auths.BindImported(ctx, randomUpdateRetentionAuthKey(t), parent, userID); !errors.Is(err, store.ErrAuthKeyNotPermanent) {
		t.Fatalf("import on unknown key err=%v, want ErrAuthKeyNotPermanent", err)
	}
	stranger := newKey(0)
	if err := auths.BindImported(ctx, stranger, newKey(0), userID); !errors.Is(err, store.ErrImportParentGone) {
		t.Fatalf("import from unauthorized parent err=%v, want ErrImportParentGone", err)
	}
	if err := auths.BindImported(ctx, stranger, parent, userID+1_000_000_000); !errors.Is(err, store.ErrImportParentGone) {
		t.Fatalf("import for another user err=%v, want ErrImportParentGone", err)
	}
	if err := auths.BindImported(ctx, parent, parent, userID); err != nil {
		t.Fatalf("self import err=%v, want nil no-op", err)
	}

	// Orphan collection keeps live imports and collects a real orphan.
	orphan := newKey(0)
	const retention = 150 * 365 * 24 * time.Hour
	old := time.Now().Add(-200 * 365 * 24 * time.Hour)
	for _, id := range [][8]byte{child, grandchild, orphan} {
		if _, err := pool.Exec(ctx, "UPDATE auth_keys SET created_at = $2, last_used_at = $2 WHERE auth_key_id = $1", authKeyIDToInt64(id), old); err != nil {
			t.Fatalf("age auth key %x: %v", id, err)
		}
	}
	if deleted, err := keys.DeleteOrphaned(ctx, retention, 100, nil); err != nil || deleted != 1 {
		t.Fatalf("orphan delete = %d/%v, want exactly the real orphan", deleted, err)
	}
	for name, id := range map[string][8]byte{"child": child, "grandchild": grandchild} {
		if _, found, err := keys.Revalidate(ctx, id); err != nil || !found {
			t.Fatalf("imported %s key found=%v err=%v, want protected from orphan cleanup", name, found, err)
		}
	}
	if _, found, err := keys.Revalidate(ctx, orphan); err != nil || found {
		t.Fatalf("real orphan found=%v err=%v, want collected", found, err)
	}

	// Revoking the parent makes the imports inert at once (even before the
	// runtime deletes them) and lets their keys age out like any orphan.
	parentAuthz, found, err := auths.ByAuthKey(ctx, parent)
	if err != nil || !found {
		t.Fatalf("load parent authorization found=%v err=%v", found, err)
	}
	if _, found, err := auths.RevokeByHash(ctx, userID, parentAuthz.Hash); err != nil || !found {
		t.Fatalf("revoke parent found=%v err=%v", found, err)
	}
	for name, id := range map[string][8]byte{"child": child, "grandchild": grandchild} {
		if _, found, err := auths.ImportedUserID(ctx, id); err != nil || found {
			t.Fatalf("%s after parent revoke found=%v err=%v, want inert", name, found, err)
		}
	}
	children, err := auths.DeleteImportedByParents(ctx, [][8]byte{parent})
	if err != nil || len(children) != 2 {
		t.Fatalf("delete imports by parent = %x/%v, want child+grandchild", children, err)
	}
	if deleted, err := keys.DeleteOrphaned(ctx, retention, 100, nil); err != nil || deleted != 2 {
		t.Fatalf("orphan delete after revoke = %d/%v, want the two former imports", deleted, err)
	}
}

func TestImportedAuthorizationSupersededByLoginPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	keys := NewAuthKeyStore(pool)
	auths := NewAuthorizationStore(pool)
	userID := createRevokeTestUser(t, ctx, pool, "imported-authz-relogin")
	newKey := func() [8]byte {
		id := randomUpdateRetentionAuthKey(t)
		if err := keys.Save(ctx, store.AuthKeyData{ID: id}); err != nil {
			t.Fatalf("save auth key %x: %v", id, err)
		}
		t.Cleanup(func() { _ = keys.Delete(ctx, id) })
		return id
	}
	parent, child, other := newKey(), newKey(), newKey()
	if err := auths.Bind(ctx, domain.Authorization{AuthKeyID: parent, UserID: userID}); err != nil {
		t.Fatalf("bind parent: %v", err)
	}
	if err := auths.BindImported(ctx, child, parent, userID); err != nil {
		t.Fatalf("bind imported child: %v", err)
	}
	if err := auths.BindImported(ctx, other, parent, userID); err != nil {
		t.Fatalf("bind imported other: %v", err)
	}

	// A full login on the imported key replaces its import.
	if err := auths.Bind(ctx, domain.Authorization{AuthKeyID: child, UserID: userID}); err != nil {
		t.Fatalf("bind child as full login: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*)::int FROM imported_authorizations WHERE auth_key_id = $1`, authKeyIDToInt64(child)).Scan(&count); err != nil || count != 0 {
		t.Fatalf("child import rows = %d err=%v, want 0 after full login", count, err)
	}

	// A new login on the parent key starts a new session: earlier imports go.
	if err := auths.Bind(ctx, domain.Authorization{AuthKeyID: parent, UserID: userID}); err != nil {
		t.Fatalf("re-login parent: %v", err)
	}
	if _, found, err := auths.ImportedUserID(ctx, other); err != nil || found {
		t.Fatalf("import of previous parent login found=%v err=%v, want gone", found, err)
	}
}
