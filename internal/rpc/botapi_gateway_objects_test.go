package rpc

import (
	"testing"

	"telesrv/internal/domain"
)

func TestBotAPIBroadcastPostIsQueuedAsChannelPost(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, true)
	created, err := fixture.channels.CreateChannel(fixture.ctx, fixture.owner.ID, domain.CreateChannelRequest{
		Title:         "News",
		Broadcast:     true,
		MemberUserIDs: []int64{fixture.bot.ID},
		Date:          20,
	})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	channel := created.Channel
	if !channel.Broadcast || channel.Megagroup {
		t.Fatalf("channel = %+v, want broadcast channel", channel)
	}
	res, err := fixture.channels.SendMessage(fixture.ctx, fixture.owner.ID, domain.SendChannelMessageRequest{
		UserID:              fixture.owner.ID,
		ChannelID:           channel.ID,
		RandomID:            3001,
		Message:             "breaking news",
		PostAuthor:          "Owner",
		SkipRecipientLookup: true,
		Date:                110,
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	fixture.router.enqueueBotAPIChannelMessageUpdateForBots(fixture.ctx, res, []int64{fixture.bot.ID})

	queued, err := fixture.router.deps.BotAPIUpdates.ListBotAPIUpdates(fixture.ctx, fixture.bot.ID, 0, 10)
	if err != nil || len(queued) != 1 {
		t.Fatalf("queued = %+v, %v; want one update", queued, err)
	}
	if queued[0].Kind != domain.BotAPIUpdateChannelPost {
		t.Fatalf("queued kind = %q, want channel_post", queued[0].Kind)
	}

	events, err := fixture.router.BotAPIUpdates(fixture.ctx, fixture.bot.ID, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %+v, %v; want one", events, err)
	}
	msg := events[0].Message
	if events[0].Type != domain.UpdateEventNewMessage || msg.Body != "breaking news" {
		t.Fatalf("event = %+v, want the post as a new message", events[0])
	}
	// A post is sent by the channel itself, not by the admin who wrote it.
	if msg.From != (domain.Peer{Type: domain.PeerTypeChannel, ID: channel.ID}) {
		t.Fatalf("from = %+v, want the channel", msg.From)
	}
	if res.Message.PostAuthor != "" && msg.PostAuthor != res.Message.PostAuthor {
		t.Fatalf("post author = %q, want %q", msg.PostAuthor, res.Message.PostAuthor)
	}
	found := false
	for _, ch := range events[0].Channels {
		if ch.ID == channel.ID && ch.Broadcast && ch.Title == "News" {
			found = true
		}
	}
	if !found {
		t.Fatalf("channels = %+v, want the broadcast channel with its title", events[0].Channels)
	}

	edit := domain.EditChannelMessageResult{Channel: channel, Message: res.Message, Event: domain.ChannelUpdateEvent{Pts: res.Event.Pts + 1}}
	edit.Message.EditDate = 120
	fixture.router.enqueueBotAPIChannelEditMessageUpdate(fixture.ctx, fixture.owner.ID, edit)
	queued, err = fixture.router.deps.BotAPIUpdates.ListBotAPIUpdates(fixture.ctx, fixture.bot.ID, 0, 10)
	if err != nil || len(queued) != 2 || queued[1].Kind != domain.BotAPIUpdateEditedChannelPost {
		t.Fatalf("queued = %+v, %v; want an edited_channel_post after the post", queued, err)
	}
}

func TestBotAPIChannelPostsFollowAllowedUpdates(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, true)
	created, err := fixture.channels.CreateChannel(fixture.ctx, fixture.owner.ID, domain.CreateChannelRequest{
		Title: "News", Broadcast: true, MemberUserIDs: []int64{fixture.bot.ID}, Date: 20,
	})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	if err := fixture.router.BotAPISetAllowedUpdates(fixture.ctx, fixture.bot.ID, []domain.BotAPIUpdateKind{domain.BotAPIUpdateMessage}); err != nil {
		t.Fatalf("BotAPISetAllowedUpdates: %v", err)
	}
	res, err := fixture.channels.SendMessage(fixture.ctx, fixture.owner.ID, domain.SendChannelMessageRequest{
		UserID: fixture.owner.ID, ChannelID: created.Channel.ID, RandomID: 3002, Message: "post", SkipRecipientLookup: true, Date: 111,
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	fixture.router.enqueueBotAPIChannelMessageUpdateForBots(fixture.ctx, res, []int64{fixture.bot.ID})
	queued, err := fixture.router.deps.BotAPIUpdates.ListBotAPIUpdates(fixture.ctx, fixture.bot.ID, 0, 10)
	if err != nil || len(queued) != 0 {
		t.Fatalf("queued = %+v, %v; a bot that asked only for message must not get channel posts", queued, err)
	}
}

func TestBotAPIGroupMessageStaysMessageAndCarriesReply(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, true)
	first, err := fixture.channels.SendMessage(fixture.ctx, fixture.owner.ID, domain.SendChannelMessageRequest{
		UserID: fixture.owner.ID, ChannelID: fixture.channel.ID, RandomID: 4001, Message: "question?", SkipRecipientLookup: true, Date: 130,
	})
	if err != nil {
		t.Fatalf("SendMessage first: %v", err)
	}
	second, err := fixture.channels.SendMessage(fixture.ctx, fixture.owner.ID, domain.SendChannelMessageRequest{
		UserID: fixture.owner.ID, ChannelID: fixture.channel.ID, RandomID: 4002, Message: "/ban", SkipRecipientLookup: true, Date: 131,
		ReplyTo: &domain.MessageReply{MessageID: first.Message.ID},
	})
	if err != nil {
		t.Fatalf("SendMessage reply: %v", err)
	}
	fixture.router.enqueueBotAPIChannelMessageUpdateForBots(fixture.ctx, second, []int64{fixture.bot.ID})
	queued, err := fixture.router.deps.BotAPIUpdates.ListBotAPIUpdates(fixture.ctx, fixture.bot.ID, 0, 10)
	if err != nil || len(queued) != 1 || queued[0].Kind != domain.BotAPIUpdateMessage {
		t.Fatalf("queued = %+v, %v; want a message update for a group", queued, err)
	}
	events, err := fixture.router.BotAPIUpdates(fixture.ctx, fixture.bot.ID, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %+v, %v; want one", events, err)
	}
	reply := events[0].BotAPIReplyTo
	if reply == nil || reply.ID != first.Message.ID || reply.Body != "question?" ||
		reply.From != (domain.Peer{Type: domain.PeerTypeUser, ID: fixture.owner.ID}) {
		t.Fatalf("reply = %+v, want the whole replied message", reply)
	}
	if events[0].Message.From != (domain.Peer{Type: domain.PeerTypeUser, ID: fixture.owner.ID}) {
		t.Fatalf("from = %+v, want the group member", events[0].Message.From)
	}
	ownerFound := false
	for _, u := range events[0].Users {
		if u.ID == fixture.owner.ID && u.FirstName == "Owner" {
			ownerFound = true
		}
	}
	if !ownerFound {
		t.Fatalf("users = %+v, want the replied message's author", events[0].Users)
	}
}

func TestBotAPIPrivateMessageCarriesReply(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, false)
	first, err := fixture.messages.SendPrivateText(fixture.ctx, fixture.owner.ID, domain.SendPrivateTextRequest{
		SenderUserID: fixture.owner.ID, RecipientUserID: fixture.bot.ID, RandomID: 5001, Message: "first", Date: 140,
	})
	if err != nil {
		t.Fatalf("SendPrivateText first: %v", err)
	}
	second, err := fixture.messages.SendPrivateText(fixture.ctx, fixture.owner.ID, domain.SendPrivateTextRequest{
		SenderUserID: fixture.owner.ID, RecipientUserID: fixture.bot.ID, RandomID: 5002, Message: "second", Date: 141,
		ReplyTo: &domain.MessageReply{MessageID: first.SenderMessage.ID},
	})
	if err != nil {
		t.Fatalf("SendPrivateText reply: %v", err)
	}
	fixture.router.enqueueBotAPIPrivateMessageUpdate(fixture.ctx, second)
	events, err := fixture.router.BotAPIUpdates(fixture.ctx, fixture.bot.ID, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %+v, %v; want one", events, err)
	}
	reply := events[0].BotAPIReplyTo
	if reply == nil || reply.Body != "first" || reply.ID != first.RecipientMessage.ID || reply.OwnerUserID != fixture.bot.ID {
		t.Fatalf("reply = %+v, want the bot's copy of the replied message", reply)
	}
}

