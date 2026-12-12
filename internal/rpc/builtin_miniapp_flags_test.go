package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// The built-in @BotFather/@PremiumBot mini apps must not carry bot_attach_menu:
// clients show the third-party mini app Terms of Use for attach-menu bots.
func TestApplyBotProfileFlagsHidesAttachMenuForBuiltinMiniApps(t *testing.T) {
	for _, id := range []int64{domain.BotFatherUserID, domain.PremiumBotUserID} {
		u := &tg.User{}
		applyBotProfileFlags(u, domain.BotProfile{BotUserID: id, HasAttachMenu: true, HasMainApp: true})
		if u.BotAttachMenu {
			t.Fatalf("bot %d: bot_attach_menu set for a built-in mini app bot", id)
		}
		if !u.BotHasMainApp {
			t.Fatalf("bot %d: bot_has_main_app lost", id)
		}
	}
	u := &tg.User{}
	applyBotProfileFlags(u, domain.BotProfile{BotUserID: 4242, HasAttachMenu: true})
	if !u.BotAttachMenu {
		t.Fatal("third-party attach-menu bot lost bot_attach_menu")
	}
}
