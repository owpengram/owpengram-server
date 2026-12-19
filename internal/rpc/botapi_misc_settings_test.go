package rpc

import (
	"testing"

	"telesrv/internal/domain"
)

func miscBoolPtr(v bool) *bool       { return &v }
func miscStringPtr(v string) *string { return &v }
func miscIntPtr(v int) *int          { return &v }

// wave4-misc: setMySettings changes the BotFather settings; a bad value
// changes nothing.
func TestBotAPISetMySettings(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	profile := func() domain.BotProfile {
		t.Helper()
		p, found, err := f.router.deps.Bots.BotInfo(f.ctx, f.bot.ID)
		if err != nil || !found {
			t.Fatalf("bot info: %v %v", found, err)
		}
		return p
	}
	_, err := f.router.BotAPISetMySettings(f.ctx, f.bot.ID, domain.BotAPIMySettings{
		SupportsInlineQueries:          miscBoolPtr(true),
		InlineFeedbackShareDenominator: miscIntPtr(3),
	})
	wantBotAPIText(t, "denominator", err, "BOTAPI_INLINE_FEEDBACK_DENOMINATOR_INVALID")
	if p := profile(); p.InlinePlaceholder != "" {
		t.Fatalf("bad call changed placeholder: %q", p.InlinePlaceholder)
	}
	if ok, err := f.router.BotAPISetMySettings(f.ctx, f.bot.ID, domain.BotAPIMySettings{
		SupportsInlineQueries:          miscBoolPtr(true),
		NeedsInlineQueryLocation:       miscBoolPtr(true),
		InlineFeedbackShareDenominator: miscIntPtr(10),
		CanJoinGroups:                  miscBoolPtr(false),
		CanReadAllGroupMessages:        miscBoolPtr(true),
	}); err != nil || !ok {
		t.Fatalf("set = %v %v", ok, err)
	}
	p := profile()
	if p.InlinePlaceholder != botAPIDefaultInlinePlaceholder || !p.InlineGeo || !p.Nochats || !p.ChatHistory {
		t.Fatalf("profile = %+v", p)
	}
	if reader, ok := f.router.deps.Bots.(botInlineFeedbackReader); ok {
		if permille, err := reader.InlineFeedbackPermille(f.ctx, f.bot.ID); err != nil || permille != 100 {
			t.Fatalf("feedback = %d %v", permille, err)
		}
	}
	if _, err := f.router.BotAPISetMySettings(f.ctx, f.bot.ID, domain.BotAPIMySettings{
		InlineQueryPlaceholder:  miscStringPtr("Find a game"),
		CanJoinGroups:           miscBoolPtr(true),
		CanReadAllGroupMessages: miscBoolPtr(false),
	}); err != nil {
		t.Fatal(err)
	}
	if p := profile(); p.InlinePlaceholder != "Find a game" || p.Nochats || p.ChatHistory || !p.InlineGeo {
		t.Fatalf("profile = %+v", p)
	}
	if _, err := f.router.BotAPISetMySettings(f.ctx, f.bot.ID, domain.BotAPIMySettings{SupportsInlineQueries: miscBoolPtr(false)}); err != nil {
		t.Fatal(err)
	}
	if p := profile(); p.InlinePlaceholder != "" {
		t.Fatalf("inline still on: %q", p.InlinePlaceholder)
	}
}
