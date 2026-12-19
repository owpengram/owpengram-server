package rpc

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	"github.com/owpengram/owpengram-td/clock"
	accountapp "telesrv/internal/app/account"
	appbots "telesrv/internal/app/bots"
	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// wave4-business tests: connected business bots.

type businessFixture struct {
	ctx      context.Context
	router   *Router
	users    *memory.UserStore
	messages *appmessages.Service
	owner    domain.User
	customer domain.User
	stranger domain.User
	bot      domain.User
	other    domain.User
}

var businessRandom atomic.Int64

func newBusinessFixture(t *testing.T, premium bool) businessFixture {
	t.Helper()
	ctx := context.Background()
	userStore := memory.NewUserStore()
	ownerUser := domain.User{AccessHash: 1101, Phone: "15550009101", FirstName: "Shop"}
	if premium {
		ownerUser.PremiumUntil = int(time.Now().Add(365 * 24 * time.Hour).Unix())
	}
	owner, err := userStore.Create(ctx, ownerUser)
	if err != nil {
		t.Fatal(err)
	}
	customer, err := userStore.Create(ctx, domain.User{AccessHash: 1102, Phone: "15550009102", FirstName: "Customer"})
	if err != nil {
		t.Fatal(err)
	}
	stranger, err := userStore.Create(ctx, domain.User{AccessHash: 1103, Phone: "15550009103", FirstName: "Stranger"})
	if err != nil {
		t.Fatal(err)
	}
	dialogStore := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogStore)
	botStore := memory.NewBotStore(userStore)
	bot, _, err := botStore.CreateBotAccount(ctx, domain.User{AccessHash: 2101, FirstName: "ShopBot", Username: "ShopHelperBot"}, domain.BotProfile{OwnerUserID: stranger.ID, TokenSecret: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := botStore.CreateBotAccount(ctx, domain.User{AccessHash: 2102, FirstName: "OtherBot", Username: "OtherHelperBot"}, domain.BotProfile{OwnerUserID: stranger.ID, TokenSecret: "s2"})
	if err != nil {
		t.Fatal(err)
	}
	passwords := memory.NewPasswordStore()
	messagesService := appmessages.NewService(messageStore, dialogStore)
	router := New(Config{DC: 2}, Deps{
		Users:         appusers.NewService(userStore),
		Messages:      messagesService,
		Bots:          appbots.NewService(userStore, botStore, messageStore),
		Account:       accountapp.NewService(passwords, accountapp.WithBusinessAutomation(passwords)),
		BotAPIUpdates: memory.NewBotAPIUpdateStore(),
		Sessions:      &captureSessions{},
	}, zaptest.NewLogger(t), clock.System)
	return businessFixture{ctx: ctx, router: router, users: userStore, messages: messagesService,
		owner: owner, customer: customer, stranger: stranger, bot: bot, other: other}
}

func (f businessFixture) ownerCtx() context.Context {
	return WithSessionID(WithAuthKeyID(WithUserID(f.ctx, f.owner.ID), [8]byte{9}), 901)
}

func (f businessFixture) connect(t *testing.T, bot domain.User, rights tg.BusinessBotRights, excluded ...domain.User) {
	t.Helper()
	req := &tg.AccountUpdateConnectedBotRequest{
		Bot:        &tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash},
		Recipients: tg.InputBusinessBotRecipients{ExcludeSelected: true},
	}
	for _, u := range excluded {
		req.Recipients.Users = append(req.Recipients.Users, &tg.InputUser{UserID: u.ID, AccessHash: u.AccessHash})
	}
	req.SetRights(rights)
	if _, err := f.router.onAccountUpdateConnectedBot(f.ownerCtx(), req); err != nil {
		t.Fatalf("connect bot: %v", err)
	}
}

