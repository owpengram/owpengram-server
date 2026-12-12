package bots

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

func TestEnsureBuiltinWebAppSecret(t *testing.T) {
	svc, _, bots, _ := newTestService(t)
	ctx := context.Background()
	// The seed leaves the built-in bots without a secret: no token to sign with.
	if _, err := svc.BuiltinWebAppToken(ctx, domain.BotFatherUserID); err == nil {
		t.Fatal("BuiltinWebAppToken of a secretless bot succeeded")
	}
	created, err := svc.EnsureBuiltinWebAppSecret(ctx, domain.BotFatherUserID)
	if err != nil || !created {
		t.Fatalf("first ensure: created=%v err=%v", created, err)
	}
	token, err := svc.BuiltinWebAppToken(ctx, domain.BotFatherUserID)
	if err != nil {
		t.Fatalf("BuiltinWebAppToken: %v", err)
	}
	id, secret, ok := domain.ParseBotToken(token)
	if !ok || id != domain.BotFatherUserID || len(secret) < 30 {
		t.Fatalf("token = %q", token)
	}
	if created, err := svc.EnsureBuiltinWebAppSecret(ctx, domain.BotFatherUserID); err != nil || created {
		t.Fatalf("second ensure rewrote the secret: created=%v err=%v", created, err)
	}
	profile, _, _ := bots.GetBot(ctx, domain.BotFatherUserID)
	if profile.TokenSecret != secret {
		t.Fatal("stored secret differs from the token")
	}
	// Only the built-in mini app bots qualify.
	if _, err := svc.EnsureBuiltinWebAppSecret(ctx, domain.StickersBotUserID); err == nil {
		t.Fatal("ensure on @Stickers succeeded")
	}
}

func TestSyncBuiltinMenuButtonSeedsResetsAndIsIdempotent(t *testing.T) {
	svc, _, bots, _ := newTestService(t)
	ctx := context.Background()
	const appURL = "https://me.example.org/miniapps/botfather/"

	changed, err := svc.SyncBuiltinMenuButton(ctx, domain.BotFatherUserID, "Open", appURL, "/miniapps/")
	if err != nil || !changed {
		t.Fatalf("seed: changed=%v err=%v", changed, err)
	}
	profile, _, _ := bots.GetBot(ctx, domain.BotFatherUserID)
	want := domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: "Open", URL: appURL}
	if profile.MenuButton != want || !profile.HasMainApp {
		t.Fatalf("after seed: button=%+v main=%v", profile.MenuButton, profile.HasMainApp)
	}
	app, found, err := bots.GetMainBotApp(ctx, domain.BotFatherUserID)
	if err != nil || !found || app.URL != appURL || app.Inactive {
		t.Fatalf("main app after seed: %+v found=%v err=%v", app, found, err)
	}

	if changed, err := svc.SyncBuiltinMenuButton(ctx, domain.BotFatherUserID, "Open", appURL, "/miniapps/"); err != nil || changed {
		t.Fatalf("re-seed: changed=%v err=%v", changed, err)
	}

	// A new public address moves the button.
	const moved = "https://new.example.org/miniapps/botfather/"
	if changed, err := svc.SyncBuiltinMenuButton(ctx, domain.BotFatherUserID, "Open", moved, "/miniapps/"); err != nil || !changed {
		t.Fatalf("move: changed=%v err=%v", changed, err)
	}
	if profile, _, _ := bots.GetBot(ctx, domain.BotFatherUserID); profile.MenuButton.URL != moved {
		t.Fatalf("after move: %+v", profile.MenuButton)
	}

	// Turned off: our button goes back to the default and the main app is
	// deactivated, so no "Open" button points at a 404.
	if changed, err := svc.SyncBuiltinMenuButton(ctx, domain.BotFatherUserID, "", "", "/miniapps/"); err != nil || !changed {
		t.Fatalf("reset: changed=%v err=%v", changed, err)
	}
	profile, _, _ = bots.GetBot(ctx, domain.BotFatherUserID)
	if profile.MenuButton.Type != domain.BotMenuButtonDefault {
		t.Fatalf("after reset: %+v", profile.MenuButton)
	}
	if app, found, _ := bots.GetMainBotApp(ctx, domain.BotFatherUserID); found && !app.Inactive {
		t.Fatalf("main app still active after reset: %+v", app)
	}
	if changed, err := svc.SyncBuiltinMenuButton(ctx, domain.BotFatherUserID, "", "", "/miniapps/"); err != nil || changed {
		t.Fatalf("second reset: changed=%v err=%v", changed, err)
	}

	// A button an operator set to something else is left alone on reset.
	other := domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: "Docs", URL: "https://docs.example.org/"}
	if _, err := svc.SetBotMenuButton(ctx, domain.BotFatherUserID, other); err != nil {
		t.Fatal(err)
	}
	if changed, err := svc.SyncBuiltinMenuButton(ctx, domain.BotFatherUserID, "", "", "/miniapps/"); err != nil || changed {
		t.Fatalf("reset of a foreign button: changed=%v err=%v", changed, err)
	}

	if _, err := svc.SyncBuiltinMenuButton(ctx, domain.GifBotUserID, "Open", appURL, "/miniapps/"); err == nil {
		t.Fatal("sync on @gif succeeded")
	}
}
