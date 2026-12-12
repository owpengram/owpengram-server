package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

func TestStoryPostingStatsPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	owner, other := createStoryTestUsers(t, ctx, pool)
	store := NewStoryStore(pool)
	ownerPeer := domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}
	otherPeer := domain.Peer{Type: domain.PeerTypeUser, ID: other.ID}
	const now = 1_800_000_000
	upsert := func(peer domain.Peer, id, date int) {
		t.Helper()
		if _, err := store.UpsertStory(ctx, domain.UpsertStoryRequest{Story: domain.Story{
			Owner: peer, ID: id, Date: date, ExpireDate: date + 86400, Public: true,
		}}); err != nil {
			t.Fatalf("upsert story %d: %v", id, err)
		}
	}
	upsert(ownerPeer, 1, now-31*86400) // outside both windows
	upsert(ownerPeer, 2, now-10*86400) // month only
	upsert(ownerPeer, 3, now-3*86400)  // week, expired
	upsert(ownerPeer, 4, now-3600)     // week, deleted below
	upsert(ownerPeer, 5, now-60)       // week, active
	upsert(otherPeer, 1, now-30)
	if _, err := store.DeleteStories(ctx, ownerPeer, []int{4}, now); err != nil {
		t.Fatalf("delete story: %v", err)
	}

	stats, err := store.StoryPostingStats(ctx, domain.StoryPostingStatsQuery{Owner: ownerPeer, Now: now, WeekLimit: 3, MonthLimit: 5})
	if err != nil {
		t.Fatalf("StoryPostingStats: %v", err)
	}
	if stats.Active != 1 {
		t.Fatalf("active = %d, want 1", stats.Active)
	}
	if stats.WeekBlockingDate != now-3*86400 || stats.MonthBlockingDate != 0 {
		t.Fatalf("stats = %+v, want week blocked by the 3-day-old story (deleted ones count) and month free", stats)
	}
	stats, err = store.StoryPostingStats(ctx, domain.StoryPostingStatsQuery{Owner: ownerPeer, Now: now, WeekLimit: 4, MonthLimit: 4})
	if err != nil {
		t.Fatalf("StoryPostingStats: %v", err)
	}
	if stats.WeekBlockingDate != 0 || stats.MonthBlockingDate != now-10*86400 {
		t.Fatalf("stats = %+v, want week free and month blocked by the 10-day-old story", stats)
	}
}

func TestTranscribeTrialStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	user, _ := createStoryTestUsers(t, ctx, pool)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM transcription_trial_uses WHERE user_id = $1`, user.ID)
	})
	s := NewTranscribeTrialStore(pool)
	const now = 1_800_000_000
	const week = domain.TranscribeTrialWindowSeconds

	state, err := s.RecordTranscribeTrial(ctx, user.ID, 10, now, 2)
	if err != nil || state.Remaining != 1 || state.UntilDate != now+week {
		t.Fatalf("first use = %+v, %v", state, err)
	}
	state, err = s.RecordTranscribeTrial(ctx, user.ID, 10, now+5, 2)
	if err != nil || state.Remaining != 1 {
		t.Fatalf("repeat of the same document = %+v, %v want 1 remaining", state, err)
	}
	state, err = s.RecordTranscribeTrial(ctx, user.ID, 11, now+100, 2)
	if err != nil || state.Remaining != 0 {
		t.Fatalf("second use = %+v, %v", state, err)
	}
	if state, _ = s.TranscribeTrialState(ctx, user.ID, 12, now+200, 2); state.Allowed {
		t.Fatalf("third document allowed: %+v", state)
	}
	if state, _ = s.TranscribeTrialState(ctx, user.ID, 11, now+200, 2); !state.Allowed {
		t.Fatalf("counted document refused: %+v", state)
	}
	state, err = s.TranscribeTrialState(ctx, user.ID, 12, now+week, 2)
	if err != nil || !state.Allowed || state.Remaining != 1 || state.UntilDate != now+100+week {
		t.Fatalf("after the window = %+v, %v", state, err)
	}
	// Recording after the window prunes the expired row and re-counts an
	// expired document.
	state, err = s.RecordTranscribeTrial(ctx, user.ID, 10, now+week+1, 2)
	if err != nil || state.Remaining != 0 {
		t.Fatalf("expired document re-counted = %+v, %v", state, err)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM transcription_trial_uses WHERE user_id = $1`, user.ID).Scan(&rows); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if rows != 2 {
		t.Fatalf("rows = %d, want 2 (documents 10 and 11)", rows)
	}
}
