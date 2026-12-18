package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	botsapp "telesrv/internal/app/bots"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// wave2-profile: setMyName / setMyDescription / setMyShortDescription per
// language, the fallback to the default texts, what clients see in
// users.getFullUser, MTProto bots.setBotInfo/getBotInfo with lang_code and
// default administrator rights.
func TestBotAPIProfileLocalizedInfo(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	botStore := memory.NewBotStore(users)
	messages := memory.NewMessageStore(memory.NewDialogStore())
	bots := botsapp.NewService(users, botStore, messages)
	owner, err := users.Create(ctx, domain.User{AccessHash: 7301, Phone: "15550007301", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := users.Create(ctx, domain.User{AccessHash: 7302, Phone: "15550007302", FirstName: "Viewer"})
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := bots.CreateBot(ctx, owner.ID, "Profile Bot", "profile_rpc_bot")
	if err != nil {
		t.Fatal(err)
	}
	r := New(Config{DC: 2, IP: "127.0.0.1", Port: 2398}, Deps{Users: appusers.NewService(users), Bots: bots}, zaptest.NewLogger(t), clock.System)

	mustSet := func(lang string, upd domain.BotInfoUpdate) {
		t.Helper()
		if err := r.BotAPISetMyInfo(ctx, bot.ID, lang, upd); err != nil {
			t.Fatalf("BotAPISetMyInfo(%q, %+v): %v", lang, upd, err)
		}
	}
	mustSet("", domain.BotInfoUpdate{SetDescription: true, Description: "default description"})
	mustSet("", domain.BotInfoUpdate{SetAbout: true, About: "default about"})
	mustSet("uk", domain.BotInfoUpdate{SetName: true, Name: "Бот профілю"})
	mustSet("uk", domain.BotInfoUpdate{SetDescription: true, Description: "опис"})

	got, err := r.BotAPIGetMyInfo(ctx, bot.ID, "uk")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Бот профілю" || got.Description != "опис" || got.About != "default about" {
		t.Fatalf("uk info = %+v, want localized name/description and default about", got)
	}
	got, err = r.BotAPIGetMyInfo(ctx, bot.ID, "de")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Profile Bot" || got.Description != "default description" {
		t.Fatalf("de info = %+v, want the defaults", got)
	}
	if _, err := r.BotAPIGetMyInfo(ctx, bot.ID, "ukr"); err == nil || err.Error() != "LANG_CODE_INVALID" {
		t.Fatalf("bad language err = %v", err)
	}

	// The viewer's client language picks the description users see.
	descriptionSeen := func(lang string) (string, string) {
		t.Helper()
		viewerCtx := WithClientInfo(WithUserID(ctx, viewer.ID), ClientInfo{LangCode: lang})
		full, err := r.onUsersGetFullUser(viewerCtx, &tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash})
		if err != nil {
			t.Fatalf("getFullUser: %v", err)
		}
		info, _ := full.FullUser.GetBotInfo()
		return info.Description, full.FullUser.About
	}
	if desc, about := descriptionSeen("uk"); desc != "опис" || about != "default about" {
		t.Fatalf("uk viewer sees %q / %q", desc, about)
	}
	if desc, _ := descriptionSeen("en"); desc != "default description" {
		t.Fatalf("en viewer sees %q", desc)
	}

	// An empty value removes the language's override.
	mustSet("uk", domain.BotInfoUpdate{SetDescription: true, Description: ""})
	if got, _ := r.BotAPIGetMyInfo(ctx, bot.ID, "uk"); got.Description != "default description" || got.Name != "Бот профілю" {
		t.Fatalf("after reset uk = %+v", got)
	}

	// MTProto bots.setBotInfo / getBotInfo with lang_code use the same storage
	// and never touch the default columns.
	botCtx := WithUserID(ctx, bot.ID)
	if ok, err := r.onBotsSetBotInfo(botCtx, &tg.BotsSetBotInfoRequest{LangCode: "de", Name: "Profilbot", Flags: 1 << 3}); err != nil || !ok {
		t.Fatalf("setBotInfo de: ok=%v err=%v", ok, err)
	}
	info, err := r.onBotsGetBotInfo(botCtx, &tg.BotsGetBotInfoRequest{LangCode: "de"})
	if err != nil || info.Name != "Profilbot" {
		t.Fatalf("getBotInfo de = %+v err=%v", info, err)
	}
	info, err = r.onBotsGetBotInfo(botCtx, &tg.BotsGetBotInfoRequest{})
	if err != nil || info.Name != "Profile Bot" {
		t.Fatalf("getBotInfo default = %+v err=%v", info, err)
	}

	// Default administrator rights reach userFull.bot_group_admin_rights.
	if err := r.BotAPISetMyDefaultAdminRights(ctx, bot.ID, false, domain.ChannelAdminRights{ManageChat: true, PinMessages: true, PostMessages: true}); err != nil {
		t.Fatal(err)
	}
	rights, err := r.BotAPIGetMyDefaultAdminRights(ctx, bot.ID, false)
	if err != nil || !rights.PinMessages || rights.PostMessages {
		t.Fatalf("group rights = %+v err=%v (post_messages must be dropped for groups)", rights, err)
	}
	if rights, err := r.BotAPIGetMyDefaultAdminRights(ctx, bot.ID, true); err != nil || rights != (domain.ChannelAdminRights{}) {
		t.Fatalf("channel rights = %+v err=%v", rights, err)
	}
	full, err := r.onUsersGetFullUser(WithUserID(ctx, viewer.ID), &tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash})
	if err != nil {
		t.Fatal(err)
	}
	if groupRights, ok := full.FullUser.GetBotGroupAdminRights(); !ok || !groupRights.PinMessages {
		t.Fatalf("bot_group_admin_rights = %+v ok=%v", groupRights, ok)
	}
	// MTProto bots.setBotBroadcastDefaultAdminRights stores the channel rights.
	if ok, err := r.onBotsSetBotBroadcastDefaultAdminRights(botCtx, tg.ChatAdminRights{PostMessages: true}); err != nil || !ok {
		t.Fatalf("setBotBroadcastDefaultAdminRights ok=%v err=%v", ok, err)
	}
	if rights, _ := r.BotAPIGetMyDefaultAdminRights(ctx, bot.ID, true); !rights.PostMessages {
		t.Fatalf("channel rights after MTProto set = %+v", rights)
	}
}
