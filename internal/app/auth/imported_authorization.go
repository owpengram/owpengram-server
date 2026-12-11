package auth

import (
	"context"
	"errors"

	"telesrv/internal/store"
)

var (
	// ErrImportParentGone: the login that minted the auth.exportAuthorization
	// token is no longer a live authorization of that user.
	ErrImportParentGone = store.ErrImportParentGone
	// ErrImportKeyAuthorizedElsewhere: the importing auth key already carries a
	// full login of a different user. The import is not persisted over it.
	ErrImportKeyAuthorizedElsewhere = errors.New("importing auth key is authorized for another user")
	// ErrImportNotPersistent: the authorization store has no durable import
	// support (tests, minimal wiring). The caller keeps its in-memory binding.
	ErrImportNotPersistent = errors.New("imported authorization store unavailable")
)

func (s *Service) importedAuthorizations() (store.ImportedAuthorizationStore, bool) {
	if s == nil || s.auths == nil {
		return nil, false
	}
	imported, ok := s.auths.(store.ImportedAuthorizationStore)
	return imported, ok
}

// ImportAuthorization durably binds authKeyID — the business (permanent) key
// of the connection calling auth.importAuthorization — to userID as a
// secondary key of the login parentAuthKeyID that called
// auth.exportAuthorization. It survives restarts and protects the key from the
// unauthorized-orphan auth key cleanup, but it is not a session of its own: it
// is never listed by ListAuthorizations and it dies with its parent login.
func (s *Service) ImportAuthorization(ctx context.Context, authKeyID, parentAuthKeyID [8]byte, userID int64) error {
	if s == nil || s.users == nil || userID == 0 || authKeyID == ([8]byte{}) {
		return ErrImportParentGone
	}
	u, found, err := s.users.ByID(ctx, userID)
	if err != nil {
		return err
	}
	if !found || systemUserLoginForbidden(u) {
		return ErrSystemUserLoginForbidden
	}
	if s.auths != nil {
		existing, found, err := s.auths.ByAuthKey(ctx, authKeyID)
		if err != nil {
			return err
		}
		if found && !existing.PasswordPending {
			if existing.UserID == userID {
				// The key is already a full login of this user (for example the
				// client imported into its home connection): nothing to add.
				return nil
			}
			return ErrImportKeyAuthorizedElsewhere
		}
	}
	imported, ok := s.importedAuthorizations()
	if !ok {
		return ErrImportNotPersistent
	}
	if err := imported.BindImported(ctx, authKeyID, parentAuthKeyID, userID); err != nil {
		if errors.Is(err, store.ErrAuthKeyNotPermanent) {
			return ErrAuthKeyPermEmpty
		}
		return err
	}
	return nil
}

// importedUserID resolves a live imported (secondary-key) binding.
func (s *Service) importedUserID(ctx context.Context, authKeyID [8]byte) (int64, bool, error) {
	imported, ok := s.importedAuthorizations()
	if !ok {
		return 0, false, nil
	}
	userID, found, err := imported.ImportedUserID(ctx, authKeyID)
	if err != nil || !found {
		return 0, false, err
	}
	u, userFound, err := s.users.ByID(ctx, userID)
	if err != nil {
		return 0, false, err
	}
	if !userFound || systemUserLoginForbidden(u) {
		_ = imported.DeleteImported(ctx, authKeyID)
		return 0, false, nil
	}
	return userID, true, nil
}

// RevokeImportedAuthorizations removes every imported (secondary-key)
// authorization minted from the given parent logins and returns their auth
// keys so the runtime can disconnect them. Called after a parent login was
// logged out or revoked.
func (s *Service) RevokeImportedAuthorizations(ctx context.Context, parents [][8]byte) ([][8]byte, error) {
	imported, ok := s.importedAuthorizations()
	if !ok || len(parents) == 0 {
		return nil, nil
	}
	return imported.DeleteImportedByParents(ctx, parents)
}