func TestBotAPIMessageContextLoadsChatAndReply(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, true)
	first, err := fixture.channels.SendMessage(fixture.ctx, fixture.owner.ID, domain.SendChannelMessageRequest{
		UserID: fixture.owner.ID, ChannelID: fixture.channel.ID, RandomID: 6001, Message: "hello", SkipRecipientLookup: true, Date: 150,
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	sent := domain.Message{
		ID: first.Message.ID + 1, OwnerUserID: fixture.bot.ID, Out: true, Date: 151, Body: "hi",
		Peer:    domain.Peer{Type: domain.PeerTypeChannel, ID: fixture.channel.ID},
		From:    domain.Peer{Type: domain.PeerTypeUser, ID: fixture.bot.ID},
		ReplyTo: &domain.MessageReply{MessageID: first.Message.ID},
	}
	event, err := fixture.router.BotAPIMessageContext(fixture.ctx, fixture.bot.ID, sent)
	if err != nil {
		t.Fatalf("BotAPIMessageContext: %v", err)
	}
	if event.BotAPIReplyTo == nil || event.BotAPIReplyTo.Body != "hello" {
		t.Fatalf("reply = %+v, want the replied message", event.BotAPIReplyTo)
	}
	titled := false
	for _, ch := range event.Channels {
		if ch.ID == fixture.channel.ID && ch.Title == "Group1" && ch.Megagroup {
			titled = true
		}
	}
	if !titled {
		t.Fatalf("channels = %+v, want the group with its title", event.Channels)
	}
}
