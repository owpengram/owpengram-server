package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// TestCountJoinedChannels: the channels_limit count is the user's active
// channel/supergroup memberships -- left channels, deleted channels and
// monoforum (channel Direct Messages) containers do not count.
func TestCountJoinedChannels(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 981, Phone: "+1887" + suffix + "01", FirstName: "JoinedOwner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	member, err := users.Create(ctx, domain.User{AccessHash: 982, Phone: "+1887" + suffix + "02", FirstName: "JoinedMember"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	channels := NewChannelStore(pool)
	var ids []int64
	for i := 0; i < 3; i++ {
		created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
			CreatorUserID: owner.ID, Title: "Joined " + suffix, Broadcast: true, Date: 1700007200 + i,
		})
		if err != nil {
			t.Fatalf("create channel %d: %v", i, err)
		}
		ids = append(ids, created.Channel.ID)
	}
	enabled, err := channels.SetPaidMessagesPrice(ctx, owner.ID, ids[0], 0, true)
	if err != nil {
		t.Fatalf("enable monoforum: %v", err)
	}
	monoID := enabled.Channel.LinkedMonoforumID
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = ANY($1::bigint[])", append(append([]int64(nil), ids...), monoID))
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1::bigint[])", []int64{owner.ID, member.ID})
	})
	count := func(userID int64) int {
		t.Helper()
		n, err := channels.CountJoinedChannels(ctx, userID)
		if err != nil {
			t.Fatalf("CountJoinedChannels: %v", err)
		}
		return n
	}
	if got := count(owner.ID); got != 3 {
		t.Fatalf("owner count = %d, want 3 (monoforum container excluded)", got)
	}
	for _, id := range ids {
		if _, err := channels.JoinChannel(ctx, id, member.ID, 1700007300); err != nil {
			t.Fatalf("join %d: %v", id, err)
		}
	}
	if _, err := channels.SendMonoforumMessage(ctx, domain.SendMonoforumMessageRequest{
		MonoforumID: monoID, SenderUserID: member.ID,
		SavedPeer: domain.Peer{Type: domain.PeerTypeUser, ID: member.ID},
		RandomID:  7811, Message: "dm", Date: 1700007301,
	}); err != nil {
		t.Fatalf("send monoforum message: %v", err)
	}
	if got := count(member.ID); got != 3 {
		t.Fatalf("member count = %d, want 3", got)
	}
	if _, err := channels.LeaveChannel(ctx, ids[1], member.ID, 1700007302); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if got := count(member.ID); got != 2 {
		t.Fatalf("member count after leaving = %d, want 2", got)
	}
	if _, err := pool.Exec(ctx, "UPDATE channels SET deleted = true WHERE id = $1", ids[2]); err != nil {
		t.Fatalf("delete channel: %v", err)
	}
	if got := count(member.ID); got != 1 {
		t.Fatalf("member count after channel deletion = %d, want 1", got)
	}
}
