package rpc

import (
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave3-small: messages.setHistoryTTL posts messageActionSetMessagesTTL, and
// bots get message_auto_delete_timer_changed.

func waitBotAPIMessageEvent(t *testing.T, f botAPIReceiveFixture, match func(domain.Message) bool) domain.Message {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		events, err := f.router.BotAPIUpdates(f.ctx, f.bot.ID, 0)
		if err != nil {
			t.Fatalf("BotAPIUpdates: %v", err)
		}
		for _, event := range events {
			if event.Type == domain.UpdateEventNewMessage && match(event.Message) {
				return event.Message
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected message did not reach the bot")
	return domain.Message{}
}

func TestSetHistoryTTLPostsServiceMessageInSupergroup(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	ctx := WithUserID(f.ctx, f.owner.ID)
	out, err := f.router.onMessagesSetHistoryTTL(ctx, &tg.MessagesSetHistoryTTLRequest{
		Peer:   &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		Period: 86400,
	})
	if err != nil {
		t.Fatalf("setHistoryTTL: %v", err)
	}
	updates := out.(*tg.Updates)
	found := false
	for _, update := range updates.Updates {
		if u, ok := update.(*tg.UpdateNewChannelMessage); ok {
			if svc, ok := u.Message.(*tg.MessageService); ok {
				if action, ok := svc.Action.(*tg.MessageActionSetMessagesTTL); ok && action.Period == 86400 {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatalf("no messageActionSetMessagesTTL in %+v", updates.Updates)
	}
	msg := waitBotAPIMessageEvent(t, f, func(m domain.Message) bool {
		return m.ChannelAction != nil && m.ChannelAction.Type == domain.ChannelActionSetMessagesTTL
	})
	if msg.ChannelAction.TTLPeriod != 86400 {
		t.Fatalf("bot service message = %+v", msg.ChannelAction)
	}
	info, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, f.chatID())
	if err != nil || info.MessageAutoDeleteTime != 86400 {
		t.Fatalf("getChat message_auto_delete_time = %d, %v", info.MessageAutoDeleteTime, err)
	}

	// Setting the same period again posts nothing new.
	before, _ := f.channels.GetChannel(f.ctx, f.owner.ID, f.channel.ID)
	if _, err := f.router.onMessagesSetHistoryTTL(ctx, &tg.MessagesSetHistoryTTLRequest{
		Peer:   &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		Period: 86400,
	}); err != nil {
		t.Fatalf("setHistoryTTL again: %v", err)
	}
	after, _ := f.channels.GetChannel(f.ctx, f.owner.ID, f.channel.ID)
	if after.Channel.Pts != before.Channel.Pts {
		t.Fatalf("unchanged period moved pts %d -> %d", before.Channel.Pts, after.Channel.Pts)
	}

	// A plain member may not change it.
	member := f.addMember(t, "15550009301")
	_, err = f.router.onMessagesSetHistoryTTL(WithUserID(f.ctx, member.ID), &tg.MessagesSetHistoryTTLRequest{
		Peer:   &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		Period: 0,
	})
	if err == nil {
		t.Fatal("member changed the auto-delete timer")
	}
}

func TestSetHistoryTTLPostsServiceMessageInPrivateChatWithBot(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	out, err := f.router.onMessagesSetHistoryTTL(WithUserID(f.ctx, f.owner.ID), &tg.MessagesSetHistoryTTLRequest{
		Peer:   &tg.InputPeerUser{UserID: f.bot.ID, AccessHash: f.bot.AccessHash},
		Period: 604800,
	})
	if err != nil {
		t.Fatalf("setHistoryTTL: %v", err)
	}
	updates := out.(*tg.Updates)
	found := false
	for _, update := range updates.Updates {
		if u, ok := update.(*tg.UpdateNewMessage); ok {
			if svc, ok := u.Message.(*tg.MessageService); ok {
				if action, ok := svc.Action.(*tg.MessageActionSetMessagesTTL); ok && action.Period == 604800 {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatalf("no messageActionSetMessagesTTL in %+v", updates.Updates)
	}
	msg := waitBotAPIMessageEvent(t, f, func(m domain.Message) bool {
		return m.Media != nil && m.Media.ServiceAction != nil && m.Media.ServiceAction.Kind == domain.MessageServiceActionSetMessagesTTL
	})
	if msg.Media.ServiceAction.TTLPeriod != 604800 || msg.Peer.ID != f.owner.ID {
		t.Fatalf("bot service message = %+v", msg)
	}
}
