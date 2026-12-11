package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/store"
)

// liveImportedAuthorizationPredicate is true for an imported_authorizations row
// aliased "i" whose parent login is still the exact login it was imported from.
// Every reader (identity lookup, orphan auth-key collection) must use it, so a
// child whose parent was logged out, revoked or re-logged-in through any path is
// inert even before the runtime deletes it.
const liveImportedAuthorizationPredicate = `EXISTS (
    SELECT 1
    FROM authorizations AS parent
    WHERE parent.auth_key_id = i.parent_auth_key_id
      AND parent.user_id = i.user_id
      AND parent.created_at = i.parent_created_at
      AND NOT parent.password_pending
  )`

// BindImported implements store.ImportedAuthorizationStore.
func (s *AuthorizationStore) BindImported(ctx context.Context, authKeyID, parentAuthKeyID [8]byte, userID int64) error {
	if userID == 0 || authKeyID == ([8]byte{}) || parentAuthKeyID == ([8]byte{}) {
		return store.ErrImportParentGone
	}
	keyID := authKeyIDToInt64(authKeyID)
	parentID := authKeyIDToInt64(parentAuthKeyID)
	// The root is either the parent login itself or, when the exporting
	// connection was already a secondary (imported) key, that key's live root.
	// Flattening keeps revocation a single parent->children step.
	var inserted int
	err := s.db.QueryRow(ctx, `
WITH root AS (
  SELECT r.auth_key_id, r.created_at
  FROM (
    SELECT a.auth_key_id, a.created_at, 0 AS priority
    FROM authorizations AS a
    WHERE a.auth_key_id = $2
      AND a.user_id = $3
      AND NOT a.password_pending
    UNION ALL
    SELECT parent.auth_key_id, parent.created_at, 1 AS priority
    FROM imported_authorizations AS i
    JOIN authorizations AS parent
      ON parent.auth_key_id = i.parent_auth_key_id
     AND parent.user_id = i.user_id
     AND parent.created_at = i.parent_created_at
     AND NOT parent.password_pending
    WHERE i.auth_key_id = $2
      AND i.user_id = $3
  ) AS r
  ORDER BY r.priority
  LIMIT 1
), importing_key AS (
  SELECT k.auth_key_id
  FROM auth_keys AS k
  WHERE k.auth_key_id = $1
    AND k.expires_at = 0
)
INSERT INTO imported_authorizations (auth_key_id, parent_auth_key_id, user_id, parent_created_at)
SELECT importing_key.auth_key_id, root.auth_key_id, $3, root.created_at
FROM importing_key
CROSS JOIN root
WHERE root.auth_key_id <> importing_key.auth_key_id
ON CONFLICT (auth_key_id) DO UPDATE SET
  parent_auth_key_id = EXCLUDED.parent_auth_key_id,
  user_id = EXCLUDED.user_id,
  parent_created_at = EXCLUDED.parent_created_at,
  created_at = now()
RETURNING 1`, keyID, parentID, userID).Scan(&inserted)
	if err == nil {
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("bind imported authorization: %w", err)
	}
	// Nothing was written: classify why for the caller. A dead parent wins over
	// a non-permanent importing key so that the caller's connection-scoped
	// fallback is never granted from a token of a logged-out login.
	var (
		rootID    int64
		rootFound = true
	)
	if err := s.db.QueryRow(ctx, `
SELECT a.auth_key_id
FROM authorizations AS a
WHERE a.auth_key_id = $1 AND a.user_id = $2 AND NOT a.password_pending
UNION ALL
SELECT parent.auth_key_id
FROM imported_authorizations AS i
JOIN authorizations AS parent
  ON parent.auth_key_id = i.parent_auth_key_id
 AND parent.user_id = i.user_id
 AND parent.created_at = i.parent_created_at
 AND NOT parent.password_pending
WHERE i.auth_key_id = $1 AND i.user_id = $2
LIMIT 1`, parentID, userID).Scan(&rootID); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("classify imported authorization parent: %w", err)
		}
		rootFound = false
	}
	if !rootFound {
		return store.ErrImportParentGone
	}
	if rootID == keyID {
		// Importing into the very login that exported it: already authorized.
		return nil
	}
	var expiresAt int
	if err := s.db.QueryRow(ctx, `SELECT expires_at FROM auth_keys WHERE auth_key_id = $1`, keyID).Scan(&expiresAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return store.ErrAuthKeyNotPermanent
		}
		return fmt.Errorf("classify imported authorization key: %w", err)
	}
	if expiresAt != 0 {
		return store.ErrAuthKeyNotPermanent
	}
	// The parent changed between the two statements (concurrent revoke/re-login).
	return store.ErrImportParentGone
}

// ImportedUserID implements store.ImportedAuthorizationStore.
func (s *AuthorizationStore) ImportedUserID(ctx context.Context, authKeyID [8]byte) (int64, bool, error) {
	var userID int64
	err := s.db.QueryRow(ctx, `
SELECT i.user_id
FROM imported_authorizations AS i
WHERE i.auth_key_id = $1
  AND `+liveImportedAuthorizationPredicate, authKeyIDToInt64(authKeyID)).Scan(&userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("get imported authorization: %w", err)
	}
	return userID, true, nil
}

// DeleteImported implements store.ImportedAuthorizationStore.
func (s *AuthorizationStore) DeleteImported(ctx context.Context, authKeyID [8]byte) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM imported_authorizations WHERE auth_key_id = $1`, authKeyIDToInt64(authKeyID)); err != nil {
		return fmt.Errorf("delete imported authorization: %w", err)
	}
	return nil
}

// DeleteImportedByParents implements store.ImportedAuthorizationStore.
func (s *AuthorizationStore) DeleteImportedByParents(ctx context.Context, parents [][8]byte) ([][8]byte, error) {
	if len(parents) == 0 {
		return nil, nil
	}
	ids := make([]int64, 0, len(parents))
	for _, p := range parents {
		ids = append(ids, authKeyIDToInt64(p))
	}
	rows, err := s.db.Query(ctx, `
DELETE FROM imported_authorizations
WHERE parent_auth_key_id = ANY($1::bigint[])
RETURNING auth_key_id`, ids)
	if err != nil {
		return nil, fmt.Errorf("delete imported authorizations by parent: %w", err)
	}
	defer rows.Close()
	var out [][8]byte
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan deleted imported authorization: %w", err)
		}
		out = append(out, authKeyIDFromInt64(id))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deleted imported authorizations: %w", err)
	}
	return out, nil
}
