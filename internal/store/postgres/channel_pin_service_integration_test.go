package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// wave3-small: a channel pin posts "pinned a message" replying to it.
func TestChannelPinPostsServiceMessagePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 151, Phone: "+1887" + suffix + "01", FirstName: "PinOwner"})
	if err != nil {
		t.Fatal(err)
	}
	var channelID int64
	t.Cleanup(func() {
		if channelID != 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", owner.ID)
	})
	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{CreatorUserID: owner.ID, Title: "Pin " + suffix, Megagroup: true, Date: 1700000600})
	if err != nil {
		t.Fatal(err)
	}
	channelID = created.Channel.ID
	sent, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{UserID: owner.ID, ChannelID: channelID, Message: "pin me", Date: 1700000601})
	if err != nil {
		t.Fatal(err)
	}
	res, err := channels.UpdatePinnedMessage(ctx, domain.UpdateChannelPinnedMessageRequest{UserID: owner.ID, ChannelID: channelID, MessageID: sent.Message.ID, Pinned: true, Silent: true, Date: 1700000602})
	if err != nil {
		t.Fatalf("pin: %v", err)
	}
	svc := res.ServiceMessage
	if res.ServiceEvent.Pts <= res.Event.Pts || svc.Action == nil || svc.Action.Type != domain.ChannelActionPinMessage ||
		svc.ReplyTo == nil || svc.ReplyTo.MessageID != sent.Message.ID || !svc.Silent || res.Channel.TopMessageID != svc.ID {
		t.Fatalf("pin result = %+v", res)
	}
	stored, err := channels.GetChannelMessages(ctx, owner.ID, channelID, []int{svc.ID})
	if err != nil || len(stored.Messages) != 1 || stored.Messages[0].ReplyTo == nil || stored.Messages[0].ReplyTo.MessageID != sent.Message.ID {
		t.Fatalf("stored = %+v, %v", stored.Messages, err)
	}
	unpin, err := channels.UpdatePinnedMessage(ctx, domain.UpdateChannelPinnedMessageRequest{UserID: owner.ID, ChannelID: channelID, MessageID: sent.Message.ID, Pinned: false, Date: 1700000603})
	if err != nil || unpin.ServiceEvent.Pts != 0 {
		t.Fatalf("unpin = %+v, %v", unpin, err)
	}
}
