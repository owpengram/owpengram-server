package rpc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appbots "telesrv/internal/app/bots"
	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/memory"
	"telesrv/internal/store/postgres"
)

// wave5-managed: the managed bot flow end to end, on the memory stores and,
// with TELESRV_TEST_POSTGRES_DSN, on PostgreSQL.

var _ managedBotService = (*appbots.Service)(nil)
var _ appbots.ManagedBotNotifier = (*Router)(nil)

type managedBotFixture struct {
	router   *Router
	bots     *appbots.Service
	botStore store.BotStore
	messages store.MessageStore
	updates  store.BotAPIUpdateStore

	owner, stranger, friend domain.User
	manager, otherBot       domain.User
	suffix                  string
}

type managedBotStores struct {
	users    store.UserStore
	bots     store.BotStore
	messages store.MessageStore
	dialogs  store.DialogStore
	updates  store.BotAPIUpdateStore
}

func newManagedBotFixture(t *testing.T, stores managedBotStores) *managedBotFixture {
	t.Helper()
	ctx := context.Background()
	suffix := fmt.Sprintf("%x", time.Now().UnixNano()%0xffffffff)
	mk := func(name string, n int) domain.User {
		u, err := stores.users.Create(ctx, domain.User{AccessHash: int64(7100 + n), Phone: fmt.Sprintf("1557%s%d", suffix[:6], n), FirstName: name})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return u
	}
	f := &managedBotFixture{botStore: stores.bots, messages: stores.messages, updates: stores.updates, suffix: suffix}
	f.owner, f.stranger, f.friend = mk("Owner", 1), mk("Stranger", 2), mk("Friend", 3)
	dev := mk("Dev", 4)
	f.bots = appbots.NewService(stores.users, stores.bots, stores.messages)
	var err error
	if f.manager, _, err = f.bots.CreateBot(ctx, dev.ID, "Manager", "mgr"+suffix+"_bot"); err != nil {
		t.Fatalf("create manager: %v", err)
	}
	if f.otherBot, _, err = f.bots.CreateBot(ctx, dev.ID, "Other", "oth"+suffix+"_bot"); err != nil {
		t.Fatalf("create other bot: %v", err)
	}
	f.router = New(Config{}, Deps{
		Users:         appusers.NewService(stores.users),
		Messages:      appmessages.NewService(stores.messages, stores.dialogs),
		Bots:          f.bots,
		BotAPIUpdates: stores.updates,
		Sessions:      &captureSessions{},
	}, zaptest.NewLogger(t), clock.System)
	f.bots.SetRouterHooks(f.router)
	return f
}

func (f *managedBotFixture) call(userID int64, req bin.Encoder) (any, error) {
	var buf bin.Buffer
	if err := req.Encode(&buf); err != nil {
		return nil, err
	}
	got, err := f.router.Dispatch(WithUserID(context.Background(), userID), [8]byte{}, 0, &buf)
	if err != nil {
		return nil, err
	}
	return dispatchCanonicalValue(got), nil
}

func wantRPCError(t *testing.T, err error, want string) {
	t.Helper()
	var rpcErr *tgerr.Error
	if !errors.As(err, &rpcErr) || rpcErr.Type != want {
		t.Fatalf("error = %v, want %s", err, want)
	}
}

func (f *managedBotFixture) managedBotEvents(t *testing.T, botID int64) []domain.BotAPIManagedBotUpdated {
	t.Helper()
	queued, err := f.updates.ListBotAPIUpdates(context.Background(), f.manager.ID, 0, 100)
	if err != nil {
		t.Fatalf("read manager queue: %v", err)
	}
	var out []domain.BotAPIManagedBotUpdated
	for _, item := range queued {
		if item.Kind == domain.BotAPIUpdateManagedBot && item.Event != nil && item.Event.ManagedBot != nil &&
			item.Event.ManagedBot.BotUserID == botID {
			if item.Event.ActorUserID != f.owner.ID {
				t.Fatalf("managed_bot user = %d, want owner %d", item.Event.ActorUserID, f.owner.ID)
			}
			out = append(out, *item.Event.ManagedBot)
		}
	}
	return out
}

