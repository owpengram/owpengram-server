package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

func TestBotScopedCommandsAndMenuButtonsPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	users := NewUserStore(pool)
	bots := NewBotStore(pool)
	botID := domain.BotFatherUserID
	before, _, err := users.ByID(ctx, botID)
	if err != nil {
		t.Fatal(err)
	}
	private := domain.BotCommandBucket{Scope: "all_private_chats", LangCode: "uk"}
	chat := domain.BotCommandBucket{Scope: "chat:user:42"}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM bot_scoped_commands WHERE bot_user_id = $1`, botID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM bot_user_menu_buttons WHERE bot_user_id = $1`, botID)
	})
	if _, err := bots.SetBotScopedCommands(ctx, botID, private, []domain.BotCommand{{Command: "a", Description: "A"}}); err != nil {
		t.Fatalf("set uk: %v", err)
	}
	version, err := bots.SetBotScopedCommands(ctx, botID, chat, []domain.BotCommand{{Command: "b", Description: "B"}})
	if err != nil {
		t.Fatalf("set chat: %v", err)
	}
	if version <= before.BotInfoVersion {
		t.Fatalf("bot_info_version %d -> %d", before.BotInfoVersion, version)
	}
	got, err := bots.GetBotScopedCommands(ctx, botID, []domain.BotCommandBucket{private, chat, {Scope: "all_group_chats"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[private][0].Command != "a" || got[chat][0].Command != "b" {
		t.Fatalf("scoped commands = %#v", got)
	}
	if _, err := bots.SetBotScopedCommands(ctx, botID, chat, nil); err != nil {
		t.Fatalf("delete chat: %v", err)
	}
	if got, _ := bots.GetBotScopedCommands(ctx, botID, []domain.BotCommandBucket{chat}); len(got) != 0 {
		t.Fatalf("deleted bucket = %#v", got)
	}
	if _, err := bots.SetBotScopedCommands(ctx, -1, chat, []domain.BotCommand{{Command: "x", Description: "x"}}); err == nil {
		t.Fatal("scoped commands for a missing bot accepted")
	}

	button := domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: "Shop", URL: "https://example.com/shop"}
	if err := bots.SetBotUserMenuButton(ctx, botID, 42, button); err != nil {
		t.Fatal(err)
	}
	if stored, found, err := bots.GetBotUserMenuButton(ctx, botID, 42); err != nil || !found || stored != button {
		t.Fatalf("menu button = %#v found=%v err=%v", stored, found, err)
	}
	if err := bots.SetBotUserMenuButton(ctx, botID, 42, domain.BotMenuButton{Type: domain.BotMenuButtonDefault}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := bots.GetBotUserMenuButton(ctx, botID, 42); found {
		t.Fatal("default did not delete the per-user button")
	}
	if err := bots.SetBotUserMenuButton(ctx, -1, 42, button); err == nil {
		t.Fatal("menu button for a missing bot accepted")
	}
}
