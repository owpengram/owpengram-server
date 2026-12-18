package rpc

import (
	"testing"

	"telesrv/internal/domain"
)

func TestBotAPIUserLanguageCodeFromClient(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	ctx := WithClientInfo(f.ctx, ClientInfo{LangCode: "pt_BR", SystemLangCode: "en"})
	f.router.rememberBotAPILanguageCode(ctx, f.owner.ID)
	f.router.botAPIPrivateBlockChanged(f.ctx, f.owner.ID, f.bot.ID, true)
	events := botAPITestEvents(t, f)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	var owner *domain.User
	for i := range events[0].Users {
		if events[0].Users[i].ID == f.owner.ID {
			owner = &events[0].Users[i]
		}
	}
	if owner == nil || owner.BotAPILanguageCode != "pt-br" {
		t.Fatalf("owner = %+v", owner)
	}

	// A system language is the fallback; junk is ignored.
	f.router.rememberBotAPILanguageCode(WithClientInfo(f.ctx, ClientInfo{LangCode: "??", SystemLangCode: "uk"}), f.owner.ID)
	codes, _ := f.router.botAPILanguageStore().BotAPIUserLanguageCodes(f.ctx, []int64{f.owner.ID})
	if codes[f.owner.ID] != "uk" {
		t.Fatalf("codes = %v", codes)
	}
}

func TestNormalizeBotAPILanguageCode(t *testing.T) {
	for raw, want := range map[string]string{"en": "en", "EN_us": "en-us", "": "", "e n": "", "-en": "", "zh-hans": "zh-hans"} {
		if got := normalizeBotAPILanguageCode(raw); got != want {
			t.Fatalf("normalize(%q) = %q, want %q", raw, got, want)
		}
	}
}
