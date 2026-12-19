package postgres

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

// wave3-small: a changed auto-delete timer posts messageActionSetMessagesTTL.
func TestChannelHistoryTTLPostsServiceMessagePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 141, Phone: "+1889" + suffix + "01", FirstName: "TTLOwner"})
	if err != nil {
		t.Fatal(err)
	}
	member, err := users.Create(ctx, domain.User{AccessHash: 142, Phone: "+1889" + suffix + "02", FirstName: "TTLMember"})
	if err != nil {
		t.Fatal(err)
	}
	var channelID int64
	t.Cleanup(func() {
		if channelID != 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1::bigint[])", []int64{owner.ID, member.ID})
	})
	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID, Title: "TTL " + suffix, Megagroup: true, MemberUserIDs: []int64{member.ID}, Date: 1700000600,
	})
	if err != nil {
		t.Fatal(err)
	}
	channelID = created.Channel.ID

	if _, err := channels.SetChannelHistoryTTL(ctx, member.ID, channelID, 86400, 1700000601); !errors.Is(err, domain.ErrChannelAdminRequired) {
		t.Fatalf("member set ttl err = %v", err)
	}
	res, err := channels.SetChannelHistoryTTL(ctx, owner.ID, channelID, 86400, 1700000602)
	if err != nil || !res.Changed || res.Channel.TTLPeriod != 86400 || res.Event.Pts == 0 {
		t.Fatalf("set ttl = %+v, %v", res, err)
	}
	if res.Message.Action == nil || res.Message.Action.Type != domain.ChannelActionSetMessagesTTL || res.Message.Action.TTLPeriod != 86400 {
		t.Fatalf("service message = %+v", res.Message)
	}
	history, err := channels.GetChannelMessages(ctx, owner.ID, channelID, []int{res.Message.ID})
	if err != nil || len(history.Messages) != 1 || history.Messages[0].Action == nil || history.Messages[0].Action.TTLPeriod != 86400 {
		t.Fatalf("stored service message = %+v, %v", history.Messages, err)
	}
	again, err := channels.SetChannelHistoryTTL(ctx, owner.ID, channelID, 86400, 1700000603)
	if err != nil || again.Changed || again.Event.Pts != 0 {
		t.Fatalf("unchanged ttl = %+v, %v", again, err)
	}
	if len(again.Recipients) == 0 {
		t.Fatal("no recipients")
	}
}
