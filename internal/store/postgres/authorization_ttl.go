package postgres

import (
	"context"
	"fmt"
	"time"

	"telesrv/internal/domain"
)

// ListInactiveAuthorizations returns sessions whose last activity is older than
// their owner's authorization TTL (account_settings.authorization_ttl_days,
// default domain.DefaultAuthorizationTTLDays), oldest first. Bot accounts are
// skipped: their sessions are not user devices and Telegram never expires them.
func (s *AuthorizationStore) ListInactiveAuthorizations(ctx context.Context, now time.Time, limit int) ([]domain.Authorization, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.db.Query(ctx, `
SELECT a.auth_key_id, a.user_id, a.hash, a.device_model, a.platform, a.created_at, a.active_at
FROM authorizations a
JOIN users u ON u.id = a.user_id
LEFT JOIN account_settings s ON s.user_id = a.user_id
WHERE NOT u.is_bot
  AND a.active_at < $1::timestamptz - make_interval(days => COALESCE(s.authorization_ttl_days, $2))
ORDER BY a.active_at
LIMIT $3`, now, domain.DefaultAuthorizationTTLDays, limit)
	if err != nil {
		return nil, fmt.Errorf("list inactive authorizations: %w", err)
	}
	defer rows.Close()
	var out []domain.Authorization
	for rows.Next() {
		var a domain.Authorization
		var authKeyID int64
		if err := rows.Scan(&authKeyID, &a.UserID, &a.Hash, &a.DeviceModel, &a.Platform, &a.CreatedAt, &a.ActiveAt); err != nil {
			return nil, fmt.Errorf("scan inactive authorization: %w", err)
		}
		a.AuthKeyID = authKeyIDFromInt64(authKeyID)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate inactive authorizations: %w", err)
	}
	return out, nil
}

// TouchAuthorization records activity on a session now (the sweep found it
// still connected).
func (s *AuthorizationStore) TouchAuthorization(ctx context.Context, id [8]byte) error {
	if _, err := s.db.Exec(ctx, `UPDATE authorizations SET active_at = now() WHERE auth_key_id = $1`, authKeyIDToInt64(id)); err != nil {
		return fmt.Errorf("touch authorization: %w", err)
	}
	return nil
}
