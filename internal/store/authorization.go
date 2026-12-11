package store

import (
	"context"
	"errors"

	"telesrv/internal/domain"
)

var ErrAuthorizationStateChanged = errors.New("authorization state changed")

// AuthorizationStore 持久化设备授权（auth_key ↔ user 绑定）。实现见 store/memory（测试替身）、store/postgres。
type AuthorizationStore interface {
	Bind(ctx context.Context, a domain.Authorization) error
	ByAuthKey(ctx context.Context, authKeyID [8]byte) (domain.Authorization, bool, error)
	// UpdateClientInfo 合并更新已绑定授权的客户端元数据，使设备列表与 auth key 协商事实一致。
	UpdateClientInfo(ctx context.Context, authKeyID [8]byte, info domain.AuthKeyClientInfo) error
	ListByUser(ctx context.Context, userID int64) ([]domain.Authorization, error)
	Delete(ctx context.Context, authKeyID [8]byte) error
	DeleteByHash(ctx context.Context, userID, hash int64) (domain.Authorization, bool, error)
	DeleteByUserExcept(ctx context.Context, userID int64, keepAuthKeyID [8]byte) ([]domain.Authorization, error)
	// MarkPasswordPassed 仅在 auth_key 仍属于 expectedUserID 且仍为
	// password_pending 时提升为完全授权，避免旧用户的密码 proof 提升重绑后的账号。
	MarkPasswordPassed(ctx context.Context, authKeyID [8]byte, expectedUserID int64) error
}

// ErrImportParentGone reports that the login an auth.exportAuthorization token
// was minted from is no longer a live authorization of that user (logged out,
// revoked, re-logged-in or moved to another account) by the time the secondary
// key imports it.
var ErrImportParentGone = errors.New("imported authorization parent is gone")

// ImportedAuthorizationStore is the optional durable side of
// auth.exportAuthorization/auth.importAuthorization: a secondary (media/file
// data-center) permanent auth key bound to the same user as a parent login.
//
// An imported authorization is not a session: it never appears in ListByUser,
// carries no update state and is only valid while its parent authorization is
// still the same login (same user, same created_at). Revoking the parent must
// revoke its imports; DeleteImportedByParents returns them so the runtime can
// also disconnect their live connections.
type ImportedAuthorizationStore interface {
	// BindImported binds the permanent key authKeyID to userID as a child of
	// the live login parentAuthKeyID. If parentAuthKeyID is itself an imported
	// key, the binding is attached to its root login. Returns
	// ErrAuthKeyNotPermanent when authKeyID is missing or not permanent and
	// ErrImportParentGone when the parent login is no longer live.
	BindImported(ctx context.Context, authKeyID, parentAuthKeyID [8]byte, userID int64) error
	// ImportedUserID resolves a live imported binding of authKeyID.
	ImportedUserID(ctx context.Context, authKeyID [8]byte) (int64, bool, error)
	// DeleteImported removes the imported binding of authKeyID itself
	// (auth.logOut sent on the secondary connection).
	DeleteImported(ctx context.Context, authKeyID [8]byte) error
	// DeleteImportedByParents removes every imported binding whose parent is
	// one of parents and returns the child auth keys.
	DeleteImportedByParents(ctx context.Context, parents [][8]byte) ([][8]byte, error)
}

// AuthKeyAuthorityLinker is an optional in-process store-composition boundary.
// Implementations whose auth_keys primary and authorization projection live in
// separate in-memory objects can attach them here so Layer writes update both
// under one state transition. Durable stores normally enforce this inside one
// database transaction and do not implement the hook.
type AuthKeyAuthorityLinker interface {
	LinkAuthKeyAuthority(AuthKeyStore)
}
