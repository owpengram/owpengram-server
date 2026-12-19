package bots

import (
	"context"
	"strings"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/memory"
)

// wave3-affiliate

// starRefBase is embedded under its own name: the interface has a method
// called StarRefPrograms.
type starRefBase = store.StarRefPrograms

// fakeStarRefPrograms keeps one program per bot with the real rules.
type fakeStarRefPrograms struct {
	starRefBase
	programs map[int64]domain.StarRefProgram
	nextID   int64
}

func (f *fakeStarRefPrograms) StarRefProgram(_ context.Context, botID int64) (domain.StarRefProgram, bool, error) {
	p, ok := f.programs[botID]
	return p, ok, nil
}

func (f *fakeStarRefPrograms) UpdateStarRefProgram(_ context.Context, botID int64, permille, months, now int) (domain.StarRefProgram, error) {
	cur := f.programs[botID]
	if permille == 0 {
		if cur.ID == 0 || !cur.Visible(now) {
			return domain.StarRefProgram{}, domain.ErrStarRefNoProgram
		}
		if cur.Open() {
			cur.EndDate = now + domain.StarRefEndDelay
			f.programs[botID] = cur
		}
		return cur, nil
	}
	if cur.ID != 0 && !cur.Open() && cur.EndDate > now {
		return domain.StarRefProgram{}, domain.ErrStarRefAwaitingEnd
	}
	if err := domain.ValidateStarRefProgramChange(cur, permille, months); err != nil {
		return domain.StarRefProgram{}, err
	}
	if cur.ID == 0 || !cur.Open() {
		f.nextID++
		cur = domain.StarRefProgram{ID: f.nextID, BotUserID: botID, StartDate: now}
	}
	cur.CommissionPermille, cur.DurationMonths = permille, months
	f.programs[botID] = cur
	return cur, nil
}

type starRefMessageStore struct {
	*memory.MessageStore
	*fakeStarRefPrograms
}

func TestBotFatherAffiliateProgramPage(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	refs := &fakeStarRefPrograms{programs: map[int64]domain.StarRefProgram{}}
	f.svc.messages = starRefMessageStore{MessageStore: f.messages, fakeStarRefPrograms: refs}
	bot := f.bot(t, "Aff Bot", "menu_aff_bot")
	page := f.openBot(t, "menu_aff_bot")
	_, settings := f.press(t, page, "Bot Settings")
	_, aff := f.press(t, settings, "Affiliate Program")
	if !strings.Contains(aff.Body, "Reward other users") {
		t.Fatalf("affiliate page = %q", aff.Body)
	}
	_, aff = f.press(t, aff, "10% · 12 months")
	if p := refs.programs[bot.ID]; p.CommissionPermille != 100 || p.DurationMonths != 12 || !p.Open() {
		t.Fatalf("program = %+v", p)
	}
	if !strings.Contains(aff.Body, "running") {
		t.Fatalf("running page = %q", aff.Body)
	}
	// Only better terms are offered; a forged lower one is refused.
	if _, ok := botFatherMenuButton(aff, "5% · 12 months"); ok {
		t.Fatal("lower commission offered")
	}
	if ans := f.pressData(t, aff, bfData(bfAffiliateSet, bot.ID, "50", "12")); !strings.Contains(ans.Message, "better terms") {
		t.Fatalf("lower terms answer = %q", ans.Message)
	}
	_, aff = f.press(t, aff, "20% · forever")
	if p := refs.programs[bot.ID]; p.CommissionPermille != 200 || p.DurationMonths != 0 {
		t.Fatalf("raised program = %+v", p)
	}
	// Ending asks first, then shows the end date.
	_, confirm := f.press(t, aff, "End program")
	_, back := f.press(t, confirm, "Nope, nevermind")
	if !refs.programs[bot.ID].Open() || !strings.Contains(back.Body, "running") {
		t.Fatalf("nevermind ended the program: %q", back.Body)
	}
	_, confirm = f.press(t, back, "End program")
	_, ended := f.press(t, confirm, "Yes, end the program")
	if refs.programs[bot.ID].Open() || !strings.Contains(ended.Body, "is ending on") {
		t.Fatalf("ended page = %q", ended.Body)
	}
	if ans := f.pressData(t, ended, bfData(bfAffiliateSet, bot.ID, "300", "0")); !strings.Contains(ans.Message, "ending") {
		t.Fatalf("set while ending = %q", ans.Message)
	}
	_, settings = f.press(t, ended, "« Back to Bot Settings")
	if !strings.HasPrefix(settings.Body, "Settings for") {
		t.Fatalf("back = %q", settings.Body)
	}
}