func runManagedBotFlow(t *testing.T, f *managedBotFixture) {
	ctx := context.Background()
	managerInput := &tg.InputUser{UserID: f.manager.ID, AccessHash: f.manager.AccessHash}
	username := "my" + f.suffix + "_bot"

	// bots.checkUsername answers with errors, like Telegram.
	if _, err := f.call(f.owner.ID, &tg.BotsCheckUsernameRequest{Username: "my" + f.suffix}); err == nil {
		t.Fatal("checkUsername without the bot suffix succeeded")
	} else {
		wantRPCError(t, err, "USERNAME_SUFFIX_MISSING")
	}
	if _, err := f.call(f.owner.ID, &tg.BotsCheckUsernameRequest{Username: f.manager.Username}); err == nil {
		t.Fatal("checkUsername of a taken name succeeded")
	} else {
		wantRPCError(t, err, "USERNAME_OCCUPIED")
	}
	if got, err := f.call(f.owner.ID, &tg.BotsCheckUsernameRequest{Username: username}); err != nil || got != true {
		t.Fatalf("checkUsername free name = %#v, %v", got, err)
	}

	// A manager without bot_can_manage_bots is refused.
	create := &tg.BotsCreateBotRequest{Name: "My Bot", Username: username, ManagerID: managerInput}
	if _, err := f.call(f.owner.ID, create); err == nil {
		t.Fatal("createBot with a manager lacking can_manage_bots succeeded")
	} else {
		wantRPCError(t, err, "MANAGER_PERMISSION_MISSING")
	}
	if _, err := f.call(f.owner.ID, &tg.BotsCreateBotRequest{Name: "My Bot", Username: username,
		ManagerID: &tg.InputUser{UserID: f.friend.ID, AccessHash: f.friend.AccessHash}}); err == nil {
		t.Fatal("createBot with a user as manager succeeded")
	} else {
		wantRPCError(t, err, "MANAGER_INVALID")
	}
	if ok, err := f.router.BotAPISetMySettings(ctx, f.manager.ID, domain.BotAPIMySettings{CanManageBots: boolPtr(true)}); err != nil || !ok {
		t.Fatalf("setMySettings can_manage_bots: %v %v", ok, err)
	}
	// user.bot_can_manage_bots is on the manager now.
	got, err := f.call(f.owner.ID, &tg.UsersGetUsersRequest{ID: []tg.InputUserClass{managerInput}})
	if err != nil {
		t.Fatalf("getUsers: %v", err)
	}
	if users := got.([]tg.UserClass); len(users) != 1 || !users[0].(*tg.User).BotCanManageBots {
		t.Fatalf("manager user = %#v, want bot_can_manage_bots", users)
	}

	// The user creates the bot: a full user with an access hash.
	got, err = f.call(f.owner.ID, create)
	if err != nil {
		t.Fatalf("createBot: %v", err)
	}
	created, ok := got.(*tg.User)
	if !ok || !created.Bot || created.Username != username || created.AccessHash == 0 {
		t.Fatalf("createBot result = %#v", got)
	}
	botID := created.ID
	profile, found, err := f.botStore.GetBot(ctx, botID)
	if err != nil || !found || profile.OwnerUserID != f.owner.ID || profile.Managed.ManagerBotID != f.manager.ID {
		t.Fatalf("stored managed bot = %+v found=%v err=%v", profile, found, err)
	}
	oldSecret := profile.TokenSecret
	if events := f.managedBotEvents(t, botID); len(events) != 1 {
		t.Fatalf("managed_bot updates after create = %d, want 1", len(events))
	}

	// userFull.bot_manager_id names the manager.
	got, err = f.call(f.owner.ID, &tg.UsersGetFullUserRequest{ID: &tg.InputUser{UserID: botID, AccessHash: created.AccessHash}})
	if err != nil {
		t.Fatalf("getFullUser: %v", err)
	}
	if id, ok := got.(*tg.UsersUserFull).FullUser.GetBotManagerID(); !ok || id != f.manager.ID {
		t.Fatalf("bot_manager_id = %d (%v), want %d", id, ok, f.manager.ID)
	}

	// The manager's request_managed_bot button: sharing the new bot posts
	// messageActionManagedBotCreated to the manager.
	sent, err := f.router.deps.Messages.SendPrivateText(ctx, f.manager.ID, domain.SendPrivateTextRequest{
		SenderUserID: f.manager.ID, RecipientUserID: f.owner.ID, RandomID: 991, Message: "Create your bot", Date: int(time.Now().Unix()),
		ReplyMarkup: &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupKeyboard, Keyboard: [][]domain.MarkupButton{{{
			Type: domain.MarkupButtonRequestPeer, Text: "Create", ButtonID: 7, MaxQuantity: 1,
			RequestPeerType:   domain.RequestPeerTypeCreateBot,
			RequestPeerFilter: &domain.BotRequestPeerFilter{BotManaged: true, SuggestedName: "My Bot"},
		}}}},
	})
	if err != nil {
		t.Fatalf("manager keyboard message: %v", err)
	}
	share := &tg.MessagesSendBotRequestedPeerRequest{
		Peer: &tg.InputPeerUser{UserID: f.manager.ID, AccessHash: f.manager.AccessHash}, ButtonID: 7,
		RequestedPeers: []tg.InputPeerClass{&tg.InputPeerUser{UserID: botID, AccessHash: created.AccessHash}},
	}
	share.SetMsgID(sent.RecipientMessage.ID)
	if _, err := f.call(f.owner.ID, &tg.MessagesSendBotRequestedPeerRequest{
		Peer: share.Peer, ButtonID: 7, MsgID: sent.RecipientMessage.ID, Flags: share.Flags,
		RequestedPeers: []tg.InputPeerClass{&tg.InputPeerUser{UserID: f.otherBot.ID, AccessHash: f.otherBot.AccessHash}},
	}); err == nil {
		t.Fatal("sharing a bot that is not the user's managed bot succeeded")
	}
	if _, err := f.call(f.owner.ID, share); err != nil {
		t.Fatalf("sendBotRequestedPeer: %v", err)
	}
	queued, err := f.updates.ListBotAPIUpdates(ctx, f.manager.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var createdMsg bool
	for _, item := range queued {
		if item.Kind != domain.BotAPIUpdateMessage {
			continue
		}
		list, err := f.messages.GetByIDs(ctx, f.manager.ID, []int{item.MessageID})
		if err != nil || len(list.Messages) == 0 {
			continue
		}
		if m := list.Messages[0]; m.Media != nil && m.Media.ServiceAction != nil &&
			m.Media.ServiceAction.Kind == domain.MessageServiceActionManagedBotCreated && m.Media.ServiceAction.ManagedBotID == botID {
			createdMsg = true
			if action := tgMessageServiceAction(m); action == nil {
				t.Fatal("no MTProto action for managed_bot_created")
			} else if a, ok := action.(*tg.MessageActionManagedBotCreated); !ok || a.BotID != botID {
				t.Fatalf("MTProto action = %#v", action)
			}
		}
	}
	if !createdMsg {
		t.Fatal("managed_bot_created message did not reach the manager's Bot API queue")
	}

	// Token: only the manager reads and replaces it.
	token, err := f.router.BotAPIManagedBotToken(ctx, f.manager.ID, botID, false)
	if err != nil || token != domain.FormatBotToken(botID, oldSecret) {
		t.Fatalf("getManagedBotToken = %q, %v", token, err)
	}
	if _, err := f.router.BotAPIManagedBotToken(ctx, f.otherBot.ID, botID, false); err == nil || err.Error() != "BOTAPI_NOT_MANAGED_BOT" {
		t.Fatalf("non-manager getManagedBotToken err = %v", err)
	}
	if _, err := f.call(f.otherBot.ID, &tg.BotsExportBotTokenRequest{Bot: &tg.InputUser{UserID: botID, AccessHash: created.AccessHash}}); err == nil {
		t.Fatal("non-manager bots.exportBotToken succeeded")
	} else {
		wantRPCError(t, err, "BOT_INVALID")
	}
	got, err = f.call(f.manager.ID, &tg.BotsExportBotTokenRequest{Bot: &tg.InputUser{UserID: botID, AccessHash: created.AccessHash}, Revoke: true})
	if err != nil {
		t.Fatalf("manager exportBotToken revoke: %v", err)
	}
	mtToken := got.(*tg.BotsExportedBotToken).Token
	if mtToken == token {
		t.Fatal("revoke kept the old token")
	}
	replaced, err := f.router.BotAPIManagedBotToken(ctx, f.manager.ID, botID, true)
	if err != nil || replaced == mtToken || replaced == token {
		t.Fatalf("replaceManagedBotToken = %q, %v", replaced, err)
	}
	profile, _, _ = f.botStore.GetBot(ctx, botID)
	if domain.FormatBotToken(botID, profile.TokenSecret) != replaced {
		t.Fatalf("stored token = %q, want the replaced one %q", profile.TokenSecret, replaced)
	}
	if profile.TokenSecret == oldSecret {
		t.Fatal("old token still stored")
	}
	// The Bot API checks a token against the (cached) BotInfo profile: the
	// cache must not keep the old secret alive.
	if cached, found, err := f.bots.BotInfo(ctx, botID); err != nil || !found ||
		domain.FormatBotToken(botID, cached.TokenSecret) != replaced {
		t.Fatalf("BotInfo token after replace = %q, want %q (%v)", cached.TokenSecret, replaced, err)
	}
	if events := f.managedBotEvents(t, botID); len(events) != 3 {
		t.Fatalf("managed_bot updates after two token changes = %d, want 3", len(events))
	}

	// Access settings.
	settings, err := f.router.BotAPIManagedBotAccessSettings(ctx, f.manager.ID, botID)
	if err != nil || settings.Restricted || len(settings.Users) != 0 {
		t.Fatalf("default access settings = %+v, %v", settings, err)
	}
	if _, err := f.router.BotAPISetManagedBotAccessSettings(ctx, f.otherBot.ID, botID, true, nil); err == nil {
		t.Fatal("non-manager setManagedBotAccessSettings succeeded")
	}
	if _, err := f.call(f.otherBot.ID, &tg.BotsGetAccessSettingsRequest{Bot: &tg.InputUser{UserID: botID, AccessHash: created.AccessHash}}); err == nil {
		t.Fatal("non-manager bots.getAccessSettings succeeded")
	} else {
		wantRPCError(t, err, "BOT_INVALID")
	}
	if _, err := f.call(f.owner.ID, &tg.BotsGetAccessSettingsRequest{Bot: &tg.InputUser{UserID: botID, AccessHash: created.AccessHash}}); err == nil {
		t.Fatal("user bots.getAccessSettings succeeded")
	} else {
		wantRPCError(t, err, "USER_BOT_REQUIRED")
	}
	if ok, err := f.router.BotAPISetManagedBotAccessSettings(ctx, f.manager.ID, botID, true, []int64{f.friend.ID, f.owner.ID}); err != nil || !ok {
		t.Fatalf("setManagedBotAccessSettings: %v %v", ok, err)
	}
	settings, err = f.router.BotAPIManagedBotAccessSettings(ctx, f.manager.ID, botID)
	if err != nil || !settings.Restricted || len(settings.Users) != 1 || settings.Users[0].ID != f.friend.ID {
		t.Fatalf("access settings = %+v, %v", settings, err)
	}
	got, err = f.call(f.manager.ID, &tg.BotsGetAccessSettingsRequest{Bot: &tg.InputUser{UserID: botID, AccessHash: created.AccessHash}})
	if err != nil {
		t.Fatalf("bots.getAccessSettings: %v", err)
	}
	if mt := got.(*tg.BotsAccessSettings); !mt.Restricted || len(mt.AddUsers) != 1 {
		t.Fatalf("bots.accessSettings = %#v", mt)
	}
	botPeer := &tg.InputPeerUser{UserID: botID, AccessHash: created.AccessHash}
	if _, err := f.call(f.stranger.ID, &tg.MessagesSendMessageRequest{Peer: botPeer, Message: "hi", RandomID: 501}); err == nil {
		t.Fatal("a stranger wrote to a restricted managed bot")
	} else {
		wantRPCError(t, err, "USER_IS_BLOCKED")
	}
	for i, u := range []domain.User{f.owner, f.friend} {
		if _, err := f.call(u.ID, &tg.MessagesSendMessageRequest{Peer: botPeer, Message: "hi", RandomID: int64(600 + i)}); err != nil {
			t.Fatalf("%s writes to the restricted bot: %v", u.FirstName, err)
		}
	}
	// Lifting the restriction lets everyone in again; add_users is ignored.
	if _, err := f.call(f.manager.ID, &tg.BotsEditAccessSettingsRequest{Bot: &tg.InputUser{UserID: botID, AccessHash: created.AccessHash}}); err != nil {
		t.Fatalf("bots.editAccessSettings: %v", err)
	}
	if _, err := f.call(f.stranger.ID, &tg.MessagesSendMessageRequest{Peer: botPeer, Message: "hi", RandomID: 502}); err != nil {
		t.Fatalf("stranger after lifting the restriction: %v", err)
	}
}

func boolPtr(v bool) *bool { return &v }

func TestManagedBotFlowMemory(t *testing.T) {
	users := memory.NewUserStore()
	dialogs := memory.NewDialogStore()
	runManagedBotFlow(t, newManagedBotFixture(t, managedBotStores{
		users: users, bots: memory.NewBotStore(users), messages: memory.NewMessageStore(dialogs),
		dialogs: dialogs, updates: memory.NewBotAPIUpdateStore(),
	}))
}

func TestManagedBotFlowPostgres(t *testing.T) {
	dsn := os.Getenv("TELESRV_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TELESRV_TEST_POSTGRES_DSN to run the managed bot flow on PostgreSQL")
	}
	if err := postgres.Migrate(dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := postgres.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	runManagedBotFlow(t, newManagedBotFixture(t, managedBotStores{
		users: postgres.NewUserStore(pool), bots: postgres.NewBotStore(pool), messages: postgres.NewMessageStore(pool),
		dialogs: postgres.NewDialogStore(pool), updates: postgres.NewBotAPIUpdateStore(pool),
	}))
}
