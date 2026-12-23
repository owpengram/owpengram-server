package publicstats

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"telesrv/internal/domain"
)

// onlineWindow matches the admin Overview's "Online now" and the server's
// own presence TTL: seen in the last five minutes.
const onlineWindow = 5 * time.Minute

// PostgresSource counts straight from the live tables. Both queries are cheap:
// the people count is one pass over users (a few thousand rows on the public
// server, ~3 ms), the messages count two range scans on the message_date
// indexes the statistics collector added.
type PostgresSource struct {
	pool      *pgxpool.Pool
	systemIDs []int64
}

func NewPostgresSource(pool *pgxpool.Pool) *PostgresSource {
	return &PostgresSource{pool: pool, systemIDs: domain.SystemUserIDs()}
}

func (s *PostgresSource) PublicCounts(ctx context.Context, now time.Time) (Counts, error) {
	var c Counts
	var first *time.Time
	if err := s.pool.QueryRow(ctx, `
SELECT count(*),
       count(*) FILTER (WHERE u.last_seen_at > $2),
       min(u.created_at)
FROM users u
WHERE NOT u.is_bot
  AND u.deleted_at IS NULL
  AND u.id <> ALL($1::bigint[])
  AND NOT EXISTS (SELECT 1 FROM account_restrictions r WHERE r.user_id = u.id AND r.frozen)`,
		s.systemIDs, now.Add(-onlineWindow).Unix()).Scan(&c.Users, &c.OnlineNow, &first); err != nil {
		return Counts{}, fmt.Errorf("count people: %w", err)
	}
	if first != nil {
		c.FirstAccount = *first
	}
	if err := s.pool.QueryRow(ctx, `
SELECT
  (SELECT count(*)
   FROM private_messages m JOIN users u ON u.id = m.sender_user_id
   WHERE m.message_date >= $2 AND NOT u.is_bot AND u.id <> ALL($1::bigint[]))
+ (SELECT count(*)
   FROM channel_messages m JOIN users u ON u.id = m.sender_user_id
   WHERE m.message_date >= $2 AND NOT m.deleted AND m.action = '{}'::jsonb
     AND NOT u.is_bot AND u.id <> ALL($1::bigint[]))`,
		s.systemIDs, now.Add(-24*time.Hour).Unix()).Scan(&c.Messages24h); err != nil {
		return Counts{}, fmt.Errorf("count messages: %w", err)
	}
	return c, nil
}
