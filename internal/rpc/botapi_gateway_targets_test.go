package rpc

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	appcontacts "telesrv/internal/app/contacts"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

var botAPITestRandomID atomic.Int64

// botAPITestStartBot is the user pressing Start: a "/start" message from the
// user to the bot, which is what lets a bot write to a private chat.
func botAPITestStartBot(t *testing.T, r *Router, userID, botID int64) {
	t.Helper()
	if _, err := r.deps.Messages.SendPrivateText(context.Background(), userID, domain.SendPrivateTextRequest{
		SenderUserID: userID, RecipientUserID: botID, RandomID: 770000 + botAPITestRandomID.Add(1),
		Message: "/start", Date: int(time.Now().Unix()),
	}); err != nil {
		t.Fatalf("user %d /start bot %d: %v", userID, botID, err)
	}
}

func wantBotAPIErr(t *testing.T, what string, err error, code string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), code) {
		t.Fatalf("%s err = %v, want %s", what, err, code)
	}
}

func (f botAPIReceiveFixture) createUser(t *testing.T, phone string) domain.User {
	t.Helper()
	user, err := f.users.Create(f.ctx, domain.User{AccessHash: 7777, Phone: phone, FirstName: "Other"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return user
}

func (f botAPIReceiveFixture) botMessageExists(t *testing.T, id int) bool {
	t.Helper()
	list, err := f.messages.GetMessages(f.ctx, f.bot.ID, []int{id})
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	for _, msg := range list.Messages {
		if msg.ID == id {
			return true
		}
	}
	return false
}

// P0-8: a bot may not open a private chat. Telegram answers 403 "bot can't
// initiate conversation with a user" until the user writes to the bot.
func TestBotAPIPrivateSendRequiresUserToStartBot(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	if _, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.owner.ID, "spam", nil, nil, domain.BotAPISendOptions{}); err == nil {
		t.Fatal("bot wrote to a user who never started it")
	} else {
		wantBotAPIErr(t, "sendMessage before /start", err, botAPIErrCantInitiate)
	}
	_, err := f.router.BotAPISendRichMessage(f.ctx, f.bot.ID, f.owner.ID, domain.BotAPIRichMessageInput{HTML: "<p>spam</p>"}, nil, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "sendRichMessage before /start", err, botAPIErrCantInitiate)
	history, err := f.messages.GetHistory(f.ctx, f.owner.ID, domain.MessageFilter{
		HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: f.bot.ID}, Limit: 10,
	})
	if err != nil || len(history.Messages) != 0 {
		t.Fatalf("user history with bot = %d messages err=%v, want none", len(history.Messages), err)
	}

	botAPITestStartBot(t, f.router, f.owner.ID, f.bot.ID)
	if _, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.owner.ID, "welcome", nil, nil, domain.BotAPISendOptions{}); err != nil {
		t.Fatalf("sendMessage after /start: %v", err)
	}
}

// An explicit write-access grant (Mini App requestWriteAccess, login widget,
// attach menu: bots.allowSendMessage) also lets the bot write first.
func TestBotAPIPrivateSendAllowedByWriteAccessGrant(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	if _, err := f.router.deps.Bots.AllowSendMessage(f.ctx, f.owner.ID, f.bot.ID, true); err != nil {
		t.Fatalf("AllowSendMessage: %v", err)
	}
	if _, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.owner.ID, "hi", nil, nil, domain.BotAPISendOptions{}); err != nil {
		t.Fatalf("sendMessage with grant: %v", err)
	}
}

// A user who blocked the bot gets nothing; the bot gets 403 "bot was blocked
// by the user", even though the user had started it before.
func TestBotAPIPrivateSendRefusedWhenUserBlockedBot(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	f.router.deps.Contacts = appcontacts.NewService(memory.NewContactStore(), f.users)
	botAPITestStartBot(t, f.router, f.owner.ID, f.bot.ID)
	if _, err := f.router.deps.Contacts.(*appcontacts.Service).BlockContact(f.ctx, f.owner.ID, f.bot.ID, 100); err != nil {
		t.Fatalf("block bot: %v", err)
	}
	_, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.owner.ID, "still here?", nil, nil, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "sendMessage to a blocker", err, botAPIErrUserBlocked)
}

