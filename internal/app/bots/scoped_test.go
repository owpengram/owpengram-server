package bots

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

func TestScopedBotCommandsStoredAndResolvedInTelegramOrder(t *testing.T) {
	svc, users, _, _ := newTestService(t)
	owner := newOwner(t, users, "+2000")
	bot := makeBot(t, svc, owner, "Scoped Bot", "scoped_test_bot")
	ctx := context.Background()
	cmd := func(name string) []domain.BotCommand {
		return []domain.BotCommand{{Command: name, Description: name}}
	}
	if _, err := svc.SetBotCommands(ctx, bot.ID, cmd("start")); err != nil {
		t.Fatal(err)
	}
	before, _, _ := users.ByID(ctx, bot.ID)
	allPrivate := domain.BotCommandScope{Type: domain.BotCommandScopeAllPrivateChats}
	if err := svc.SetScopedBotCommands(ctx, bot.ID, allPrivate, "", cmd("private")); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetScopedBotCommands(ctx, bot.ID, allPrivate, "UK", cmd("pryvatni")); err != nil {
		t.Fatal(err)
	}
	chat := domain.BotCommandScope{Type: domain.BotCommandScopeChat, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 77}}
	if err := svc.SetScopedBotCommands(ctx, bot.ID, chat, "", cmd("only77")); err != nil {
		t.Fatal(err)
	}
	after, _, _ := users.ByID(ctx, bot.ID)
	if after.BotInfoVersion <= before.BotInfoVersion {
		t.Fatalf("bot_info_version %d -> %d, want a bump", before.BotInfoVersion, after.BotInfoVersion)
	}
	// The default bucket is untouched.
	if got, _ := svc.GetBotCommands(ctx, bot.ID); len(got) != 1 || got[0].Command != "start" {
		t.Fatalf("default commands = %#v", got)
	}
	if got, _ := svc.GetScopedBotCommands(ctx, bot.ID, allPrivate, "uk"); len(got) != 1 || got[0].Command != "pryvatni" {
		t.Fatalf("uk bucket = %#v", got)
	}

	resolve := func(buckets []domain.BotCommandBucket) string {
		t.Helper()
		commands, found, err := svc.ResolveBotCommands(ctx, bot.ID, buckets)
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			return "<default>"
		}
		return commands[0].Command
	}
	if got := resolve(domain.BotCommandBucketsForPrivateChat(77, "uk")); got != "only77" {
		t.Fatalf("user 77 = %s, want the chat scope", got)
	}
	if got := resolve(domain.BotCommandBucketsForPrivateChat(78, "uk")); got != "pryvatni" {
		t.Fatalf("user 78 uk = %s", got)
	}
	if got := resolve(domain.BotCommandBucketsForPrivateChat(78, "en")); got != "private" {
		t.Fatalf("user 78 en = %s", got)
	}
	if got := resolve(domain.BotCommandBucketsForGroup(5, 78, false, "en")); got != "<default>" {
		t.Fatalf("group member = %s, want the default list", got)
	}
	admins := domain.BotCommandScope{Type: domain.BotCommandScopeAllChatAdministrators}
	if err := svc.SetScopedBotCommands(ctx, bot.ID, admins, "", cmd("ban")); err != nil {
		t.Fatal(err)
	}
	if got := resolve(domain.BotCommandBucketsForGroup(5, 78, true, "en")); got != "ban" {
		t.Fatalf("group admin = %s", got)
	}
	if got := resolve(domain.BotCommandBucketsForGroup(5, 78, false, "en")); got != "<default>" {
		t.Fatalf("group member after admin scope = %s", got)
	}
	// Deleting a bucket falls back to the broader scope.
	if err := svc.SetScopedBotCommands(ctx, bot.ID, chat, "", nil); err != nil {
		t.Fatal(err)
	}
	if got := resolve(domain.BotCommandBucketsForPrivateChat(77, "")); got != "private" {
		t.Fatalf("user 77 after delete = %s", got)
	}
	// Scope + language "" on default goes to the profile list.
	if err := svc.SetScopedBotCommands(ctx, bot.ID, domain.BotCommandScope{Type: domain.BotCommandScopeDefault}, "", cmd("newstart")); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.GetBotCommands(ctx, bot.ID); len(got) != 1 || got[0].Command != "newstart" {
		t.Fatalf("default commands = %#v", got)
	}
	if err := svc.SetScopedBotCommands(ctx, bot.ID, allPrivate, "eng", cmd("x")); !errors.Is(err, domain.ErrBotCommandLangCodeInvalid) {
		t.Fatalf("bad language err = %v", err)
	}
	badMember := domain.BotCommandScope{Type: domain.BotCommandScopeChatMember, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 77}, UserID: 1}
	if err := svc.SetScopedBotCommands(ctx, bot.ID, badMember, "", cmd("x")); !errors.Is(err, domain.ErrBotCommandScopeInvalid) {
		t.Fatalf("chat_member in a private chat err = %v", err)
	}
	if err := svc.SetScopedBotCommands(ctx, bot.ID, allPrivate, "", []domain.BotCommand{{Command: "Bad Name!", Description: "x"}}); !errors.Is(err, domain.ErrBotCommandInvalid) {
		t.Fatalf("bad command err = %v", err)
	}
}

func TestBotUserMenuButtonIsPerUser(t *testing.T) {
	svc, users, _, _ := newTestService(t)
	owner := newOwner(t, users, "+2001")
	bot := makeBot(t, svc, owner, "Menu Bot", "menu_scoped_bot")
	ctx := context.Background()
	button := domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: "Shop", URL: "https://example.com/shop"}
	if err := svc.SetBotUserMenuButton(ctx, bot.ID, 77, button); err != nil {
		t.Fatal(err)
	}
	if got, found, _ := svc.GetBotUserMenuButton(ctx, bot.ID, 77); !found || got != button {
		t.Fatalf("user 77 button = %#v found=%v", got, found)
	}
	if _, found, _ := svc.GetBotUserMenuButton(ctx, bot.ID, 78); found {
		t.Fatal("user 78 got user 77's button")
	}
	if global, _ := svc.GetBotMenuButton(ctx, bot.ID); global.Type != domain.BotMenuButtonDefault {
		t.Fatalf("bot-wide button changed: %#v", global)
	}
	if err := svc.SetBotUserMenuButton(ctx, bot.ID, 77, domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: "x", URL: "http://insecure"}); !errors.Is(err, domain.ErrBotMenuButtonInvalid) {
		t.Fatalf("insecure url err = %v", err)
	}
	if err := svc.SetBotUserMenuButton(ctx, bot.ID, 77, domain.BotMenuButton{Type: domain.BotMenuButtonDefault}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := svc.GetBotUserMenuButton(ctx, bot.ID, 77); found {
		t.Fatal("default did not remove the per-user button")
	}
}
