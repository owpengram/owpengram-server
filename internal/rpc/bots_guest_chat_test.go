package rpc

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/proto"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	botsapp "telesrv/internal/app/bots"
	appchannels "telesrv/internal/app/channels"
	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// wave5-guest: guest mode for bots.

// guestPushSessions records every push to a user.
type guestPushSessions struct {
	*captureSessions
	mu     sync.Mutex
	pushes map[int64][]tg.UpdatesClass
}

func (s *guestPushSessions) PushToUserExceptAuthKeySession(ctx context.Context, userID int64, excludeAuthKeyID [8]byte, excludeSessionID int64, t proto.MessageType, msg tg.UpdatesClass) (int, error) {
	s.mu.Lock()
	s.pushes[userID] = append(s.pushes[userID], msg)
	s.mu.Unlock()
	return s.captureSessions.PushToUserExceptAuthKeySession(ctx, userID, excludeAuthKeyID, excludeSessionID, t, msg)
}

// guestQueries returns the guest chat queries pushed to the user.
func (s *guestPushSessions) guestQueries(userID int64) []*tg.UpdateBotGuestChatQuery {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*tg.UpdateBotGuestChatQuery
	for _, push := range s.pushes[userID] {
		updates, ok := push.(*tg.Updates)
		if !ok {
			continue
		}
		for _, u := range updates.Updates {
			if q, ok := u.(*tg.UpdateBotGuestChatQuery); ok {
				out = append(out, q)
			}
		}
	}
	return out
}

func (s *guestPushSessions) lastGuestPush(userID int64) *tg.Updates {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.pushes[userID]) - 1; i >= 0; i-- {
		if updates, ok := s.pushes[userID][i].(*tg.Updates); ok {
			for _, u := range updates.Updates {
				if _, ok := u.(*tg.UpdateBotGuestChatQuery); ok {
					return updates
				}
			}
		}
	}
	return nil
}

func guestCreatedChannel(t *testing.T, created *tg.MessagesInvitedUsers) *tg.Channel {
	t.Helper()
	for _, chat := range created.Updates.(*tg.Updates).Chats {
		if channel, ok := chat.(*tg.Channel); ok {
			return channel
		}
	}
	t.Fatalf("createChat returned no channel: %#v", created.Updates)
	return nil
}

type guestFixture struct {
	ctx      context.Context
	router   *Router
	sessions *guestPushSessions
	users    *memory.UserStore
	bots     *botsapp.Service
	messages *appmessages.Service
	channels *appchannels.Service
	queries  *memory.BotGuestQueryStore
	alice    domain.User
	bob      domain.User
	guest    domain.User // guest mode on
	plain    domain.User // guest mode off
}