// Bots can't message other bots (Telegram: 403 "bot can't send messages to
// bots"), and a chat with a user the bot doesn't know is "chat not found".
func TestBotAPIPrivateSendToBotOrUnknownUser(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	other, _, err := memory.NewBotStore(f.users).CreateBotAccount(f.ctx, domain.User{AccessHash: 3, FirstName: "Other", Username: "OtherBot"}, domain.BotProfile{OwnerUserID: f.owner.ID, TokenSecret: "x"})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	_, err = f.router.BotAPISendMessage(f.ctx, f.bot.ID, other.ID, "hi bot", nil, nil, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "sendMessage to a bot", err, botAPIErrUserIsBot)
	_, err = f.router.BotAPISendMessage(f.ctx, f.bot.ID, 987654321, "hi", nil, nil, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "sendMessage to unknown user", err, "CHAT_ID_INVALID")
}

// P0-4: "@username" resolves public supergroups/channels and bots, never an
// ordinary user (Client.cpp TdOnCheckChatCallback by_username).
func TestBotAPIResolveChatUsername(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	if _, err := f.channels.UpdateUsername(f.ctx, f.owner.ID, domain.UpdateChannelUsernameRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, Username: "groupone_public",
	}); err != nil {
		t.Fatalf("set channel username: %v", err)
	}
	if _, err := f.users.UpdateUsername(f.ctx, f.owner.ID, "plain_owner"); err != nil {
		t.Fatalf("set user username: %v", err)
	}
	got, err := f.router.BotAPIResolveChatUsername(f.ctx, f.bot.ID, "groupone_public")
	if err != nil || got != -botAPIChannelChatIDBase-f.channel.ID {
		t.Fatalf("resolve channel = %d,%v want %d", got, err, -botAPIChannelChatIDBase-f.channel.ID)
	}
	if got, err := f.router.BotAPIResolveChatUsername(f.ctx, f.bot.ID, "@GROUPONE_PUBLIC"); err != nil || got != -botAPIChannelChatIDBase-f.channel.ID {
		t.Fatalf("resolve channel case-insensitively = %d,%v", got, err)
	}
	if got, err := f.router.BotAPIResolveChatUsername(f.ctx, f.bot.ID, "TetrisBot"); err != nil || got != f.bot.ID {
		t.Fatalf("resolve bot = %d,%v want %d", got, err, f.bot.ID)
	}
	_, err = f.router.BotAPIResolveChatUsername(f.ctx, f.bot.ID, "plain_owner")
	wantBotAPIErr(t, "resolve ordinary user", err, "CHAT_ID_INVALID")
	_, err = f.router.BotAPIResolveChatUsername(f.ctx, f.bot.ID, "nobody_here_at_all")
	wantBotAPIErr(t, "resolve unknown", err, "CHAT_ID_INVALID")

	// The resolved id is usable as chat_id.
	msg, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, got, "hello by username", nil, nil, domain.BotAPISendOptions{})
	if err != nil || msg.Peer != (domain.Peer{Type: domain.PeerTypeChannel, ID: f.channel.ID}) {
		t.Fatalf("send by resolved username = %+v,%v", msg.Peer, err)
	}
}

// A bot that left a public chat gets 403 "bot is not a member"; a kicked bot
// 403 "bot was kicked".
func TestBotAPIChannelSendMembershipErrors(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	if _, err := f.channels.UpdateUsername(f.ctx, f.owner.ID, domain.UpdateChannelUsernameRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, Username: "groupone_public",
	}); err != nil {
		t.Fatalf("set channel username: %v", err)
	}
	chatID := -botAPIChannelChatIDBase - f.channel.ID
	if _, err := f.channels.LeaveChannel(f.ctx, f.bot.ID, f.channel.ID, 50); err != nil {
		t.Fatalf("bot leaves: %v", err)
	}
	_, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, chatID, "back?", nil, nil, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "send after leaving", err, botAPIErrBotNotMember)
}

