package memory

import (
	"context"
	"time"

	"telesrv/internal/store"
)

type importedAuthorization struct {
	parent          [8]byte
	userID          int64
	parentCreatedAt time.Time
}

// liveImportedLocked mirrors the PostgreSQL liveness predicate: the parent
// login must still be the exact login (same user, same CreatedAt) the import
// was minted from. s.mu must be held.
func (s *AuthorizationStore) liveImportedLocked(id [8]byte) (importedAuthorization, bool) {
	imp, ok := s.imported[id]
	if !ok {
		return importedAuthorization{}, false
	}
	parent, ok := s.m[imp.parent]
	if !ok || parent.UserID != imp.userID || parent.PasswordPending || !parent.CreatedAt.Equal(imp.parentCreatedAt) {
		return importedAuthorization{}, false
	}
	return imp, true
}

// BindImported implements store.ImportedAuthorizationStore.
func (s *AuthorizationStore) BindImported(_ context.Context, authKeyID, parentAuthKeyID [8]byte, userID int64) error {
	if userID == 0 || authKeyID == ([8]byte{}) || parentAuthKeyID == ([8]byte{}) {
		return store.ErrImportParentGone
	}
	s.linkMu.RLock()
	defer s.linkMu.RUnlock()
	// Same precedence as PostgreSQL: a dead parent is reported before a
	// non-permanent importing key.
	keyPermanent := true
	if s.authKeys != nil {
		s.authKeys.mu.RLock()
		key, found := s.authKeys.keys[authKeyID]
		s.authKeys.mu.RUnlock()
		keyPermanent = found && key.ExpiresAt == 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rootID := parentAuthKeyID
	root, ok := s.m[parentAuthKeyID]
	if !ok || root.UserID != userID || root.PasswordPending {
		imp, live := s.liveImportedLocked(parentAuthKeyID)
		if !live || imp.userID != userID {
			return store.ErrImportParentGone
		}
		rootID = imp.parent
		root = s.m[rootID]
	}
	if rootID == authKeyID {
		return nil
	}
	if !keyPermanent {
		return store.ErrAuthKeyNotPermanent
	}
	if s.imported == nil {
		s.imported = make(map[[8]byte]importedAuthorization)
	}
	s.imported[authKeyID] = importedAuthorization{parent: rootID, userID: userID, parentCreatedAt: root.CreatedAt}
	return nil
}

// ImportedUserID implements store.ImportedAuthorizationStore.
func (s *AuthorizationStore) ImportedUserID(_ context.Context, authKeyID [8]byte) (int64, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	imp, ok := s.liveImportedLocked(authKeyID)
	if !ok {
		return 0, false, nil
	}
	return imp.userID, true, nil
}

// DeleteImported implements store.ImportedAuthorizationStore.
func (s *AuthorizationStore) DeleteImported(_ context.Context, authKeyID [8]byte) error {
	s.mu.Lock()
	delete(s.imported, authKeyID)
	s.mu.Unlock()
	return nil
}

// DeleteImportedByParents implements store.ImportedAuthorizationStore.
func (s *AuthorizationStore) DeleteImportedByParents(_ context.Context, parents [][8]byte) ([][8]byte, error) {
	if len(parents) == 0 {
		return nil, nil
	}
	want := make(map[[8]byte]struct{}, len(parents))
	for _, p := range parents {
		want[p] = struct{}{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out [][8]byte
	for id, imp := range s.imported {
		if _, ok := want[imp.parent]; ok {
			delete(s.imported, id)
			out = append(out, id)
		}
	}
	return out, nil
}