func newGuestFixture(t *testing.T) guestFixture {
	t.Helper()
	ctx := context.Background()
	users := memory.NewUserStore()
	dialogs := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogs)
	botStore := memory.NewBotStore(users)
	bots := botsapp.NewService(users, botStore, messageStore)
	channels := appchannels.NewService(memory.NewChannelStore(), appchannels.WithBotProfileResolver(bots))
	messages := appmessages.NewService(messageStore, dialogs)
	alice, err := users.Create(ctx, domain.User{AccessHash: 7101, Phone: "15550007101", FirstName: "Alice"})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := users.Create(ctx, domain.User{AccessHash: 7102, Phone: "15550007102", FirstName: "Bob"})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := users.Create(ctx, domain.User{AccessHash: 7103, Phone: "15550007103", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	guest, _, err := bots.CreateBot(ctx, owner.ID, "Guest", "guest_helper_bot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bots.SetGuestChat(ctx, guest.ID, true); err != nil {
		t.Fatal(err)
	}
	plain, _, err := bots.CreateBot(ctx, owner.ID, "Plain", "plain_helper_bot")
	if err != nil {
		t.Fatal(err)
	}
	sessions := &guestPushSessions{captureSessions: &captureSessions{}, pushes: map[int64][]tg.UpdatesClass{}}
	queries := memory.NewBotGuestQueryStore()
	router := New(Config{DC: 2}, Deps{
		Users:           appusers.NewService(users),
		Messages:        messages,
		Bots:            bots,
		Channels:        channels,
		BotAPIUpdates:   memory.NewBotAPIUpdateStore(),
		BotGuestQueries: queries,
		Sessions:        sessions,
	}, zaptest.NewLogger(t), clock.System)
	return guestFixture{ctx: ctx, router: router, sessions: sessions, users: users, bots: bots, messages: messages,
		channels: channels, queries: queries, alice: alice, bob: bob, guest: guest, plain: plain}
}

func (f guestFixture) as(user domain.User) context.Context {
	return WithSessionID(WithAuthKeyID(WithUserID(f.ctx, user.ID), [8]byte{byte(user.ID)}), user.ID)
}

func (f guestFixture) send(t *testing.T, from domain.User, peer tg.InputPeerClass, text string, randomID int64) {
	t.Helper()
	if _, err := f.router.onMessagesSendMessage(f.as(from), &tg.MessagesSendMessageRequest{Peer: peer, Message: text, RandomID: randomID}); err != nil {
		t.Fatalf("send %q: %v", text, err)
	}
}

func (f guestFixture) guestEvents(t *testing.T, bot domain.User) []domain.UpdateEvent {
	t.Helper()
	events, err := f.router.BotAPIUpdates(f.ctx, bot.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.UpdateEvent
	for _, event := range events {
		if event.BotAPIEventKind == domain.BotAPIUpdateGuestMessage {
			out = append(out, event)
		}
	}
	return out
}

func guestArticle(text string) *tg.InputBotInlineResult {
	return &tg.InputBotInlineResult{ID: "1", Type: "article", Title: "Answer", SendMessage: &tg.InputBotInlineMessageText{Message: text}}
}

func lastPrivateMessage(t *testing.T, f guestFixture, owner, peer domain.User) domain.Message {
	t.Helper()
	list, err := f.messages.GetHistory(f.ctx, owner.ID, domain.MessageFilter{HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: peer.ID}, Limit: 1})
	if err != nil || len(list.Messages) == 0 {
		t.Fatalf("history of %d with %d: %v %+v", owner.ID, peer.ID, err, list.Messages)
	}
	return list.Messages[0]
}

func TestBotGuestChatPrivateFlow(t *testing.T) {
	f := newGuestFixture(t)
	bobPeer := &tg.InputPeerUser{UserID: f.bob.ID, AccessHash: f.bob.AccessHash}
	f.send(t, f.alice, bobPeer, "hello bob", 501)
	f.send(t, f.bob, &tg.InputPeerUser{UserID: f.alice.ID, AccessHash: f.alice.AccessHash}, "hi alice", 502)
	f.send(t, f.alice, bobPeer, "@guest_helper_bot what is 2+2? and @plain_helper_bot", 503)
	calling := lastPrivateMessage(t, f, f.alice, f.bob)

	queries := f.sessions.guestQueries(f.guest.ID)
	if len(queries) != 1 {
		t.Fatalf("guest bot got %d queries, want 1", len(queries))
	}
	if got := f.sessions.guestQueries(f.plain.ID); len(got) != 0 {
		t.Fatalf("bot without guest mode got %d queries", len(got))
	}
	query := queries[0]
	msg, ok := query.Message.(*tg.Message)
	if !ok || msg.Message != calling.Body || msg.Out {
		t.Fatalf("query message = %#v, want incoming calling message", query.Message)
	}
	if from, _ := msg.FromID.(*tg.PeerUser); from == nil || from.UserID != f.alice.ID {
		t.Fatalf("query message from = %#v, want alice", msg.FromID)
	}
	if peer, _ := msg.PeerID.(*tg.PeerUser); peer == nil || peer.UserID != f.bob.ID {
		t.Fatalf("query message peer = %#v, want bob", msg.PeerID)
	}
	if _, ok := query.GetReferenceMessages(); ok {
		t.Fatalf("query without reply has reference messages")
	}
	push := f.sessions.lastGuestPush(f.guest.ID)
	seen := map[int64]bool{}
	for _, u := range push.Users {
		if user, ok := u.(*tg.User); ok {
			seen[user.ID] = true
		}
	}
	if !seen[f.alice.ID] || !seen[f.bob.ID] {
		t.Fatalf("query users = %v, want alice and bob", seen)
	}

	events := f.guestEvents(t, f.guest)
	if len(events) != 1 {
		t.Fatalf("guest_message updates = %d, want 1", len(events))
	}
	event := events[0]
	if event.BotAPIEvent.GuestQuery.QueryID != query.QueryID || event.Message.Body != calling.Body ||
		event.Message.From.ID != f.alice.ID || event.Message.Peer.ID != f.bob.ID || event.Message.Out {
		t.Fatalf("guest_message = %+v / %+v", event.BotAPIEvent.GuestQuery, event.Message)
	}
	if len(f.guestEvents(t, f.plain)) != 0 {
		t.Fatalf("bot without guest mode got a guest_message")
	}

	// A user cannot answer, and an unknown query id is refused.
	if _, err := f.router.onMessagesSetBotGuestChatResult(f.as(f.alice), &tg.MessagesSetBotGuestChatResultRequest{QueryID: query.QueryID, Result: guestArticle("x")}); !tgerr.Is(err, "USER_BOT_REQUIRED") {
		t.Fatalf("user answer err = %v, want USER_BOT_REQUIRED", err)
	}
	if _, err := f.router.onMessagesSetBotGuestChatResult(f.as(f.plain), &tg.MessagesSetBotGuestChatResultRequest{QueryID: query.QueryID, Result: guestArticle("x")}); !tgerr.Is(err, "QUERY_ID_INVALID") {
		t.Fatalf("other bot answer err = %v, want QUERY_ID_INVALID", err)
	}

	id, err := f.router.onMessagesSetBotGuestChatResult(f.as(f.guest), &tg.MessagesSetBotGuestChatResultRequest{QueryID: query.QueryID, Result: guestArticle("4")})
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if _, ok := id.(*tg.InputBotInlineMessageID64); !ok {
		t.Fatalf("answer id = %#v", id)
	}

	for _, viewer := range []struct{ owner, peer domain.User }{{f.alice, f.bob}, {f.bob, f.alice}} {
		answer := lastPrivateMessage(t, f, viewer.owner, viewer.peer)
		if answer.Body != "4" || answer.From.ID != f.guest.ID || answer.ViaBotID != f.guest.ID || answer.GuestBotCaller() != f.alice.ID {
			t.Fatalf("answer in %d's box = %+v", viewer.owner.ID, answer)
		}
		if answer.ReplyTo == nil || answer.ReplyTo.MessageID == 0 {
			t.Fatalf("answer in %d's box does not reply to the calling message", viewer.owner.ID)
		}
		projected, ok := tgMessage(answer).(*tg.Message)
		if !ok || projected.Out {
			t.Fatalf("projected answer = %#v", projected)
		}
		via, ok := projected.GetGuestchatViaFrom()
		if user, _ := via.(*tg.PeerUser); !ok || user == nil || user.UserID != f.alice.ID {
			t.Fatalf("guestchat_via_from = %#v, want alice", via)
		}
		if _, ok := projected.GetViaBotID(); ok {
			t.Fatalf("guest answer has via_bot_id")
		}
		if from, _ := projected.FromID.(*tg.PeerUser); from == nil || from.UserID != f.guest.ID {
			t.Fatalf("guest answer from = %#v, want the bot", projected.FromID)
		}
	}
	if answer := lastPrivateMessage(t, f, f.alice, f.bob); answer.ReplyTo.MessageID != calling.ID {
		t.Fatalf("answer replies to %d, want %d", answer.ReplyTo.MessageID, calling.ID)
	}

	// Single use.
	if _, err := f.router.onMessagesSetBotGuestChatResult(f.as(f.guest), &tg.MessagesSetBotGuestChatResultRequest{QueryID: query.QueryID, Result: guestArticle("again")}); !tgerr.Is(err, "QUERY_ID_INVALID") {
		t.Fatalf("second answer err = %v, want QUERY_ID_INVALID", err)
	}
	if _, err := f.router.BotAPIAnswerGuestQuery(f.ctx, f.guest.ID, query.QueryID, domain.BotInlineResult{ID: "1", Type: "article", Message: "again"}); !tgerr.Is(err, "QUERY_ID_INVALID") {
		t.Fatalf("second Bot API answer err = %v, want QUERY_ID_INVALID", err)
	}
	// The answer itself mentions nobody and calls no guest bot.
	if got := len(f.sessions.guestQueries(f.guest.ID)); got != 1 {
		t.Fatalf("guest bot got %d queries after answering, want 1", got)
	}
}

func TestBotGuestChatReplyIsReferenced(t *testing.T) {
	f := newGuestFixture(t)
	f.send(t, f.bob, &tg.InputPeerUser{UserID: f.alice.ID, AccessHash: f.alice.AccessHash}, "the question", 601)
	question := lastPrivateMessage(t, f, f.alice, f.bob)
	if _, err := f.router.onMessagesSendMessage(f.as(f.alice), &tg.MessagesSendMessageRequest{
		Peer:     &tg.InputPeerUser{UserID: f.bob.ID, AccessHash: f.bob.AccessHash},
		Message:  "@guest_helper_bot answer this",
		RandomID: 602,
		ReplyTo:  &tg.InputReplyToMessage{ReplyToMsgID: question.ID},
	}); err != nil {
		t.Fatal(err)
	}
	queries := f.sessions.guestQueries(f.guest.ID)
	if len(queries) != 1 {
		t.Fatalf("queries = %d", len(queries))
	}
	refs, ok := queries[0].GetReferenceMessages()
	if !ok || len(refs) != 1 {
		t.Fatalf("reference messages = %#v", refs)
	}
	if ref, _ := refs[0].(*tg.Message); ref == nil || ref.Message != "the question" {
		t.Fatalf("reference message = %#v", refs[0])
	}
	events := f.guestEvents(t, f.guest)
	if len(events) != 1 || events[0].BotAPIReplyTo == nil || events[0].BotAPIReplyTo.Body != "the question" {
		t.Fatalf("guest_message reply = %+v", events)
	}
}

func TestBotGuestChatGroupFlow(t *testing.T) {
	f := newGuestFixture(t)
	created, err := f.router.onMessagesCreateChat(f.as(f.alice), &tg.MessagesCreateChatRequest{
		Users: []tg.InputUserClass{&tg.InputUser{UserID: f.bob.ID, AccessHash: f.bob.AccessHash}},
		Title: "Guest group",
	})
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}
	channel := guestCreatedChannel(t, created)
	input := &tg.InputChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash}
	peer := &tg.InputPeerChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash}
	if _, err := f.router.onChannelsToggleSlowMode(f.as(f.alice), &tg.ChannelsToggleSlowModeRequest{Channel: input, Seconds: 60}); err != nil {
		t.Fatalf("slow mode: %v", err)
	}

	f.send(t, f.bob, peer, "@guest_helper_bot summarize please", 701)
	queries := f.sessions.guestQueries(f.guest.ID)
	if len(queries) != 1 {
		t.Fatalf("queries = %d, want 1", len(queries))
	}
	msg, ok := queries[0].Message.(*tg.Message)
	if !ok || msg.Message != "@guest_helper_bot summarize please" || msg.Out {
		t.Fatalf("query message = %#v", queries[0].Message)
	}
	if p, _ := msg.PeerID.(*tg.PeerChannel); p == nil || p.ChannelID != channel.ID {
		t.Fatalf("query peer = %#v", msg.PeerID)
	}
	push := f.sessions.lastGuestPush(f.guest.ID)
	if len(push.Chats) != 1 {
		t.Fatalf("query chats = %d, want the group", len(push.Chats))
	}
	events := f.guestEvents(t, f.guest)
	if len(events) != 1 || events[0].Message.Peer.ID != channel.ID || events[0].Message.From.ID != f.bob.ID {
		t.Fatalf("guest_message = %+v", events)
	}

	// The bot cannot read the group.
	if _, err := f.channels.GetHistory(f.ctx, f.guest.ID, domain.ChannelHistoryFilter{ChannelID: channel.ID, Limit: 10}); err == nil {
		t.Fatalf("guest bot read the group history")
	}

	// Bob is in slow mode, but the bot's answer is not Bob's own message.
	inlineID, err := f.router.BotAPIAnswerGuestQuery(f.ctx, f.guest.ID, queries[0].QueryID,
		domain.BotInlineResult{ID: "1", Type: "article", Message: "Here is the summary"})
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if inlineID.OwnerID != channel.ID || inlineID.ID <= 0 || inlineID.AccessHash == 0 {
		t.Fatalf("inline id = %+v", inlineID)
	}
	history, err := f.channels.GetMessages(f.ctx, f.alice.ID, channel.ID, []int{inlineID.ID})
	if err != nil || len(history.Messages) != 1 {
		t.Fatalf("answer lookup: %v %+v", err, history.Messages)
	}
	answer := history.Messages[0]
	if answer.Body != "Here is the summary" || answer.From.ID != f.guest.ID || answer.SenderUserID != f.bob.ID ||
		answer.GuestBotCaller() != f.bob.ID || answer.ReplyTo == nil || answer.ReplyTo.MessageID != msg.ID {
		t.Fatalf("answer = %+v", answer)
	}
	for _, viewer := range []domain.User{f.alice, f.bob} {
		projected, ok := tgChannelMessage(viewer.ID, answer).(*tg.Message)
		if !ok || projected.Out {
			t.Fatalf("answer for %d = %#v", viewer.ID, projected)
		}
		via, _ := projected.GetGuestchatViaFrom()
		if user, _ := via.(*tg.PeerUser); user == nil || user.UserID != f.bob.ID {
			t.Fatalf("guestchat_via_from for %d = %#v, want bob", viewer.ID, via)
		}
		if from, _ := projected.FromID.(*tg.PeerUser); from == nil || from.UserID != f.guest.ID {
			t.Fatalf("from for %d = %#v, want the bot", viewer.ID, projected.FromID)
		}
	}
	// Bob's own slow mode window is untouched by the answer: his next message
	// is still refused.
	if _, err := f.router.onMessagesSendMessage(f.as(f.bob), &tg.MessagesSendMessageRequest{Peer: peer, Message: "next", RandomID: 702}); err == nil || !strings.Contains(err.Error(), "SLOWMODE_WAIT") {
		t.Fatalf("bob's next message err = %v, want SLOWMODE_WAIT", err)
	}
	if _, err := f.router.BotAPIAnswerGuestQuery(f.ctx, f.guest.ID, queries[0].QueryID,
		domain.BotInlineResult{ID: "1", Type: "article", Message: "again"}); !tgerr.Is(err, "QUERY_ID_INVALID") {
		t.Fatalf("second answer err = %v, want QUERY_ID_INVALID", err)
	}
}

