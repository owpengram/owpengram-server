package postgres

import (
	"context"
	"fmt"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/postgres/sqlcgen"
)

// BotAPIRequestStatsStore keeps the per-day Bot API request counters.
type BotAPIRequestStatsStore struct {
	db sqlcgen.DBTX
}

func NewBotAPIRequestStatsStore(db sqlcgen.DBTX) *BotAPIRequestStatsStore {
	return &BotAPIRequestStatsStore{db: db}
}

// AddBotAPIRequestStats adds the counts to the stored rows in one statement.
func (s *BotAPIRequestStatsStore) AddBotAPIRequestStats(ctx context.Context, stats []domain.BotAPIRequestStat) error {
	if len(stats) == 0 {
		return nil
	}
	days := make([]string, 0, len(stats))
	bots := make([]int64, 0, len(stats))
	methods := make([]string, 0, len(stats))
	statuses := make([]int32, 0, len(stats))
	errs := make([]string, 0, len(stats))
	counts := make([]int64, 0, len(stats))
	lasts := make([]time.Time, 0, len(stats))
	for _, st := range stats {
		if st.Count <= 0 {
			continue
		}
		days = append(days, st.Day.UTC().Format("2006-01-02"))
		bots = append(bots, st.BotUserID)
		methods = append(methods, st.Method)
		statuses = append(statuses, int32(st.Status))
		errs = append(errs, st.Error)
		counts = append(counts, st.Count)
		lasts = append(lasts, st.LastAt.UTC())
	}
	if len(days) == 0 {
		return nil
	}
	_, err := s.db.Exec(ctx, `
INSERT INTO bot_api_request_stats AS s (day, bot_user_id, method, status, error, count, last_at)
SELECT d::date, b, m, st, e, c, l
FROM unnest($1::text[], $2::bigint[], $3::text[], $4::int[], $5::text[], $6::bigint[], $7::timestamptz[])
    AS t(d, b, m, st, e, c, l)
ON CONFLICT (day, bot_user_id, method, status, error) DO UPDATE
SET count = s.count + EXCLUDED.count,
    last_at = GREATEST(s.last_at, EXCLUDED.last_at)`,
		days, bots, methods, statuses, errs, counts, lasts)
	if err != nil {
		return fmt.Errorf("add bot api request stats: %w", err)
	}
	return nil
}

// PruneBotAPIRequestStats drops counters for days before cutoff.
func (s *BotAPIRequestStatsStore) PruneBotAPIRequestStats(ctx context.Context, cutoff time.Time) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM bot_api_request_stats WHERE day < $1::date`, cutoff.UTC()); err != nil {
		return fmt.Errorf("prune bot api request stats: %w", err)
	}
	return nil
}
