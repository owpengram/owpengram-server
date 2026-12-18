package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	botsapp "telesrv/internal/app/bots"
	appchannels "telesrv/internal/app/channels"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// P1-5 / P1-12: commands set per scope and language and menu buttons set per
// private chat reach each client's botInfo the way Telegram picks them.
func TestScopedBotCommandsAndMenuButtonReachClients(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	botStore := memory.NewBotStore(users)
	dialogs := memory.NewDialogStore()
	messages := memory.NewMessageStore(dialogs)
	bots := botsapp.NewService(users, botStore, messages)
	channelStore := memory.NewChannelStore()
	channels := appchannels.NewService(channelStore, appchannels.WithBotProfileResolver(bots))

	owner, err := users.Create(ctx, domain.User{AccessHash: 6301, Phone: "15550006301", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	friend, err := users.Create(ctx, domain.User{AccessHash: 6302, Phone: "15550006302", FirstName: "Friend"})
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := bots.CreateBot(ctx, owner.ID, "Scoped Bot", "scoped_rpc_bot")
	if err != nil {
		t.Fatal(err)
	}
	r := New(Config{DC: 2, IP: "127.0.0.1", Port: 2398}, Deps{
		Users:    appusers.NewService(users),
		Channels: channels,
		Bots:     bots,
	}, zaptest.NewLogger(t), clock.System)
	ownerCtx := WithUserID(ctx, owner.ID)
	friendCtx := WithUserID(ctx, friend.ID)
	botCtx := WithUserID(ctx, bot.ID)
	cmds := func(name string) []tg.BotCommand { return []tg.BotCommand{{Command: name, Description: name}} }
	set := func(scope tg.BotCommandScopeClass, lang, name string) {
		t.Helper()
		if ok, err := r.onBotsSetBotCommands(botCtx, &tg.BotsSetBotCommandsRequest{Scope: scope, LangCode: lang, Commands: cmds(name)}); err != nil || !ok {
			t.Fatalf("setBotCommands %T %q: ok=%v err=%v", scope, lang, ok, err)
		}
	}
	set(&tg.BotCommandScopeDefault{}, "", "start")
	set(&tg.BotCommandScopeUsers{}, "", "private")
	set(&tg.BotCommandScopeUsers{}, "uk", "pryvatni")
	set(&tg.BotCommandScopePeer{Peer: &tg.InputPeerUser{UserID: friend.ID, AccessHash: friend.AccessHash}}, "", "friendonly")

	got, err := r.onBotsGetBotCommands(botCtx, &tg.BotsGetBotCommandsRequest{Scope: &tg.BotCommandScopeUsers{}, LangCode: "uk"})
	if err != nil || len(got) != 1 || got[0].Command != "pryvatni" {
		t.Fatalf("getBotCommands users/uk = %+v err=%v", got, err)
	}

	commandsSeenBy := func(viewerCtx context.Context, lang string) string {
		t.Helper()
		viewerCtx = WithClientInfo(viewerCtx, ClientInfo{LangCode: lang})
		full, err := r.onUsersGetFullUser(viewerCtx, &tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash})
		if err != nil {
			t.Fatalf("getFullUser: %v", err)
		}
		info, ok := full.FullUser.GetBotInfo()
		if !ok || len(info.Commands) != 1 {
			t.Fatalf("bot_info = %+v", info)
		}
		return info.Commands[0].Command
	}
	if got := commandsSeenBy(ownerCtx, "uk"); got != "pryvatni" {
		t.Fatalf("owner/uk sees %s", got)
	}
	// Same viewer, other language: the per-(viewer, bot) cache must not leak uk.
	if got := commandsSeenBy(ownerCtx, "en"); got != "private" {
		t.Fatalf("owner/en sees %s", got)
	}
	if got := commandsSeenBy(friendCtx, "uk"); got != "friendonly" {
		t.Fatalf("friend sees %s", got)
	}

	// Per-user menu button: only the friend's chat gets it.
	if ok, err := r.onBotsSetBotMenuButton(botCtx, &tg.BotsSetBotMenuButtonRequest{
		UserID: &tg.InputUser{UserID: friend.ID, AccessHash: friend.AccessHash},
		Button: &tg.BotMenuButton{Text: "Shop", URL: "https://example.com/shop"},
	}); err != nil || !ok {
		t.Fatalf("setBotMenuButton user: ok=%v err=%v", ok, err)
	}
	menuSeenBy := func(viewerCtx context.Context) tg.BotMenuButtonClass {
		t.Helper()
		full, err := r.onUsersGetFullUser(viewerCtx, &tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash})
		if err != nil {
			t.Fatalf("getFullUser: %v", err)
		}
		info, _ := full.FullUser.GetBotInfo()
		button, _ := info.GetMenuButton()
		return button
	}
	if button, ok := menuSeenBy(friendCtx).(*tg.BotMenuButton); !ok || button.URL != "https://example.com/shop" {
		t.Fatalf("friend menu button = %#v", menuSeenBy(friendCtx))
	}
	if _, ok := menuSeenBy(ownerCtx).(*tg.BotMenuButtonDefault); !ok {
		t.Fatalf("owner menu button = %#v, want default", menuSeenBy(ownerCtx))
	}
	if button, err := r.onBotsGetBotMenuButton(botCtx, &tg.InputUser{UserID: friend.ID, AccessHash: friend.AccessHash}); err != nil {
		t.Fatal(err)
	} else if _, ok := button.(*tg.BotMenuButton); !ok {
		t.Fatalf("getBotMenuButton friend = %#v", button)
	}
	if button, err := r.onBotsGetBotMenuButton(botCtx, &tg.InputUserEmpty{}); err != nil {
		t.Fatal(err)
	} else if _, ok := button.(*tg.BotMenuButtonDefault); !ok {
		t.Fatalf("bot-wide menu button = %#v", button)
	}

	// Groups: admins see the all_chat_administrators list, members the default.
	created, err := r.onMessagesCreateChat(ownerCtx, &tg.MessagesCreateChatRequest{
		Users: []tg.InputUserClass{&tg.InputUser{UserID: friend.ID, AccessHash: friend.AccessHash}},
		Title: "Scoped Commands Group",
	})
	if err != nil {
		t.Fatal(err)
	}
	channel := created.Updates.(*tg.Updates).Chats[0].(*tg.Channel)
	inputChannel := &tg.InputChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash}
	if _, err := r.onChannelsInviteToChannel(ownerCtx, &tg.ChannelsInviteToChannelRequest{
		Channel: inputChannel,
		Users:   []tg.InputUserClass{&tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash}},
	}); err != nil {
		t.Fatalf("invite bot: %v", err)
	}
	set(&tg.BotCommandScopeChatAdmins{}, "", "ban")
	groupCommandsSeenBy := func(viewerCtx context.Context) string {
		t.Helper()
		full, err := r.onChannelsGetFullChannel(viewerCtx, inputChannel)
		if err != nil {
			t.Fatalf("getFullChannel: %v", err)
		}
		infos := full.FullChat.(*tg.ChannelFull).BotInfo
		if len(infos) != 1 || len(infos[0].Commands) != 1 {
			t.Fatalf("channel bot_info = %+v", infos)
		}
		return infos[0].Commands[0].Command
	}
	for i := 0; i < 2; i++ { // second round is served from the projection cache
		if got := groupCommandsSeenBy(ownerCtx); got != "ban" {
			t.Fatalf("group creator sees %s", got)
		}
		if got := groupCommandsSeenBy(friendCtx); got != "start" {
			t.Fatalf("group member sees %s", got)
		}
	}
}
