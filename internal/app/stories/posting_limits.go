package stories

import (
	"context"

	"telesrv/internal/domain"
)

// postingStatsStore is implemented by the PostgreSQL and memory story stores.
type postingStatsStore interface {
	StoryPostingStats(ctx context.Context, q domain.StoryPostingStatsQuery) (domain.StoryPostingStats, error)
}

// StoryPostingStats returns the posting-limit counters for a story owner the
// caller may post as. ok=false means the store cannot count (the caller then
// skips the limits rather than guessing).
func (s *Service) StoryPostingStats(ctx context.Context, userID int64, q domain.StoryPostingStatsQuery) (domain.StoryPostingStats, bool, error) {
	if err := s.authorizeStoryOwner(ctx, userID, q.Owner, storyOwnerPost); err != nil {
		return domain.StoryPostingStats{}, false, err
	}
	if s == nil || s.stories == nil {
		return domain.StoryPostingStats{}, false, nil
	}
	counter, ok := s.stories.(postingStatsStore)
	if !ok {
		return domain.StoryPostingStats{}, false, nil
	}
	stats, err := counter.StoryPostingStats(ctx, q)
	return stats, err == nil, err
}
