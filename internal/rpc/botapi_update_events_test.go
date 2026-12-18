package rpc

import (
	"testing"
	"time"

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