func (f businessFixture) updates(t *testing.T, bot domain.User) []domain.UpdateEvent {
	t.Helper()
	events, err := f.router.BotAPIUpdates(f.ctx, bot.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func (f businessFixture) businessEvents(t *testing.T, bot domain.User, kind domain.BotAPIUpdateKind) []domain.UpdateEvent {
	t.Helper()
	var out []domain.UpdateEvent
	for _, event := range f.updates(t, bot) {
		if event.BotAPIEventKind == kind {
			out = append(out, event)
		}
	}
	return out
}

func (f businessFixture) connection(t *testing.T, bot domain.User) domain.BusinessBotConnection {
	t.Helper()
	events := f.businessEvents(t, bot, domain.BotAPIUpdateBusinessConnection)
	if len(events) == 0 {
		t.Fatalf("no business_connection update for bot %d", bot.ID)
	}
	b := events[len(events)-1].BotAPIEvent.Business
	conn, err := f.router.BotAPIBusinessConnectionForAction(f.ctx, bot.ID, b.ConnectionID)
	if err != nil {
		t.Fatalf("connection %q: %v", b.ConnectionID, err)
	}
	return conn
}

// customerWrites is a message from a customer to the business account,
// delivered as the RPC send path does.
func (f businessFixture) customerWrites(t *testing.T, from domain.User, text string) domain.SendPrivateTextResult {
	t.Helper()
	res, err := f.messages.SendPrivateText(f.ctx, from.ID, domain.SendPrivateTextRequest{
		SenderUserID: from.ID, RecipientUserID: f.owner.ID, RandomID: businessRandom.Add(1),
		Message: text, Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	f.router.enqueueBotAPIPrivateMessageUpdateAsync(f.ctx, res)
	return res
}

func errType(err error) string {
	if e, ok := tgerr.As(err); ok {
		return e.Type
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestBusinessConnectNeedsPremium(t *testing.T) {
	f := newBusinessFixture(t, false)
	req := &tg.AccountUpdateConnectedBotRequest{
		Bot:        &tg.InputUser{UserID: f.bot.ID, AccessHash: f.bot.AccessHash},
		Recipients: tg.InputBusinessBotRecipients{ExcludeSelected: true},
	}
	req.SetRights(tg.BusinessBotRights{Reply: true})
	if _, err := f.router.onAccountUpdateConnectedBot(f.ownerCtx(), req); errType(err) != "PREMIUM_ACCOUNT_REQUIRED" {
		t.Fatalf("connect without Premium = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}
	if events := f.businessEvents(t, f.bot, domain.BotAPIUpdateBusinessConnection); len(events) != 0 {
		t.Fatalf("bot got %d business_connection updates", len(events))
	}
}

func TestBusinessConnectionLifecycle(t *testing.T) {
	f := newBusinessFixture(t, true)
	f.connect(t, f.bot, tg.BusinessBotRights{Reply: true, ReadMessages: true})
	events := f.businessEvents(t, f.bot, domain.BotAPIUpdateBusinessConnection)
	if len(events) != 1 {
		t.Fatalf("business_connection updates = %d", len(events))
	}
	b := events[0].BotAPIEvent.Business
	if !b.Enabled || b.OwnerUserID != f.owner.ID || !b.Rights.Reply || !b.Rights.ReadMessages || b.Rights.TransferStars || b.ConnectionID == "" {
		t.Fatalf("event = %+v", b)
	}
	view, err := f.router.BotAPIBusinessConnection(f.ctx, f.bot.ID, b.ConnectionID)
	if err != nil || !view.IsEnabled || view.Owner.ID != f.owner.ID {
		t.Fatalf("getBusinessConnection = %+v, %v", view, err)
	}
	// Another bot cannot see or use the connection.
	if _, err := f.router.BotAPIBusinessConnection(f.ctx, f.other.ID, b.ConnectionID); errType(err) != businessErrConnectionInvalid {
		t.Fatalf("other bot = %v", err)
	}
	if _, err := f.router.BotAPIBusinessConnectionForAction(f.ctx, f.bot.ID, "bcnope"); errType(err) != businessErrConnectionInvalid {
		t.Fatalf("unknown id = %v", err)
	}

	// account.getBotBusinessConnection for the bot itself.
	botCtx := WithUserID(f.ctx, f.bot.ID)
	out, err := f.router.onAccountGetBotBusinessConnection(botCtx, b.ConnectionID)
	if err != nil {
		t.Fatalf("getBotBusinessConnection: %v", err)
	}
	connect, ok := out.(*tg.Updates).Updates[0].(*tg.UpdateBotBusinessConnect)
	if !ok || connect.Connection.ConnectionID != b.ConnectionID || connect.Connection.UserID != f.owner.ID || connect.Connection.Disabled {
		t.Fatalf("getBotBusinessConnection = %+v", out)
	}
	if _, err := f.router.onAccountGetBotBusinessConnection(f.ownerCtx(), b.ConnectionID); errType(err) != "BOT_METHOD_INVALID" {
		t.Fatalf("non-bot = %v", err)
	}

	// Switching to another bot disables the first connection.
	f.connect(t, f.other, tg.BusinessBotRights{Reply: true})
	first := f.businessEvents(t, f.bot, domain.BotAPIUpdateBusinessConnection)
	if last := first[len(first)-1].BotAPIEvent.Business; last.Enabled || last.ConnectionID != b.ConnectionID {
		t.Fatalf("replaced bot event = %+v", last)
	}
	if _, err := f.router.BotAPIBusinessConnectionForAction(f.ctx, f.bot.ID, b.ConnectionID); errType(err) != businessErrConnectionInvalid {
		t.Fatalf("disabled connection = %v", err)
	}
	view, err = f.router.BotAPIBusinessConnection(f.ctx, f.bot.ID, b.ConnectionID)
	if err != nil || view.IsEnabled {
		t.Fatalf("disabled getBusinessConnection = %+v, %v", view, err)
	}

	// Reconnecting the first bot keeps its connection id.
	f.connect(t, f.bot, tg.BusinessBotRights{Reply: true})
	if conn := f.connection(t, f.bot); conn.ID != b.ConnectionID || !conn.Enabled {
		t.Fatalf("reconnected = %+v", conn)
	}

	// Disconnecting.
	del := &tg.AccountUpdateConnectedBotRequest{Deleted: true, Bot: &tg.InputUser{UserID: f.bot.ID, AccessHash: f.bot.AccessHash}}
	if _, err := f.router.onAccountUpdateConnectedBot(f.ownerCtx(), del); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	all := f.businessEvents(t, f.bot, domain.BotAPIUpdateBusinessConnection)
	if last := all[len(all)-1].BotAPIEvent.Business; last.Enabled {
		t.Fatalf("disconnect event = %+v", last)
	}
	if _, err := f.router.BotAPIBusinessConnectionForAction(f.ctx, f.bot.ID, b.ConnectionID); errType(err) != businessErrConnectionInvalid {
		t.Fatalf("disconnected connection = %v", err)
	}
}

func TestBusinessMessagesReachOnlyScopedChats(t *testing.T) {
	f := newBusinessFixture(t, true)
	f.connect(t, f.bot, tg.BusinessBotRights{Reply: true}, f.stranger)
	in := f.customerWrites(t, f.customer, "hello shop")
	f.customerWrites(t, f.stranger, "secret from an excluded chat")

	got := f.businessEvents(t, f.bot, domain.BotAPIUpdateBusinessMessage)
	if len(got) != 1 {
		t.Fatalf("business_message updates = %d", len(got))
	}
	event := got[0]
	if event.Message.Body != "hello shop" || event.Message.Peer.ID != f.customer.ID || event.BotAPIEvent.Business.SentByBot {
		t.Fatalf("business_message = %+v", event.Message)
	}
	if event.BotAPIEvent.Business.MessageID != in.RecipientMessage.ID {
		t.Fatalf("message id = %d, want owner box id %d", event.BotAPIEvent.Business.MessageID, in.RecipientMessage.ID)
	}
	for _, e := range f.updates(t, f.bot) {
		if e.Message.Body == "secret from an excluded chat" {
			t.Fatalf("bot saw an excluded chat: %+v", e)
		}
	}
	// The bot got no plain message update: the chat is the owner's.
	for _, e := range f.updates(t, f.bot) {
		if e.BotAPIEventKind == "" && e.Message.Body == "hello shop" {
			t.Fatalf("plain message update leaked: %+v", e)
		}
	}
}

func TestBusinessSendActsAsOwner(t *testing.T) {
	f := newBusinessFixture(t, true)
	f.connect(t, f.bot, tg.BusinessBotRights{Reply: true}, f.stranger)
	conn := f.connection(t, f.bot)
	ctx := domain.WithBotAPIBusinessConnection(f.ctx, conn)

	// No message from the customer in the last 24 hours.
	if _, err := f.router.BotAPISendMessage(ctx, f.bot.ID, f.customer.ID, "hi", nil, nil, domain.BotAPISendOptions{}); errType(err) != businessErrPeerUsageMissing {
		t.Fatalf("send without recent usage = %v", err)
	}
	f.customerWrites(t, f.customer, "is it open?")
	msg, err := f.router.BotAPISendMessage(ctx, f.bot.ID, f.customer.ID, "yes, until 8", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("business send: %v", err)
	}
	if !msg.Out || msg.Peer.ID != f.customer.ID {
		t.Fatalf("sent = %+v", msg)
	}
	// The customer sees the owner write.
	list, err := f.router.deps.Messages.Search(f.ctx, f.customer.ID, domain.MessageFilter{HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: f.owner.ID}, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range list.Messages {
		if m.Body == "yes, until 8" && !m.Out {
			found = true
		}
	}
	if !found {
		t.Fatalf("customer box has no reply from the owner: %+v", list.Messages)
	}
	// The bot's own send is not echoed back as business_message.
	for _, e := range f.businessEvents(t, f.bot, domain.BotAPIUpdateBusinessMessage) {
		if e.Message.Body == "yes, until 8" {
			t.Fatalf("own send echoed: %+v", e)
		}
	}
	if !f.router.businessSentByBot(f.ctx, conn, msg.ID) {
		t.Fatalf("sent message not recorded as sent by the bot")
	}

	// Outside the recipients scope.
	f.customerWrites(t, f.stranger, "hey")
	if _, err := f.router.BotAPISendMessage(ctx, f.bot.ID, f.stranger.ID, "no", nil, nil, domain.BotAPISendOptions{}); errType(err) != businessErrPeerInvalid {
		t.Fatalf("send outside scope = %v", err)
	}
}

func TestBusinessRightsAreEnforced(t *testing.T) {
	f := newBusinessFixture(t, true)
	f.connect(t, f.bot, tg.BusinessBotRights{})
	conn := f.connection(t, f.bot)
	in := f.customerWrites(t, f.customer, "hello")
	ctx := domain.WithBotAPIBusinessConnection(f.ctx, conn)
	if _, err := f.router.BotAPISendMessage(ctx, f.bot.ID, f.customer.ID, "x", nil, nil, domain.BotAPISendOptions{}); errType(err) != businessErrAccessForbidden {
		t.Fatalf("send without can_reply = %v", err)
	}
	if _, err := f.router.BotAPIReadBusinessMessage(f.ctx, f.bot.ID, conn.ID, f.customer.ID, in.RecipientMessage.ID); errType(err) != businessErrAccessForbidden {
		t.Fatalf("read without can_read_messages = %v", err)
	}
	if _, err := f.router.BotAPIDeleteBusinessMessages(f.ctx, f.bot.ID, conn.ID, []int{in.RecipientMessage.ID}); errType(err) != businessErrAccessForbidden {
		t.Fatalf("delete without rights = %v", err)
	}
	checks := map[string]error{}
	_, checks["name"] = f.router.BotAPISetBusinessAccountName(f.ctx, f.bot.ID, conn.ID, "New", "")
	_, checks["bio"] = f.router.BotAPISetBusinessAccountBio(f.ctx, f.bot.ID, conn.ID, "bio")
	_, checks["username"] = f.router.BotAPISetBusinessAccountUsername(f.ctx, f.bot.ID, conn.ID, "shopname")
	_, checks["photo"] = f.router.BotAPIRemoveBusinessAccountProfilePhoto(f.ctx, f.bot.ID, conn.ID, false)
	_, checks["gifts"] = f.router.BotAPISetBusinessAccountGiftSettings(f.ctx, f.bot.ID, conn.ID, true, domain.BotAPIAcceptedGiftTypes{})
	_, checks["balance"] = f.router.BotAPIBusinessStarBalance(f.ctx, f.bot.ID, conn.ID)
	_, checks["transfer"] = f.router.BotAPITransferBusinessStars(f.ctx, f.bot.ID, conn.ID, 5)
	_, checks["list gifts"] = f.router.BotAPIBusinessAccountGifts(f.ctx, f.bot.ID, conn.ID, domain.BotAPIOwnedGiftsFilter{})
	_, checks["convert"] = f.router.BotAPIConvertBusinessGift(f.ctx, f.bot.ID, conn.ID, "1")
	_, checks["upgrade"] = f.router.BotAPIUpgradeBusinessGift(f.ctx, f.bot.ID, conn.ID, "1", false, 0)
	_, checks["transfer gift"] = f.router.BotAPITransferBusinessGift(f.ctx, f.bot.ID, conn.ID, "1", f.customer.ID, 0)
	_, checks["delete story"] = f.router.BotAPIDeleteBusinessStory(f.ctx, f.bot.ID, conn.ID, 1)
	for name, err := range checks {
		if errType(err) != businessErrAccessForbidden {
			t.Errorf("%s without its right = %v, want %s", name, err, businessErrAccessForbidden)
		}
	}
}

func TestBusinessReadAndDelete(t *testing.T) {
	f := newBusinessFixture(t, true)
	f.connect(t, f.bot, tg.BusinessBotRights{Reply: true, ReadMessages: true, DeleteSentMessages: true})
	conn := f.connection(t, f.bot)
	in := f.customerWrites(t, f.customer, "read me")
	if ok, err := f.router.BotAPIReadBusinessMessage(f.ctx, f.bot.ID, conn.ID, f.customer.ID, in.RecipientMessage.ID); err != nil || !ok {
		t.Fatalf("readBusinessMessage = %v, %v", ok, err)
	}
	ctx := domain.WithBotAPIBusinessConnection(f.ctx, conn)
	sent, err := f.router.BotAPISendMessage(ctx, f.bot.ID, f.customer.ID, "will be deleted", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// can_delete_sent_messages covers only the bot's own messages.
	if _, err := f.router.BotAPIDeleteBusinessMessages(f.ctx, f.bot.ID, conn.ID, []int{in.RecipientMessage.ID}); errType(err) != businessErrAccessForbidden {
		t.Fatalf("delete a received message = %v", err)
	}
	if ok, err := f.router.BotAPIDeleteBusinessMessages(f.ctx, f.bot.ID, conn.ID, []int{sent.ID}); err != nil || !ok {
		t.Fatalf("delete own message = %v, %v", ok, err)
	}
	list, err := f.router.deps.Messages.GetMessages(f.ctx, f.owner.ID, []int{sent.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list.Messages {
		if m.ID == sent.ID {
			t.Fatalf("message still in the owner's box: %+v", m)
		}
	}
	// The owner deleting a customer message notifies the bot.
	res, err := f.router.deps.Messages.DeleteMessages(f.ctx, f.owner.ID, domain.DeleteMessagesRequest{OwnerUserID: f.owner.ID, IDs: []int{in.RecipientMessage.ID}, Revoke: true, Date: int(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	f.router.enqueueBusinessDeleteUpdatesAsync(f.ctx, res)
	deleted := f.businessEvents(t, f.bot, domain.BotAPIUpdateDeletedBusinessMessages)
	if len(deleted) != 1 || len(deleted[0].BotAPIEvent.Business.MessageIDs) != 1 || deleted[0].BotAPIEvent.Business.MessageIDs[0] != in.RecipientMessage.ID {
		t.Fatalf("deleted_business_messages = %+v", deleted)
	}
}

func TestBusinessStarsTransferNeedsLedger(t *testing.T) {
	f := newBusinessFixture(t, true)
	f.connect(t, f.bot, tg.BusinessBotRights{TransferStars: true})
	conn := f.connection(t, f.bot)
	// Without the ledger store (memory deps) nothing moves.
	if _, err := f.router.BotAPITransferBusinessStars(f.ctx, f.bot.ID, conn.ID, 5); errType(err) != "METHOD_NOT_FOUND" {
		t.Fatalf("transfer without ledger = %v", err)
	}
	for _, amount := range []int64{0, -1, domain.MaxBusinessStarTransfer + 1} {
		if _, err := f.router.BotAPITransferBusinessStars(f.ctx, f.bot.ID, conn.ID, amount); errType(err) != "STAR_COUNT_INVALID" {
			t.Fatalf("transfer %d = %v", amount, err)
		}
	}
}

func TestBusinessEventValidation(t *testing.T) {
	bad := domain.BotAPIEvent{Key: "business:bc1:5", Date: 1, Business: &domain.BotAPIBusinessEvent{ConnectionID: "bc1", OwnerUserID: 1, BotUserID: 2}}
	if bad.Validate(domain.BotAPIUpdateBusinessMessage) {
		t.Fatalf("business_message without a chat validated")
	}
	good := domain.BotAPIEvent{Key: "business:bc1:5", Date: 1, Chat: domain.Peer{Type: domain.PeerTypeUser, ID: 3}, Business: &domain.BotAPIBusinessEvent{ConnectionID: "bc1", OwnerUserID: 1, BotUserID: 2, MessageID: 5}}
	if !good.Validate(domain.BotAPIUpdateBusinessMessage) {
		t.Fatalf("valid business_message rejected")
	}
	if !errors.Is(domain.ErrBusinessConnectionNotFound, domain.ErrBusinessConnectionNotFound) {
		t.Fatal("sentinel")
	}
}

func TestBusinessProfileAndEdits(t *testing.T) {
	f := newBusinessFixture(t, true)
	f.connect(t, f.bot, tg.BusinessBotRights{Reply: true, EditName: true, EditBio: true})
	conn := f.connection(t, f.bot)
	if ok, err := f.router.BotAPISetBusinessAccountName(f.ctx, f.bot.ID, conn.ID, "Corner Shop", "Ltd"); err != nil || !ok {
		t.Fatalf("setBusinessAccountName = %v, %v", ok, err)
	}
	if _, err := f.router.BotAPISetBusinessAccountName(f.ctx, f.bot.ID, conn.ID, "", ""); errType(err) != "FIRSTNAME_INVALID" {
		t.Fatalf("empty first name = %v", err)
	}
	if ok, err := f.router.BotAPISetBusinessAccountBio(f.ctx, f.bot.ID, conn.ID, "Open 9-20"); err != nil || !ok {
		t.Fatalf("setBusinessAccountBio = %v, %v", ok, err)
	}
	owner, found, err := f.router.deps.Users.ByID(f.ctx, f.owner.ID, f.owner.ID)
	if err != nil || !found || owner.FirstName != "Corner Shop" || owner.LastName != "Ltd" {
		t.Fatalf("owner = %+v, %v", owner, err)
	}

	// Edits of the owner's messages by the customer chat reach the bot.
	f.customerWrites(t, f.customer, "first")
	ctx := domain.WithBotAPIBusinessConnection(f.ctx, conn)
	sent, err := f.router.BotAPISendMessage(ctx, f.bot.ID, f.customer.ID, "typo", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	edited, err := f.router.BotAPIEditMessageText(ctx, f.bot.ID, f.customer.ID, sent.ID, "fixed", nil, false, nil, false)
	if err != nil || edited.Body != "fixed" {
		t.Fatalf("business edit = %+v, %v", edited, err)
	}
	// The customer's own message cannot be edited by the business account.
	in := f.customerWrites(t, f.customer, "mine")
	if _, err := f.router.BotAPIEditMessageText(ctx, f.bot.ID, f.customer.ID, in.RecipientMessage.ID, "hacked", nil, false, nil, false); err == nil {
		t.Fatalf("edited a customer's message")
	}
}

func TestBusinessChecklistSendAndEdit(t *testing.T) {
	f := newBusinessFixture(t, true)
	f.connect(t, f.bot, tg.BusinessBotRights{Reply: true})
	conn := f.connection(t, f.bot)
	f.customerWrites(t, f.customer, "what do I bring?")
	todo := domain.MessageTodo{Title: "Bring", Items: []domain.MessageTodoItem{{ID: 1, Title: "Passport"}}}
	sent, err := f.router.businessSendChecklist(f.ctx, f.bot.ID, conn.ID, f.customer.ID, todo, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("send checklist: %v", err)
	}
	if sent.Media == nil || sent.Media.Kind != domain.MessageMediaKindTodo || !sent.Out {
		t.Fatalf("sent = %+v", sent)
	}
	todo.Items = append(todo.Items, domain.MessageTodoItem{ID: 2, Title: "Photo"})
	edited, err := f.router.businessEditChecklist(f.ctx, f.bot.ID, conn.ID, f.customer.ID, sent.ID, todo, nil)
	if err != nil || edited.Media == nil || edited.Media.Todo == nil || len(edited.Media.Todo.Items) != 2 {
		t.Fatalf("edit checklist = %+v, %v", edited, err)
	}
	if _, err := f.router.businessSendChecklist(f.ctx, f.other.ID, conn.ID, f.customer.ID, todo, nil, domain.BotAPISendOptions{}); errType(err) != businessErrConnectionInvalid {
		t.Fatalf("another bot's connection = %v", err)
	}
}
