package bots

import (
	"testing"

	"telesrv/internal/domain"
)

// wave4-misc: with affiliate programs off BotFather's bot settings have no
// "Affiliate Program" button; the store itself stays reachable.
func TestBotFatherHidesAffiliateProgramWhenOff(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	refs := &fakeStarRefPrograms{programs: map[int64]domain.StarRefProgram{}}
	f.svc.messages = starRefMessageStore{MessageStore: f.messages, fakeStarRefPrograms: refs}
	WithStarRefEnabled(false)(f.svc)
	f.bot(t, "Aff Bot", "menu_aff_off_bot")
	page := f.openBot(t, "menu_aff_off_bot")
	_, settings := f.press(t, page, "Bot Settings")
	if _, ok := botFatherMenuButton(settings, "Affiliate Program"); ok {
		t.Fatal("Affiliate Program offered while programs are off")
	}
	if f.svc.StarRefPrograms() == nil {
		t.Fatal("the program store must stay reachable for releases and history")
	}
	WithStarRefEnabled(true)(f.svc)
	_, settings = f.press(t, page, "Bot Settings")
	if _, ok := botFatherMenuButton(settings, "Affiliate Program"); !ok {
		t.Fatal("Affiliate Program missing while programs are on")
	}
}
