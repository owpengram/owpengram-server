package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave3-small: pinning in a supergroup posts "pinned a message" (reply_to the
// pinned message) for members and bots (pinned_message); unpinning does not.
func TestChannelPinPostsServiceMessage(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	sent, err := f.channels.SendMessage(f.ctx, f.owner.ID, domain.SendChannelMessageRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, Message: "pin me", RandomID: 9101, Date: 20,
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	ctx := WithUserID(f.ctx, f.owner.ID)
	peer := &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}
	out, err := f.router.onMessagesUpdatePinnedMessage(ctx, &tg.MessagesUpdatePinnedMessageRequest{Peer: peer, ID: sent.Message.ID})
	if err != nil {
		t.Fatalf("pin: %v", err)
	}
	var service *tg.MessageService
	for _, update := range out.(*tg.Updates).Updates {
		if u, ok := update.(*tg.UpdateNewChannelMessage); ok {
			if svc, ok := u.Message.(*tg.MessageService); ok {
				service = svc
			}
		}
	}
	if service == nil {
		t.Fatalf("no service message in %+v", out)
	}
	if _, ok := service.Action.(*tg.MessageActionPinMessage); !ok {
		t.Fatalf("action = %T", service.Action)
	}
	header, ok := service.ReplyTo.(*tg.MessageReplyHeader)
	if !ok || header.ReplyToMsgID != sent.Message.ID {
		t.Fatalf("reply_to = %+v", service.ReplyTo)
	}

	msg := waitBotAPIMessageEvent(t, f, func(m domain.Message) bool {
		return m.ChannelAction != nil && m.ChannelAction.Type == domain.ChannelActionPinMessage
	})
	if msg.ReplyTo == nil || msg.ReplyTo.MessageID != sent.Message.ID {
		t.Fatalf("bot pin message = %+v", msg)
	}
	events, err := f.router.BotAPIUpdates(f.ctx, f.bot.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Message.ChannelAction != nil && event.Message.ChannelAction.Type == domain.ChannelActionPinMessage {
			if event.BotAPIReplyTo == nil || event.BotAPIReplyTo.ID != sent.Message.ID || event.BotAPIReplyTo.Body != "pin me" {
				t.Fatalf("pinned_message = %+v", event.BotAPIReplyTo)
			}
		}
	}

	// Unpinning posts nothing.
	before, _ := f.channels.GetChannel(f.ctx, f.owner.ID, f.channel.ID)
	out, err = f.router.onMessagesUpdatePinnedMessage(ctx, &tg.MessagesUpdatePinnedMessageRequest{Peer: peer, ID: sent.Message.ID, Unpin: true})
	if err != nil {
		t.Fatalf("unpin: %v", err)
	}
	for _, update := range out.(*tg.Updates).Updates {
		if _, ok := update.(*tg.UpdateNewChannelMessage); ok {
			t.Fatalf("unpin posted a message: %+v", out)
		}
	}
	after, _ := f.channels.GetChannel(f.ctx, f.owner.ID, f.channel.ID)
	if after.Channel.TopMessageID != before.Channel.TopMessageID {
		t.Fatalf("unpin moved the top message %d -> %d", before.Channel.TopMessageID, after.Channel.TopMessageID)
	}
}

// The Bot API pinChatMessage goes through the same path.
func TestBotAPIPinChatMessagePostsServiceMessage(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	f.promoteBot(t, allBotAdminRights())
	sent, err := f.channels.SendMessage(f.ctx, f.owner.ID, domain.SendChannelMessageRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, Message: "bot pins me", RandomID: 9102, Date: 20,
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if ok, err := f.router.BotAPIPinChatMessage(f.ctx, f.bot.ID, f.chatID(), sent.Message.ID, true); err != nil || !ok {
		t.Fatalf("pinChatMessage = %v, %v", ok, err)
	}
	history, err := f.channels.GetHistory(f.ctx, f.owner.ID, domain.ChannelHistoryFilter{ChannelID: f.channel.ID, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, msg := range history.Messages {
		if msg.Action != nil && msg.Action.Type == domain.ChannelActionPinMessage && msg.ReplyTo != nil && msg.ReplyTo.MessageID == sent.Message.ID {
			found = msg.Silent && msg.SenderUserID == f.bot.ID
		}
	}
	if !found {
		t.Fatalf("history has no silent pin service message from the bot: %+v", history.Messages)
	}
}