// P0-5: editMessageText works in supergroups and channels, for the bot's own
// messages only.
func TestBotAPIEditMessageTextInSupergroup(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	chatID := -botAPIChannelChatIDBase - f.channel.ID
	sent, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, chatID, "menu v1", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	keyboard := &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupInline, Inline: [][]domain.MarkupButton{{{
		Type: domain.MarkupButtonCallback, Text: "Next", Data: []byte("n"),
	}}}}
	edited, err := f.router.BotAPIEditMessageText(f.ctx, f.bot.ID, chatID, sent.ID, "menu v2", nil, true, keyboard, false)
	if err != nil {
		t.Fatalf("editMessageText in supergroup: %v", err)
	}
	if edited.Body != "menu v2" || edited.Peer.Type != domain.PeerTypeChannel || edited.ReplyMarkup == nil {
		t.Fatalf("edited = %+v", edited)
	}
	history, err := f.channels.GetMessages(f.ctx, f.owner.ID, f.channel.ID, []int{sent.ID})
	if err != nil || len(history.Messages) != 1 || history.Messages[0].Body != "menu v2" {
		t.Fatalf("stored = %+v,%v", history.Messages, err)
	}

	ownerMsg, err := f.channels.SendMessage(f.ctx, f.owner.ID, domain.SendChannelMessageRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, RandomID: 81001, Message: "mine", Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("owner send: %v", err)
	}
	if _, err := f.router.BotAPIEditMessageText(f.ctx, f.bot.ID, chatID, ownerMsg.Message.ID, "hijacked", nil, false, nil, false); err == nil {
		t.Fatal("bot edited another member's message")
	}
	if _, err := f.router.BotAPIEditMessageText(f.ctx, f.bot.ID, chatID, 9999, "x", nil, false, nil, false); err == nil {
		t.Fatal("edit of a missing message succeeded")
	} else {
		wantBotAPIErr(t, "edit missing", err, "MESSAGE_ID_INVALID")
	}
}

// Private editMessageText must stay inside the chat named by chat_id.
func TestBotAPIEditMessageTextPrivateRespectsChatID(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	other := f.createUser(t, "15550008199")
	botAPITestStartBot(t, f.router, f.owner.ID, f.bot.ID)
	botAPITestStartBot(t, f.router, other.ID, f.bot.ID)
	sent, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, other.ID, "for other", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	_, err = f.router.BotAPIEditMessageText(f.ctx, f.bot.ID, f.owner.ID, sent.ID, "wrong chat", nil, false, nil, false)
	wantBotAPIErr(t, "edit through another chat id", err, "MESSAGE_ID_INVALID")
	if edited, err := f.router.BotAPIEditMessageText(f.ctx, f.bot.ID, other.ID, sent.ID, "right chat", nil, false, nil, false); err != nil || edited.Body != "right chat" {
		t.Fatalf("edit in the right chat = %+v,%v", edited, err)
	}
}

// P0-5: deleteMessage in a supergroup: own messages yes, other people's only
// with the can_delete_messages right.
func TestBotAPIDeleteMessageInSupergroup(t *testing.T) {
	// Privacy mode off: the bot sees the other members' messages.
	f := newBotAPIReceiveFixture(t, true)
	chatID := -botAPIChannelChatIDBase - f.channel.ID
	own, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, chatID, "temp", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	ownerMsg, err := f.channels.SendMessage(f.ctx, f.owner.ID, domain.SendChannelMessageRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, RandomID: 81002, Message: "spam link", Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("owner send: %v", err)
	}
	_, err = f.router.BotAPIDeleteMessage(f.ctx, f.bot.ID, chatID, ownerMsg.Message.ID)
	wantBotAPIErr(t, "delete foreign message without rights", err, botAPIErrDeleteForbidden)

	if ok, err := f.router.BotAPIDeleteMessage(f.ctx, f.bot.ID, chatID, own.ID); err != nil || !ok {
		t.Fatalf("delete own = %v,%v", ok, err)
	}
	_, err = f.router.BotAPIDeleteMessage(f.ctx, f.bot.ID, chatID, own.ID)
	wantBotAPIErr(t, "delete already deleted", err, "MESSAGE_ID_INVALID")
	_, err = f.router.BotAPIDeleteMessage(f.ctx, f.bot.ID, chatID, 1)
	wantBotAPIErr(t, "delete chat creation message", err, botAPIErrDeleteForbidden)

	if _, err := f.channels.EditAdmin(f.ctx, f.owner.ID, domain.EditChannelAdminRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, MemberID: f.bot.ID,
		AdminRights: domain.ChannelAdminRights{DeleteMessages: true}, Date: 60,
	}); err != nil {
		t.Fatalf("promote bot: %v", err)
	}
	if ok, err := f.router.BotAPIDeleteMessage(f.ctx, f.bot.ID, chatID, ownerMsg.Message.ID); err != nil || !ok {
		t.Fatalf("moderator delete = %v,%v", ok, err)
	}
	history, err := f.channels.GetMessages(f.ctx, f.owner.ID, f.channel.ID, []int{ownerMsg.Message.ID})
	if err != nil || len(history.Messages) != 0 {
		t.Fatalf("deleted message still visible: %+v,%v", history.Messages, err)
	}
}

