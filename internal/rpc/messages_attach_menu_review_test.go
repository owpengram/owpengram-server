package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
	"telesrv/internal/seed/attachmenuicon"
)

func attachMenuList(t *testing.T, f inlineBotRPCTestFixture, userID int64) []tg.AttachMenuBot {
	t.Helper()
	got, err := f.router.onMessagesGetAttachMenuBots(WithUserID(context.Background(), userID), 0)
	if err != nil {
		t.Fatalf("getAttachMenuBots: %v", err)
	}
	list, ok := got.(*tg.AttachMenuBots)
	if !ok {
		t.Fatalf("getAttachMenuBots = %T", got)
	}
	return list.Bots
}

func registerAttachMenuBot(t *testing.T, f inlineBotRPCTestFixture) {
	t.Helper()
	button := domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: "Open", URL: "https://app.example.org/"}
	if _, err := f.bots.SetBotMenuButton(context.Background(), f.bot.ID, button); err != nil {
		t.Fatalf("set menu button: %v", err)
	}
}

func iconNames(icons []tg.AttachMenuBotIcon) map[string]int64 {
	out := map[string]int64{}
	for _, icon := range icons {
		if doc, ok := icon.Icon.(*tg.Document); ok {
			out[icon.Name] = doc.ID
		}
	}
	return out
}

// A bot registered by its web app menu button is invisible until approved;
// once approved it is labelled with its name (never "main"), carries the
// server's default icon, and is listed only for users who added it unless
// it is promoted.
func TestAttachMenuReviewLabelIconAndVisibility(t *testing.T) {
	ctx := context.Background()
	f := newInlineBotRPCTestFixture(t)
	f.files.docs[attachmenuicon.DocumentID] = domain.Document{
		ID: attachmenuicon.DocumentID, AccessHash: attachmenuicon.DocumentAccessHash, DCID: 2,
		MimeType: attachmenuicon.MimeType, Size: int64(len(attachmenuicon.SVG)),
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: attachmenuicon.FileName}},
	}
	ownerCtx := WithUserID(ctx, f.owner.ID)
	registerAttachMenuBot(t, f)

	// Pending: nothing reaches clients.
	if _, err := f.router.onMessagesGetAttachMenuBot(ownerCtx, inputUser(f.bot)); !tgerr.Is(err, "BOT_INVALID") {
		t.Fatalf("pending getAttachMenuBot err = %v, want BOT_INVALID", err)
	}
	if bots := attachMenuList(t, f, f.owner.ID); len(bots) != 0 {
		t.Fatalf("pending bot listed: %+v", bots)
	}

	if err := f.bots.SetAttachMenuBotReview(ctx, f.bot.ID, domain.AttachMenuReviewApproved, false, "op"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	// Approved but never added: not in anyone's menu.
	if bots := attachMenuList(t, f, f.owner.ID); len(bots) != 0 {
		t.Fatalf("approved bot listed for a user who never added it: %+v", bots)
	}
	one, err := f.router.onMessagesGetAttachMenuBot(ownerCtx, inputUser(f.bot))
	if err != nil {
		t.Fatalf("getAttachMenuBot: %v", err)
	}
	if one.Bot.ShortName != f.bot.FirstName || one.Bot.ShortName == "main" {
		t.Fatalf("label = %q, want %q", one.Bot.ShortName, f.bot.FirstName)
	}
	if !one.Bot.Inactive {
		t.Fatal("not-added bot is not inactive")
	}
	icons := iconNames(one.Bot.Icons)
	for _, name := range attachmenuicon.IconNames {
		if icons[name] != attachmenuicon.DocumentID {
			t.Fatalf("icon %q = %d, want the default icon document (icons %v)", name, icons[name], icons)
		}
	}

	// The user adds it: listed, active, under the bot's name.
	if ok, err := f.router.onMessagesToggleBotInAttachMenu(ownerCtx, &tg.MessagesToggleBotInAttachMenuRequest{Bot: inputUser(f.bot), Enabled: true}); !ok || err != nil {
		t.Fatalf("enable: %v %v", ok, err)
	}
	bots := attachMenuList(t, f, f.owner.ID)
	if len(bots) != 1 || bots[0].BotID != f.bot.ID || bots[0].Inactive || bots[0].ShortName != f.bot.FirstName {
		t.Fatalf("owner's menu = %+v", bots)
	}
	if bots := attachMenuList(t, f, f.peer.ID); len(bots) != 0 {
		t.Fatalf("bot listed for a user who never added it: %+v", bots)
	}

	// Promoted: offered to everyone, inactive until they add it.
	if err := f.bots.SetAttachMenuBotReview(ctx, f.bot.ID, domain.AttachMenuReviewApproved, true, "op"); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if bots := attachMenuList(t, f, f.peer.ID); len(bots) != 1 || !bots[0].Inactive {
		t.Fatalf("promoted bot for another user = %+v", bots)
	}

	// Disabled: gone for everyone, including the user who added it.
	if err := f.bots.SetAttachMenuBotReview(ctx, f.bot.ID, domain.AttachMenuReviewDisabled, false, "op"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if bots := attachMenuList(t, f, f.owner.ID); len(bots) != 0 {
		t.Fatalf("disabled bot listed: %+v", bots)
	}
	if _, err := f.router.onMessagesGetAttachMenuBot(ownerCtx, inputUser(f.bot)); !tgerr.Is(err, "BOT_INVALID") {
		t.Fatalf("disabled getAttachMenuBot err = %v, want BOT_INVALID", err)
	}
}

// A bot's own icons win over the default; the default only fills names it lacks.
func TestAttachMenuDefaultIconOnlyFillsMissingNames(t *testing.T) {
	f := newInlineBotRPCTestFixture(t)
	f.files.docs[attachmenuicon.DocumentID] = domain.Document{ID: attachmenuicon.DocumentID, AccessHash: 1, DCID: 2, MimeType: attachmenuicon.MimeType}
	icons := f.router.tgAttachMenuIcons(context.Background(), []domain.BotAttachMenuIcon{{Name: "default_static", DocumentID: f.document.ID}})
	got := iconNames(icons)
	if got["default_static"] != f.document.ID {
		t.Fatalf("own default_static replaced: %v", got)
	}
	if got["android_side_menu_static"] != attachmenuicon.DocumentID {
		t.Fatalf("missing android_side_menu_static not filled: %v", got)
	}
	// Without the seeded document nothing is invented.
	delete(f.files.docs, attachmenuicon.DocumentID)
	if icons := f.router.tgAttachMenuIcons(context.Background(), nil); len(icons) != 0 {
		t.Fatalf("icons without the default document = %+v", icons)
	}
}