func TestBotGuestChatNotCalled(t *testing.T) {
	f := newGuestFixture(t)
	created, err := f.router.onMessagesCreateChat(f.as(f.alice), &tg.MessagesCreateChatRequest{
		Users: []tg.InputUserClass{
			&tg.InputUser{UserID: f.bob.ID, AccessHash: f.bob.AccessHash},
			&tg.InputUser{UserID: f.guest.ID, AccessHash: f.guest.AccessHash},
		},
		Title: "Member bot",
	})
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}
	channel := guestCreatedChannel(t, created)
	f.send(t, f.bob, &tg.InputPeerChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash}, "@guest_helper_bot you are a member", 801)
	// Saved Messages and the chat with the bot itself are no guest chats.
	f.send(t, f.alice, &tg.InputPeerSelf{}, "@guest_helper_bot note", 802)
	f.send(t, f.alice, &tg.InputPeerUser{UserID: f.guest.ID, AccessHash: f.guest.AccessHash}, "@guest_helper_bot direct", 803)
	// A code span is not a mention.
	if _, err := f.router.onMessagesSendMessage(f.as(f.alice), &tg.MessagesSendMessageRequest{
		Peer:     &tg.InputPeerUser{UserID: f.bob.ID, AccessHash: f.bob.AccessHash},
		Message:  "@guest_helper_bot",
		RandomID: 804,
		Entities: []tg.MessageEntityClass{&tg.MessageEntityCode{Offset: 0, Length: 17}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.sessions.guestQueries(f.guest.ID); len(got) != 0 {
		t.Fatalf("guest bot got %d queries, want none: %#v", len(got), got[0].Message)
	}
	if got := f.guestEvents(t, f.guest); len(got) != 0 {
		t.Fatalf("guest bot got %d guest_message updates, want none", len(got))
	}

	// Guest mode turned off: a mention calls nothing.
	if _, err := f.bots.SetGuestChat(f.ctx, f.guest.ID, false); err != nil {
		t.Fatal(err)
	}
	f.send(t, f.alice, &tg.InputPeerUser{UserID: f.bob.ID, AccessHash: f.bob.AccessHash}, "@guest_helper_bot hi", 805)
	if got := f.sessions.guestQueries(f.guest.ID); len(got) != 0 {
		t.Fatalf("guest bot with guest mode off got %d queries", len(got))
	}
}

func TestBotGuestChatQueryExpiresAndBelongsToItsBot(t *testing.T) {
	f := newGuestFixture(t)
	f.send(t, f.alice, &tg.InputPeerUser{UserID: f.bob.ID, AccessHash: f.bob.AccessHash}, "hello", 901)
	calling := lastPrivateMessage(t, f, f.alice, f.bob)
	now := int(time.Now().Unix())
	expired := domain.BotGuestQuery{ID: 4242, BotUserID: f.guest.ID, CallerUserID: f.alice.ID,
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: f.bob.ID}, MessageID: calling.ID,
		Date: now - 2*domain.BotGuestQueryTTLSeconds, ExpiresAt: now - domain.BotGuestQueryTTLSeconds}
	if err := f.queries.CreateBotGuestQuery(f.ctx, expired); err != nil {
		t.Fatal(err)
	}
	if _, err := f.router.BotAPIAnswerGuestQuery(f.ctx, f.guest.ID, expired.ID, domain.BotInlineResult{ID: "1", Type: "article", Message: "late"}); !tgerr.Is(err, "QUERY_ID_INVALID") {
		t.Fatalf("expired answer err = %v, want QUERY_ID_INVALID", err)
	}
	open := expired
	open.ID, open.Date, open.ExpiresAt = 4243, now, now+domain.BotGuestQueryTTLSeconds
	if err := f.queries.CreateBotGuestQuery(f.ctx, open); err != nil {
		t.Fatal(err)
	}
	// The expired row was dropped on the way.
	if _, found, _ := f.queries.ClaimBotGuestQuery(f.ctx, f.guest.ID, expired.ID, now-2*domain.BotGuestQueryTTLSeconds+1); found {
		t.Fatalf("expired query still stored")
	}
	if _, err := f.router.BotAPIAnswerGuestQuery(f.ctx, f.plain.ID, open.ID, domain.BotInlineResult{ID: "1", Type: "article", Message: "not mine"}); !tgerr.Is(err, "QUERY_ID_INVALID") {
		t.Fatalf("other bot's answer err = %v, want QUERY_ID_INVALID", err)
	}
	// A failed post gives the query back: an empty message cannot be sent.
	if _, err := f.router.BotAPIAnswerGuestQuery(f.ctx, f.guest.ID, open.ID, domain.BotInlineResult{ID: "1", Type: "article"}); err == nil {
		t.Fatalf("empty answer accepted")
	}
	if _, err := f.router.BotAPIAnswerGuestQuery(f.ctx, f.guest.ID, open.ID, domain.BotInlineResult{ID: "1", Type: "article", Message: "ok"}); err != nil {
		t.Fatalf("answer after a failed post: %v", err)
	}
}

func TestBotGuestChatSettings(t *testing.T) {
	f := newGuestFixture(t)
	if got := f.router.tgUser(f.guest); !got.BotGuestchat {
		t.Fatalf("guest bot user lacks bot_guestchat")
	}
	if got := f.router.tgUser(f.plain); got.BotGuestchat {
		t.Fatalf("plain bot user has bot_guestchat")
	}
	on := true
	if _, err := f.router.BotAPISetMySettings(f.ctx, f.plain.ID, domain.BotAPIMySettings{SupportsGuestQueries: &on}); err != nil {
		t.Fatalf("setMySettings: %v", err)
	}
	profile, _, err := f.bots.BotInfo(f.ctx, f.plain.ID)
	if err != nil || !profile.GuestChat {
		t.Fatalf("profile after setMySettings = %+v, %v", profile, err)
	}
	if got := f.router.tgUser(f.plain); !got.BotGuestchat {
		t.Fatalf("bot_guestchat not set after setMySettings")
	}
	off := false
	if _, err := f.router.BotAPISetMySettings(f.ctx, f.plain.ID, domain.BotAPIMySettings{SupportsGuestQueries: &off}); err != nil {
		t.Fatalf("setMySettings off: %v", err)
	}
	if profile, _, _ := f.bots.BotInfo(f.ctx, f.plain.ID); profile.GuestChat {
		t.Fatalf("guest mode still on")
	}
}
