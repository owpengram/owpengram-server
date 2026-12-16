package postgres

import (
	"context"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// TestConcurrentMentionReadsLeaveNoStaleCount reproduces the @ badge that
// stayed in a group after every mention was read: two transactions flip
// different mentions of the same user at once, and the one that waited for the
// other's dialog row lock used to write a count from its older snapshot, which
// still saw the other mention as unread.
func TestConcurrentMentionReadsLeaveNoStaleCount(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)

	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 197, Phone: "+1676" + suffix + "01", FirstName: "RaceOwner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	member, err := users.Create(ctx, domain.User{AccessHash: 198, Phone: "+1676" + suffix + "02", FirstName: "RaceMember"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1::bigint[])", []int64{owner.ID, member.ID})
	})

	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID,
		Title:         "MentionRace " + suffix,
		Megagroup:     true,
		MemberUserIDs: []int64{member.ID},
		Date:          1700001910,
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	channelID := created.Channel.ID
	send := func(randomID int64, date int) int {
		t.Helper()
		sent, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
			UserID:         owner.ID,
			ChannelID:      channelID,
			RandomID:       randomID,
			Message:        "ping member",
			MentionUserIDs: []int64{member.ID},
			Date:           date,
		})
		if err != nil {
			t.Fatalf("send mention: %v", err)
		}
		return sent.Message.ID
	}
	first := send(861001, 1700001911)
	second := send(861002, 1700001912)

	dialogCount := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT unread_mentions_count FROM channel_dialogs WHERE user_id = $1 AND channel_id = $2`, member.ID, channelID).Scan(&n); err != nil {
			t.Fatalf("read dialog count: %v", err)
		}
		return n
	}
	if got := dialogCount(); got != 2 {
		t.Fatalf("unread_mentions_count before reads = %d, want 2", got)
	}

	// First reader flips the first mention and keeps its transaction open, so
	// it holds the member's dialog row lock.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	cleared, err := readChannelMentionsForMessageIDsTx(ctx, tx, member.ID, channelID, []int32{int32(first)})
	if err != nil || len(cleared) != 1 {
		t.Fatalf("first read: cleared=%v err=%v", cleared, err)
	}

	// Second reader flips the other mention through the public path and has to
	// wait for the first one.
	done := make(chan error, 1)
	go func() {
		_, err := channels.ReadChannelMessageContents(ctx, domain.ReadChannelMessageContentsRequest{
			UserID:    member.ID,
			ChannelID: channelID,
			IDs:       []int{second},
		})
		done <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatalf("poll lock waits: %v", err)
		}
		if waiting > 0 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("second read finished without waiting for the first: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("second read never waited for the dialog row lock")
		}
		time.Sleep(20 * time.Millisecond)
	}

	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit first read: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("second read: %v", err)
	}

	var real int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM channel_unread_mentions WHERE user_id = $1 AND channel_id = $2 AND unread`, member.ID, channelID).Scan(&real); err != nil {
		t.Fatalf("count unread mentions: %v", err)
	}
	if real != 0 {
		t.Fatalf("unread mention rows after both reads = %d, want 0", real)
	}
	if got := dialogCount(); got != 0 {
		t.Fatalf("unread_mentions_count after both reads = %d, want 0 (stale count from the waiting reader)", got)
	}
}
