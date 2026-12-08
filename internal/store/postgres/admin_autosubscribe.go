package postgres

import (
	"context"
	"fmt"

	"telesrv/internal/domain"
	"telesrv/internal/store/postgres/sqlcgen"
)

// AutoSubscribeCandidateStore lists the accounts the admin auto-subscribe
// backfill joins into the configured channels.
type AutoSubscribeCandidateStore struct {
	db sqlcgen.DBTX
}

func NewAutoSubscribeCandidateStore(db sqlcgen.DBTX) *AutoSubscribeCandidateStore {
	return &AutoSubscribeCandidateStore{db: db}
}

// AutoSubscribeCandidateUserIDs returns every real account: not a bot, not
// deleted, not a system account, oldest first.
func (s *AutoSubscribeCandidateStore) AutoSubscribeCandidateUserIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.db.Query(ctx, `
SELECT id FROM users
WHERE is_bot = false AND deleted_at IS NULL AND id <> ALL($1::bigint[])
ORDER BY id`, domain.SystemUserIDs())
	if err != nil {
		return nil, fmt.Errorf("list auto-subscribe candidates: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan auto-subscribe candidate: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
