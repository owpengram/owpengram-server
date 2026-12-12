package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// StoryPostingStats returns the counters behind the story posting limits:
// the owner's active stories and, for each rolling window, the send date of
// the story that blocks the next one (0 while under the limit). Deleted
// stories still count against the weekly/monthly limits, as on Telegram:
// deleting a story does not give the post back. stories_owner_sent_date_idx
// serves both lookups.
func (s *StoryStore) StoryPostingStats(ctx context.Context, q domain.StoryPostingStatsQuery) (domain.StoryPostingStats, error) {
	if err := validatePGStoryPeer(q.Owner); err != nil {
		return domain.StoryPostingStats{}, err
	}
	var out domain.StoryPostingStats
	var active int32
	if err := s.db.QueryRow(ctx, `
SELECT count(*)::int4
FROM stories
WHERE owner_peer_type = $1
  AND owner_peer_id = $2
  AND deleted = false
  AND expire_date > $3`, string(q.Owner.Type), q.Owner.ID, int32(q.Now)).Scan(&active); err != nil {
		return domain.StoryPostingStats{}, fmt.Errorf("count active stories: %w", err)
	}
	out.Active = int(active)
	var err error
	if out.WeekBlockingDate, err = s.storyNthNewestSentDate(ctx, q.Owner, q.Now-domain.StoryWeeklyWindowSeconds, q.WeekLimit); err != nil {
		return domain.StoryPostingStats{}, err
	}
	if out.MonthBlockingDate, err = s.storyNthNewestSentDate(ctx, q.Owner, q.Now-domain.StoryMonthlyWindowSeconds, q.MonthLimit); err != nil {
		return domain.StoryPostingStats{}, err
	}
	return out, nil
}

// storyNthNewestSentDate returns the date of the n-th newest story sent after
// since, or 0 when fewer than n were sent.
func (s *StoryStore) storyNthNewestSentDate(ctx context.Context, owner domain.Peer, since, n int) (int, error) {
	if n <= 0 {
		return 0, nil
	}
	var date int32
	err := s.db.QueryRow(ctx, `
SELECT date
FROM stories
WHERE owner_peer_type = $1
  AND owner_peer_id = $2
  AND date > $3
ORDER BY date DESC
OFFSET $4
LIMIT 1`, string(owner.Type), owner.ID, int32(since), int64(n-1)).Scan(&date)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("story posting window: %w", err)
	}
	return int(date), nil
}