// deleteMessages skips ids that do not exist and refuses the whole batch when
// any message may not be deleted.
func TestBotAPIDeleteMessagesBatch(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	chatID := -botAPIChannelChatIDBase - f.channel.ID
	a, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, chatID, "a", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, chatID, "b", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ownerMsg, err := f.channels.SendMessage(f.ctx, f.owner.ID, domain.SendChannelMessageRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, RandomID: 81003, Message: "keep", Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.router.BotAPIDeleteMessages(f.ctx, f.bot.ID, chatID, []int{a.ID, ownerMsg.Message.ID})
	wantBotAPIErr(t, "batch with a foreign message", err, botAPIErrDeleteForbidden)
	history, err := f.channels.GetMessages(f.ctx, f.owner.ID, f.channel.ID, []int{a.ID})
	if err != nil || len(history.Messages) != 1 {
		t.Fatalf("refused batch deleted something: %+v,%v", history.Messages, err)
	}
	if ok, err := f.router.BotAPIDeleteMessages(f.ctx, f.bot.ID, chatID, []int{a.ID, 99999, b.ID, a.ID}); err != nil || !ok {
		t.Fatalf("delete batch = %v,%v", ok, err)
	}
	history, err = f.channels.GetMessages(f.ctx, f.owner.ID, f.channel.ID, []int{a.ID, b.ID})
	if err != nil || len(history.Messages) != 0 {
		t.Fatalf("batch left messages: %+v,%v", history.Messages, err)
	}
	too := make([]int, botAPIMaxDeleteMessageIDs+1)
	for i := range too {
		too[i] = i + 1
	}
	_, err = f.router.BotAPIDeleteMessages(f.ctx, f.bot.ID, chatID, too)
	wantBotAPIErr(t, "101 ids", err, botAPIErrMessageIDsInvalid)
}

// P2-15: private deleteMessage deletes only inside the chat named by chat_id,
// answers "message to delete not found" for anything else, and follows the
// 48-hour rule.
func TestBotAPIDeleteMessagePrivate(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	other := f.createUser(t, "15550008198")
	botAPITestStartBot(t, f.router, f.owner.ID, f.bot.ID)
	botAPITestStartBot(t, f.router, other.ID, f.bot.ID)
	toOther, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, other.ID, "for other", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.router.BotAPIDeleteMessage(f.ctx, f.bot.ID, f.owner.ID, toOther.ID)
	wantBotAPIErr(t, "delete through another chat id", err, "MESSAGE_ID_INVALID")
	if !f.botMessageExists(t, toOther.ID) {
		t.Fatal("message in another chat was deleted")
	}
	_, err = f.router.BotAPIDeleteMessage(f.ctx, f.bot.ID, f.owner.ID, 99999)
	wantBotAPIErr(t, "delete missing", err, "MESSAGE_ID_INVALID")

	if ok, err := f.router.BotAPIDeleteMessage(f.ctx, f.bot.ID, other.ID, toOther.ID); err != nil || !ok {
		t.Fatalf("delete = %v,%v", ok, err)
	}
	if f.botMessageExists(t, toOther.ID) {
		t.Fatal("message survived deleteMessage")
	}

	// Bots may delete the user's (incoming) messages in a private chat too.
	incoming, err := f.messages.GetHistory(f.ctx, f.bot.ID, domain.MessageFilter{
		HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: f.owner.ID}, SenderUserID: f.owner.ID, Limit: 1,
	})
	if err != nil || len(incoming.Messages) != 1 {
		t.Fatalf("incoming /start = %+v,%v", incoming.Messages, err)
	}
	if ok, err := f.router.BotAPIDeleteMessage(f.ctx, f.bot.ID, f.owner.ID, incoming.Messages[0].ID); err != nil || !ok {
		t.Fatalf("delete incoming = %v,%v", ok, err)
	}
	if f.botMessageExists(t, incoming.Messages[0].ID) {
		t.Fatal("incoming message survived deleteMessage")
	}

	old, err := f.messages.SendPrivateText(f.ctx, f.bot.ID, domain.SendPrivateTextRequest{
		SenderUserID: f.bot.ID, RecipientUserID: f.owner.ID, RandomID: 81004,
		Message: "ancient", Date: int(time.Now().Add(-49 * time.Hour).Unix()),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.router.BotAPIDeleteMessage(f.ctx, f.bot.ID, f.owner.ID, old.SenderMessage.ID)
	wantBotAPIErr(t, "delete older than 48h", err, botAPIErrDeleteForbidden)
	if !f.botMessageExists(t, old.SenderMessage.ID) {
		t.Fatal("old message was deleted")
	}
}

// P2-14: editMessageReplyMarkup / editMessageCaption by inline_message_id.
func TestBotAPIEditInlineMessageReplyMarkupAndCaption(t *testing.T) {
	ctx := context.Background()
	f := newInlineBotRPCTestFixture(t)
	sessions := &captureSessions{}
	f.router.deps.Sessions = sessions
	ownerCtx := WithUserID(ctx, f.owner.ID)
	botCtx := WithUserID(ctx, f.bot.ID)
	queryID, _ := f.router.inlines.registerWithCacheKey(f.router.clock.Now(), f.bot.ID, f.owner.ID, domain.Peer{Type: domain.PeerTypeUser, ID: f.peer.ID}, inlineCacheKey{query: "kb"})
	if ok, err := f.router.onMessagesSetInlineBotResults(botCtx, &tg.MessagesSetInlineBotResultsRequest{
		QueryID: queryID,
		Results: []tg.InputBotInlineResultClass{inlineArticleResultWithCallbackMarkup("kb-1", "text result", "open", []byte("v1"))},
	}); err != nil || !ok {
		t.Fatalf("set inline results = %v,%v", ok, err)
	}
	if _, err := f.router.onMessagesSendInlineBotResult(ownerCtx, &tg.MessagesSendInlineBotResultRequest{
		Peer: inputPeerUser(f.peer), RandomID: 991901, QueryID: queryID, ID: "kb-1",
	}); err != nil {
		t.Fatalf("send inline result: %v", err)
	}
	wireID, ok := inlineSendFeedbackFromSessions(t, sessions, f.bot.ID).GetMsgID()
	if !ok {
		t.Fatal("inline send feedback missing msg_id")
	}
	id64, ok := wireID.(*tg.InputBotInlineMessageID64)
	if !ok {
		t.Fatalf("inline id = %T", wireID)
	}
	inlineID := *domainInlineMessageID(id64)

	keyboard := &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupInline, Inline: [][]domain.MarkupButton{{{
		Type: domain.MarkupButtonCallback, Text: "done", Data: []byte("v2"),
	}}}}
	if ok, err := f.router.BotAPIEditInlineMessageReplyMarkup(ctx, f.bot.ID, inlineID, keyboard); err != nil || !ok {
		t.Fatalf("edit inline reply markup = %v,%v", ok, err)
	}
	history, err := f.router.deps.Messages.GetHistory(ctx, f.owner.ID, domain.MessageFilter{
		HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: f.peer.ID}, Limit: 1,
	})
	if err != nil || len(history.Messages) != 1 {
		t.Fatalf("history = %d,%v", len(history.Messages), err)
	}
	assertInlineEditedMessage(t, history.Messages[0], "text result", f.bot.ID, "done", []byte("v2"))

	// A text result has no caption to edit.
	_, err = f.router.BotAPIEditInlineMessageCaption(ctx, f.bot.ID, inlineID, "caption", nil, false, nil)
	wantBotAPIErr(t, "caption edit of a text inline message", err, "MESSAGE_HAS_NO_CAPTION")
	_, err = f.router.BotAPIEditInlineMessageReplyMarkup(ctx, f.bot.ID, domain.BotInlineMessageID{DCID: 2, OwnerID: f.owner.ID, ID: 4242, AccessHash: 1}, keyboard)
	wantBotAPIErr(t, "edit unknown inline message", err, "MESSAGE_ID_INVALID")
}
