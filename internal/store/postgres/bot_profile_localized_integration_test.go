package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

func TestBotLocalizedInfoAndDefaultAdminRightsPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	users := NewUserStore(pool)
	bots := NewBotStore(pool)
	botID := domain.BotFatherUserID
	before, _, err := users.ByID(ctx, botID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM bot_localized_info WHERE bot_user_id = $1`, botID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM bot_default_admin_rights WHERE bot_user_id = $1`, botID)
	})
	version, err := bots.SetBotLocalizedInfo(ctx, botID, "uk", domain.BotInfoUpdate{SetName: true, Name: "Батько"})
	if err != nil {
		t.Fatalf("set uk name: %v", err)
	}
	if version <= before.BotInfoVersion {
		t.Fatalf("bot_info_version %d -> %d", before.BotInfoVersion, version)
	}
	if _, err := bots.SetBotLocalizedInfo(ctx, botID, "uk", domain.BotInfoUpdate{SetDescription: true, Description: "опис"}); err != nil {
		t.Fatalf("set uk description: %v", err)
	}
	got, found, err := bots.GetBotLocalizedInfo(ctx, botID, "uk")
	if err != nil || !found || got.Name != "Батько" || got.Description != "опис" || got.HasAbout {
		t.Fatalf("uk = %+v found=%v err=%v", got, found, err)
	}
	if _, err := bots.SetBotLocalizedInfo(ctx, botID, "uk", domain.BotInfoUpdate{SetName: true, SetDescription: true}); err != nil {
		t.Fatalf("clear uk: %v", err)
	}
	if _, found, _ := bots.GetBotLocalizedInfo(ctx, botID, "uk"); found {
		t.Fatal("cleared language still stored")
	}
	if _, err := bots.SetBotLocalizedInfo(ctx, -1, "uk", domain.BotInfoUpdate{SetName: true, Name: "x"}); err == nil {
		t.Fatal("localized info for a missing bot accepted")
	}

	rights := domain.ChannelAdminRights{ManageChat: true, PinMessages: true}
	if _, err := bots.SetBotDefaultAdminRights(ctx, botID, false, rights); err != nil {
		t.Fatalf("set rights: %v", err)
	}
	stored, found, err := bots.GetBotDefaultAdminRights(ctx, botID, false)
	if err != nil || !found || stored != rights {
		t.Fatalf("rights = %+v found=%v err=%v", stored, found, err)
	}
	if _, found, _ := bots.GetBotDefaultAdminRights(ctx, botID, true); found {
		t.Fatal("channel rights found")
	}
	if _, err := bots.SetBotDefaultAdminRights(ctx, botID, false, domain.ChannelAdminRights{}); err != nil {
		t.Fatalf("clear rights: %v", err)
	}
	if _, found, _ := bots.GetBotDefaultAdminRights(ctx, botID, false); found {
		t.Fatal("cleared rights still stored")
	}
}
