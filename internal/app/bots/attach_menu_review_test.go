package bots

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

// A bot that sets a web app menu button registers for the attachment menu
// under its own name (not the main app's short name "main"), pending review:
// clients see nothing until an operator approves it, and a re-registration
// never resets the operator's decision.
func TestMenuButtonRegistersAttachMenuPendingUnderBotName(t *testing.T) {
	svc, users, store, _ := newTestService(t)
	ctx := context.Background()
	owner := newOwner(t, users, "15550009101")
	bot, _, err := svc.CreateBot(ctx, owner.ID, "VPN", "attach_vpn_bot")
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	button := domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: "Open", URL: "https://vpn.example.org/app"}
	if _, err := svc.SetBotMenuButton(ctx, bot.ID, button); err != nil {
		t.Fatalf("set menu button: %v", err)
	}
	row, found, err := store.GetAttachMenuBot(ctx, bot.ID)
	if err != nil || !found {
		t.Fatalf("registration: found=%v err=%v", found, err)
	}
	if row.ShortName != "VPN" {
		t.Fatalf("label = %q, want the bot's name", row.ShortName)
	}
	if row.ReviewStatus != domain.AttachMenuReviewPending || row.Promoted {
		t.Fatalf("new registration = %+v, want pending, not promoted", row)
	}
	if _, found, _ := svc.GetAttachMenuBot(ctx, bot.ID); found {
		t.Fatal("pending bot visible to clients")
	}
	if list, _ := svc.ListAttachMenuBots(ctx); len(list) != 0 {
		t.Fatalf("client catalog = %+v, want empty while pending", list)
	}
	if profile, _, _ := store.GetBot(ctx, bot.ID); profile.HasAttachMenu {
		t.Fatal("pending bot carries bot_attach_menu")
	}

	if err := svc.SetAttachMenuBotReview(ctx, bot.ID, domain.AttachMenuReviewApproved, false, "op"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if got, found, _ := svc.GetAttachMenuBot(ctx, bot.ID); !found || got.ReviewedBy != "op" {
		t.Fatalf("approved bot = %+v found=%v", got, found)
	}
	if profile, _, _ := store.GetBot(ctx, bot.ID); !profile.HasAttachMenu {
		t.Fatal("approved bot lost bot_attach_menu")
	}
	// The bot sets its button again: still approved.
	button.URL = "https://vpn.example.org/app2"
	if _, err := svc.SetBotMenuButton(ctx, bot.ID, button); err != nil {
		t.Fatalf("set menu button again: %v", err)
	}
	if got, found, _ := svc.GetAttachMenuBot(ctx, bot.ID); !found || !got.Approved() {
		t.Fatalf("re-registration reset the review: %+v found=%v", got, found)
	}
	// Promotion needs approval; disabling drops it.
	if err := svc.SetAttachMenuBotReview(ctx, bot.ID, domain.AttachMenuReviewDisabled, true, "op"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if row, _, _ := store.GetAttachMenuBot(ctx, bot.ID); row.Promoted || row.ReviewStatus != domain.AttachMenuReviewDisabled {
		t.Fatalf("disabled row = %+v", row)
	}
	if _, found, _ := svc.GetAttachMenuBot(ctx, bot.ID); found {
		t.Fatal("disabled bot visible to clients")
	}
}

// Built-in bots open their mini apps from the menu button only: setting it
// creates no attach-menu entry, and they cannot be registered or approved.
func TestSystemBotsNeverGetAttachMenuEntry(t *testing.T) {
	svc, _, store, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.SyncBuiltinMenuButton(ctx, domain.BotFatherUserID, "Open", "https://me.example.org/miniapps/botfather/", "/miniapps/"); err != nil {
		t.Fatalf("sync builtin menu button: %v", err)
	}
	if _, found, _ := store.GetAttachMenuBot(ctx, domain.BotFatherUserID); found {
		t.Fatal("BotFather's menu button created an attach-menu entry")
	}
	if _, err := svc.UpsertAttachMenuBot(ctx, domain.PremiumBotUserID, domain.BotAttachMenuBot{ShowInAttachMenu: true}); !errors.Is(err, domain.ErrBotAttachMenuInvalid) {
		t.Fatalf("register system bot err = %v, want ErrBotAttachMenuInvalid", err)
	}
	if err := svc.SetAttachMenuBotReview(ctx, domain.BotFatherUserID, domain.AttachMenuReviewApproved, false, "op"); !errors.Is(err, domain.ErrBotAttachMenuInvalid) {
		t.Fatalf("approve system bot err = %v, want ErrBotAttachMenuInvalid", err)
	}
}

func TestAttachMenuLabel(t *testing.T) {
	if got := AttachMenuLabel("  My Bot ", "my_bot"); got != "My Bot" {
		t.Fatalf("label = %q", got)
	}
	if got := AttachMenuLabel("", "my_bot"); got != "my_bot" {
		t.Fatalf("label without name = %q", got)
	}
}
