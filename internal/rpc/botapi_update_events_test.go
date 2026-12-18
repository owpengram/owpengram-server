package rpc

import (
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

func botAPITestMemberEvent(chat domain.Peer, actor, subject int64, key string, oldStatus, newStatus domain.BotAPIChatMemberStatus) domain.BotAPIEvent {
	return domain.BotAPIEvent{
		Key: key, Chat: chat, ActorUserID: actor, Date: int(time.Now().Unix()),
		ChatMember: &domain.BotAPIChatMemberUpdate{
			Old: domain.BotAPIChatMemberState{UserID: subject, Status: oldStatus},
			New: domain.BotAPIChatMemberState{UserID: subject, Status: newStatus},
		},
	}
}

func botAPITestEvents(t *testing.T, f botAPIReceiveFixture) []domain.UpdateEvent {
	t.Helper()
	events, err := f.router.BotAPIUpdates(f.ctx, f.bot.ID, 0)
	if err != nil {
		t.Fatalf("BotAPIUpdates: %v", err)
	}
	out := make([]domain.UpdateEvent, 0, len(events))
	for _, event := range events {
		if event.Type == domain.UpdateEventBotAPIEvent {
			out = append(out, event)
		}
	}
	return out
}

func TestBotAPIEventQueueDeliversAndDeduplicates(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	chat := domain.Peer{Type: domain.PeerTypeUser, ID: f.owner.ID}
	event := botAPITestMemberEvent(chat, f.owner.ID, f.bot.ID, "blocked:1", domain.BotAPIChatMemberMember, domain.BotAPIChatMemberKicked)
	if !f.router.enqueueBotAPIEvent(f.ctx, f.bot.ID, domain.BotAPIUpdateMyChatMember, event) {
		t.Fatal("first enqueue was not created")
	}
	if f.router.enqueueBotAPIEvent(f.ctx, f.bot.ID, domain.BotAPIUpdateMyChatMember, event) {
		t.Fatal("replayed event queued twice")
	}
	events := botAPITestEvents(t, f)
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	got := events[0]
	if got.BotAPIEventKind != domain.BotAPIUpdateMyChatMember || got.BotAPIEvent == nil ||
		got.BotAPIEvent.ChatMember.New.Status != domain.BotAPIChatMemberKicked {
		t.Fatalf("event = %+v", got)
	}
	foundOwner := false
	for _, u := range got.Users {
		foundOwner = foundOwner || (u.ID == f.owner.ID && u.FirstName == "Owner")
	}
	if !foundOwner {
		t.Fatalf("event users = %+v, want the actor with names", got.Users)
	}
}

func TestBotAPIEventQueueOptInKindsNeedAllowedUpdates(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	chat := domain.Peer{Type: domain.PeerTypeChannel, ID: f.channel.ID}
	event := botAPITestMemberEvent(chat, f.owner.ID, f.owner.ID, "member:1", domain.BotAPIChatMemberLeft, domain.BotAPIChatMemberMember)
	if f.router.enqueueBotAPIEvent(f.ctx, f.bot.ID, domain.BotAPIUpdateChatMember, event) {
		t.Fatal("chat_member queued without being named in allowed_updates")
	}
	if err := f.router.BotAPISetAllowedUpdates(f.ctx, f.bot.ID, []domain.BotAPIUpdateKind{domain.BotAPIUpdateChatMember}); err != nil {
		t.Fatalf("set allowed: %v", err)
	}
	if !f.router.enqueueBotAPIEvent(f.ctx, f.bot.ID, domain.BotAPIUpdateChatMember, event) {
		t.Fatal("chat_member not queued once allowed")
	}
	other := botAPITestMemberEvent(chat, f.owner.ID, f.bot.ID, "my:1", domain.BotAPIChatMemberMember, domain.BotAPIChatMemberAdministrator)
	if f.router.enqueueBotAPIEvent(f.ctx, f.bot.ID, domain.BotAPIUpdateMyChatMember, other) {
		t.Fatal("my_chat_member queued although allowed_updates names only chat_member")
	}
}

func TestBotAPIEventQueueSkipsStaleInlineQuery(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	stale := domain.BotAPIEvent{
		Key: "q:1", ActorUserID: f.owner.ID, Date: int(time.Now().Add(-time.Minute).Unix()),
		InlineQuery: &domain.BotAPIInlineQuery{QueryID: 1, Query: "x"},
	}
	fresh := domain.BotAPIEvent{
		Key: "q:2", ActorUserID: f.owner.ID, Date: int(time.Now().Unix()),
		InlineQuery: &domain.BotAPIInlineQuery{QueryID: 2, Query: "y"},
	}
	f.router.enqueueBotAPIEvent(f.ctx, f.bot.ID, domain.BotAPIUpdateInlineQuery, stale)
	f.router.enqueueBotAPIEvent(f.ctx, f.bot.ID, domain.BotAPIUpdateInlineQuery, fresh)
	events := botAPITestEvents(t, f)
	if len(events) != 1 || events[0].BotAPIEvent.InlineQuery.QueryID != 2 {
		t.Fatalf("events = %+v, want only the fresh query", events)
	}
}

func TestBotAPIChannelInviteReachesBotAsNewChatMembers(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	other := f.createUser(t, "15550008199")
	if _, err := f.router.onChannelsInviteToChannel(WithUserID(f.ctx, f.owner.ID), &tg.ChannelsInviteToChannelRequest{
		Channel: &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		Users:   []tg.InputUserClass{inputUser(other)},
	}); err != nil {
		t.Fatalf("invite: %v", err)
	}
	events, err := f.router.BotAPIUpdates(f.ctx, f.bot.ID, 0)
	if err != nil {
		t.Fatalf("BotAPIUpdates: %v", err)
	}
	var service *domain.Message
	for i := range events {
		if events[i].Type == domain.UpdateEventNewMessage && events[i].Message.ChannelAction != nil {
			service = &events[i].Message
		}
		if events[i].Type == domain.UpdateEventBotAPIEvent {
			t.Fatalf("a non-admin bot got %s", events[i].BotAPIEventKind)
		}
	}
	if service == nil || service.ChannelAction.Type != domain.ChannelActionChatAddUser ||
		len(service.ChannelAction.UserIDs) != 1 || service.ChannelAction.UserIDs[0] != other.ID {
		t.Fatalf("service message = %+v, events = %+v", service, events)
	}
}

func TestBotAPIBotAddedToGroupGetsMyChatMember(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	created, err := f.channels.CreateMegagroupFromCreateChat(f.ctx, f.owner.ID, domain.CreateChannelRequest{Title: "Group2", Date: 20})
	if err != nil {
		t.Fatalf("create megagroup: %v", err)
	}
	if _, err := f.router.onChannelsInviteToChannel(WithUserID(f.ctx, f.owner.ID), &tg.ChannelsInviteToChannelRequest{
		Channel: &tg.InputChannel{ChannelID: created.Channel.ID, AccessHash: created.Channel.AccessHash},
		Users:   []tg.InputUserClass{inputUser(f.bot)},
	}); err != nil {
		t.Fatalf("invite bot: %v", err)
	}
	events := botAPITestEvents(t, f)
	if len(events) != 1 || events[0].BotAPIEventKind != domain.BotAPIUpdateMyChatMember {
		t.Fatalf("events = %+v, want one my_chat_member", events)
	}
	change := events[0].BotAPIEvent
	if change.Chat != (domain.Peer{Type: domain.PeerTypeChannel, ID: created.Channel.ID}) || change.ActorUserID != f.owner.ID ||
		change.ChatMember.Old.Status != domain.BotAPIChatMemberLeft || change.ChatMember.New.Status != domain.BotAPIChatMemberMember {
		t.Fatalf("my_chat_member = %+v %+v", change, change.ChatMember)
	}
}

func TestBotAPIAdminBotGetsChatMemberWhenAllowed(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	if _, err := f.channels.EditAdmin(f.ctx, f.owner.ID, domain.EditChannelAdminRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, MemberID: f.bot.ID,
		AdminRights: domain.ChannelAdminRights{DeleteMessages: true, InviteUsers: true}, Date: 30,
	}); err != nil {
		t.Fatalf("promote bot: %v", err)
	}
	if err := f.router.BotAPISetAllowedUpdates(f.ctx, f.bot.ID, []domain.BotAPIUpdateKind{domain.BotAPIUpdateChatMember}); err != nil {
		t.Fatalf("allowed: %v", err)
	}
	other := f.createUser(t, "15550008198")
	if _, err := f.router.onChannelsInviteToChannel(WithUserID(f.ctx, f.owner.ID), &tg.ChannelsInviteToChannelRequest{
		Channel: &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		Users:   []tg.InputUserClass{inputUser(other)},
	}); err != nil {
		t.Fatalf("invite: %v", err)
	}
	events := botAPITestEvents(t, f)
	if len(events) != 1 || events[0].BotAPIEventKind != domain.BotAPIUpdateChatMember ||
		events[0].BotAPIEvent.ChatMember.New.UserID != other.ID {
		t.Fatalf("events = %+v, want chat_member for the new member", events)
	}
}

func TestBotAPIPrivateBlockSendsMyChatMember(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	f.router.botAPIPrivateBlockChanged(f.ctx, f.owner.ID, f.bot.ID, true)
	events := botAPITestEvents(t, f)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	change := events[0].BotAPIEvent
	if change.Chat != (domain.Peer{Type: domain.PeerTypeUser, ID: f.owner.ID}) ||
		change.ChatMember.New.Status != domain.BotAPIChatMemberKicked || change.ChatMember.New.UserID != f.bot.ID {
		t.Fatalf("my_chat_member = %+v", change)
	}
}
