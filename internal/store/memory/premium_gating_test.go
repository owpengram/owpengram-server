package memory

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

func TestStoryPostingStatsCountsActiveAndRollingWindows(t *testing.T) {
	ctx := context.Background()
	s := NewStoryStore()
	owner := domain.Peer{Type: domain.PeerTypeUser, ID: domain.UserIDSequenceBase + 1}
	other := domain.Peer{Type: domain.PeerTypeUser, ID: domain.UserIDSequenceBase + 2}
	const now = 1_800_000_000
	media := &domain.MessageMedia{Kind: domain.MessageMediaKindPhoto, Photo: &domain.Photo{ID: 77, AccessHash: 7, DCID: 2}}
	create := func(peer domain.Peer, rnd int64, date int) domain.Story {
		t.Helper()
		res, err := s.CreateStory(ctx, domain.StoryCreateRequest{Owner: peer, RandomID: rnd, Date: date, Period: 86400, Media: media})
		if err != nil {
			t.Fatalf("CreateStory: %v", err)
		}
		return res.Story
	}
	// 31 days ago: outside both windows.
	create(owner, 1, now-31*86400)
	// 10 days ago: inside the month only.
	create(owner, 2, now-10*86400)
	// Within the week: three stories, one deleted (still counts as sent).
	create(owner, 3, now-3*86400)
	deleted := create(owner, 4, now-3600)
	create(owner, 5, now-60)
	if _, err := s.DeleteStories(ctx, owner, []int{deleted.ID}, now); err != nil {
		t.Fatalf("DeleteStories: %v", err)
	}
	create(other, 6, now-30)

	stats, err := s.StoryPostingStats(ctx, domain.StoryPostingStatsQuery{Owner: owner, Now: now, WeekLimit: 3, MonthLimit: 5})
	if err != nil {
		t.Fatalf("StoryPostingStats: %v", err)
	}
	if stats.Active != 1 {
		t.Fatalf("active = %d, want 1 (only the newest is unexpired and not deleted)", stats.Active)
	}
	if stats.WeekBlockingDate != now-3*86400 {
		t.Fatalf("week blocking date = %d, want the 3rd newest in the week (%d)", stats.WeekBlockingDate, now-3*86400)
	}
	if stats.MonthBlockingDate != 0 {
		t.Fatalf("month blocking date = %d, want 0 (4 sent in 30 days < 5)", stats.MonthBlockingDate)
	}
	stats, err = s.StoryPostingStats(ctx, domain.StoryPostingStatsQuery{Owner: owner, Now: now, WeekLimit: 4, MonthLimit: 4})
	if err != nil {
		t.Fatalf("StoryPostingStats: %v", err)
	}
	if stats.WeekBlockingDate != 0 || stats.MonthBlockingDate != now-10*86400 {
		t.Fatalf("stats = %+v, want week free and month blocked by the 10-day-old story", stats)
	}
}

func TestTranscribeTrialStoreCountsRollingWeek(t *testing.T) {
	ctx := context.Background()
	s := NewTranscribeTrialStore()
	const user = domain.UserIDSequenceBase + 5
	const now = 1_800_000_000
	const week = domain.TranscribeTrialWindowSeconds

	state, _ := s.TranscribeTrialState(ctx, user, 10, now, 2)
	if !state.Allowed || state.Remaining != 2 {
		t.Fatalf("fresh = %+v", state)
	}
	state, _ = s.RecordTranscribeTrial(ctx, user, 10, now, 2)
	if state.Remaining != 1 || state.UntilDate != now+week {
		t.Fatalf("after first use = %+v", state)
	}
	// The same message again is free.
	state, _ = s.RecordTranscribeTrial(ctx, user, 10, now+10, 2)
	if state.Remaining != 1 {
		t.Fatalf("repeat of the same document spent a use: %+v", state)
	}
	state, _ = s.RecordTranscribeTrial(ctx, user, 11, now+100, 2)
	if state.Remaining != 0 || state.UntilDate != now+week {
		t.Fatalf("after second use = %+v", state)
	}
	state, _ = s.TranscribeTrialState(ctx, user, 12, now+200, 2)
	if state.Allowed {
		t.Fatalf("third document allowed: %+v", state)
	}
	state, _ = s.TranscribeTrialState(ctx, user, 11, now+200, 2)
	if !state.Allowed {
		t.Fatalf("already counted document refused: %+v", state)
	}
	// Other users are independent.
	if other, _ := s.TranscribeTrialState(ctx, user+1, 12, now+200, 2); !other.Allowed || other.Remaining != 2 {
		t.Fatalf("other user = %+v", other)
	}
	// A week after the first use one use comes back.
	state, _ = s.TranscribeTrialState(ctx, user, 12, now+week, 2)
	if !state.Allowed || state.Remaining != 1 || state.UntilDate != now+100+week {
		t.Fatalf("after the window = %+v", state)
	}
	// Re-asking for an expired document counts again.
	state, _ = s.RecordTranscribeTrial(ctx, user, 10, now+week+1, 2)
	if state.Remaining != 0 {
		t.Fatalf("expired document re-counted = %+v, want 0 remaining", state)
	}
}
