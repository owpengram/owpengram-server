package memory

import (
	"context"
	"sort"

	"telesrv/internal/domain"
)

// StoryPostingStats mirrors the PostgreSQL store: active stories, and the
// send date of the story blocking the next one in each rolling window.
// Deleted stories still count against the windows.
func (s *StoryStore) StoryPostingStats(_ context.Context, q domain.StoryPostingStatsQuery) (domain.StoryPostingStats, error) {
	if err := validateStoryPeer(q.Owner); err != nil {
		return domain.StoryPostingStats{}, err
	}
	s.mu.RLock()
	var out domain.StoryPostingStats
	dates := make([]int, 0)
	for _, story := range s.stories {
		if story.Owner != q.Owner {
			continue
		}
		if story.Active(q.Now) {
			out.Active++
		}
		dates = append(dates, story.Date)
	}
	s.mu.RUnlock()
	sort.Sort(sort.Reverse(sort.IntSlice(dates)))
	out.WeekBlockingDate = nthNewestStoryDate(dates, q.Now-domain.StoryWeeklyWindowSeconds, q.WeekLimit)
	out.MonthBlockingDate = nthNewestStoryDate(dates, q.Now-domain.StoryMonthlyWindowSeconds, q.MonthLimit)
	return out, nil
}

// nthNewestStoryDate expects dates sorted newest first.
func nthNewestStoryDate(dates []int, since, n int) int {
	if n <= 0 {
		return 0
	}
	count := 0
	for _, date := range dates {
		if date <= since {
			break
		}
		count++
		if count == n {
			return date
		}
	}
	return 0
}
