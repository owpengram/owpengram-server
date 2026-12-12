package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// movableClock is a test clock the test can move forward.
type movableClock struct{ now *time.Time }

func (c movableClock) Now() time.Time                      { return *c.now }
func (c movableClock) Timer(d time.Duration) clock.Timer   { return clock.System.Timer(d) }
func (c movableClock) Ticker(d time.Duration) clock.Ticker { return clock.System.Ticker(d) }
func (c movableClock) advance(d time.Duration)             { *c.now = c.now.Add(d) }
func newMovableClock(at time.Time) movableClock            { return movableClock{now: &at} }

func voiceDoc(id int64, seconds int) *domain.Document {
	return &domain.Document{ID: id, MimeType: "audio/ogg", Size: 3, Attributes: []domain.DocumentAttribute{
		{Kind: domain.DocAttrAudio, Voice: true, AudioDuration: seconds},
	}}
}

type transcribeTrialFixture struct {
	r        *Router
	clk      movableClock
	messages *captureMessages
	stub     *stubTranscriptions
	users    *memory.UserStore
	user     domain.User
	trials   *memory.TranscribeTrialStore
}

func newTranscribeTrialFixture(t *testing.T, user domain.User, limits domain.PremiumGatingLimits) transcribeTrialFixture {
	t.Helper()
	ctx := context.Background()
	users := memory.NewUserStore()
	created, err := users.Create(ctx, user)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	clk := newMovableClock(time.Unix(1_800_000_000, 0))
	messages := &captureMessages{}
	stub := &stubTranscriptions{res: domain.TranscriptionResult{TranscriptionID: 77, Text: "hello"}}
	trials := memory.NewTranscribeTrialStore()
	r := New(Config{PremiumGating: limits}, Deps{
		Users:            appusers.NewService(users),
		Messages:         messages,
		Transcriptions:   stub,
		TranscribeTrials: trials,
	}, zaptest.NewLogger(t), clk)
	return transcribeTrialFixture{r: r, clk: clk, messages: messages, stub: stub, users: users, user: created, trials: trials}
}

func (f transcribeTrialFixture) transcribe(t *testing.T, doc *domain.Document) (*tg.MessagesTranscribedAudio, error) {
	t.Helper()
	f.messages.list = domain.MessageList{Messages: []domain.Message{{
		ID:    7,
		Peer:  domain.Peer{Type: domain.PeerTypeUser, ID: 1002},
		Media: &domain.MessageMedia{Kind: domain.MessageMediaKindDocument, Voice: true, Document: doc},
	}}}
	got, err := f.r.onMessagesTranscribeAudio(WithUserID(context.Background(), f.user.ID), &tg.MessagesTranscribeAudioRequest{
		Peer:  &tg.InputPeerUser{UserID: 1002},
		MsgID: 7,
	})
	if err != nil {
		return nil, err
	}
	return got.(*tg.MessagesTranscribedAudio), nil
}

func TestTranscribeAudioTrialForNonPremium(t *testing.T) {
	f := newTranscribeTrialFixture(t, domain.User{AccessHash: 1, Phone: "15550007001", FirstName: "Free"}, domain.PremiumGatingLimits{})
	start := f.clk.Now().Unix()
	week := int64(domain.TranscribeTrialWindowSeconds)

	first, err := f.transcribe(t, voiceDoc(501, 30))
	if err != nil {
		t.Fatalf("first trial transcription: %v", err)
	}
	if n, ok := first.GetTrialRemainsNum(); !ok || n != 1 {
		t.Fatalf("trial_remains_num = %d,%v want 1", n, ok)
	}
	if until, ok := first.GetTrialRemainsUntilDate(); !ok || int64(until) != start+week {
		t.Fatalf("trial_remains_until_date = %d,%v want %d", until, ok, start+week)
	}

	// Asking again for the same message does not spend a use.
	f.clk.advance(time.Minute)
	again, err := f.transcribe(t, voiceDoc(501, 30))
	if err != nil {
		t.Fatalf("repeat transcription: %v", err)
	}
	if n, _ := again.GetTrialRemainsNum(); n != 1 {
		t.Fatalf("repeat spent a use: remains %d", n)
	}

	f.clk.advance(time.Hour)
	second, err := f.transcribe(t, voiceDoc(502, 30))
	if err != nil {
		t.Fatalf("second trial transcription: %v", err)
	}
	if n, _ := second.GetTrialRemainsNum(); n != 0 {
		t.Fatalf("after second use remains %d, want 0", n)
	}

	// The third message within the week is refused with FLOOD_WAIT (what the
	// clients read as the trial cooldown), and the ASR service is not called.
	calls := f.stub.calls
	f.clk.advance(time.Hour)
	_, err = f.transcribe(t, voiceDoc(503, 30))
	tgErr := transcriptionErrType(t, err)
	wantWait := start + week - f.clk.Now().Unix()
	if tgErr.Code != 420 || tgErr.Type != "FLOOD_WAIT" || int64(tgErr.Argument) != wantWait {
		t.Fatalf("exhausted trial err = %v, want FLOOD_WAIT_%d", err, wantWait)
	}
	if f.stub.calls != calls {
		t.Fatalf("ASR called for a refused transcription")
	}
	// The app config cooldown follows the same date.
	cooldown, err := f.r.transcribeTrialCooldownForTest(context.Background(), f.user.ID)
	if err != nil || int64(cooldown) != start+week {
		t.Fatalf("cooldown = %d, %v want %d", cooldown, err, start+week)
	}

	// A week after the first use, one use comes back.
	f.clk.advance(time.Duration(wantWait) * time.Second)
	back, err := f.transcribe(t, voiceDoc(503, 30))
	if err != nil {
		t.Fatalf("transcription after the window: %v", err)
	}
	if n, _ := back.GetTrialRemainsNum(); n != 0 {
		t.Fatalf("after the window remains %d, want 0 (one came back and was spent)", n)
	}
}

func TestTranscribeAudioTrialRejectsLongMessages(t *testing.T) {
	f := newTranscribeTrialFixture(t, domain.User{AccessHash: 1, Phone: "15550007002", FirstName: "Free"}, domain.PremiumGatingLimits{})
	_, err := f.transcribe(t, voiceDoc(601, 301))
	if tgErr := transcriptionErrType(t, err); tgErr.Message != "MSG_VOICE_TOO_LONG" {
		t.Fatalf("err = %v, want MSG_VOICE_TOO_LONG", err)
	}
	if f.stub.calls != 0 {
		t.Fatalf("ASR called for a too long trial message")
	}
	if _, err := f.transcribe(t, voiceDoc(602, 300)); err != nil {
		t.Fatalf("300s message: %v", err)
	}
}

func TestTranscribeAudioPremiumIsUnlimited(t *testing.T) {
	now := int64(1_800_000_000)
	f := newTranscribeTrialFixture(t, domain.User{AccessHash: 1, Phone: "15550007003", FirstName: "Premium", PremiumUntil: int(now + 86400)}, domain.PremiumGatingLimits{})
	for i := int64(0); i < 5; i++ {
		res, err := f.transcribe(t, voiceDoc(700+i, 3600))
		if err != nil {
			t.Fatalf("premium transcription %d: %v", i, err)
		}
		if _, ok := res.GetTrialRemainsNum(); ok {
			t.Fatalf("premium answer carries trial_remains_num")
		}
	}

	// Once Premium lapses the trial applies again.
	f.clk.advance(2 * 24 * time.Hour)
	if _, err := f.transcribe(t, voiceDoc(800, 3600)); err == nil {
		t.Fatalf("expired premium: long message accepted")
	}
	res, err := f.transcribe(t, voiceDoc(801, 10))
	if err != nil {
		t.Fatalf("expired premium trial: %v", err)
	}
	if n, ok := res.GetTrialRemainsNum(); !ok || n != 1 {
		t.Fatalf("expired premium remains %d,%v want 1", n, ok)
	}
}

func TestTranscribeAudioTrialDisabledAndBots(t *testing.T) {
	off := domain.DefaultPremiumGatingLimits()
	off.TranscribeTrialWeekly = 0
	f := newTranscribeTrialFixture(t, domain.User{AccessHash: 1, Phone: "15550007004", FirstName: "Free"}, off)
	if _, err := f.transcribe(t, voiceDoc(901, 5)); err == nil || transcriptionErrType(t, err).Message != "PREMIUM_ACCOUNT_REQUIRED" {
		t.Fatalf("trial off err = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}

	bot := newTranscribeTrialFixture(t, domain.User{AccessHash: 1, FirstName: "Bot", Bot: true, Username: "gatingtestbot"}, domain.PremiumGatingLimits{})
	if _, err := bot.transcribe(t, voiceDoc(902, 5)); err == nil || transcriptionErrType(t, err).Message != "PREMIUM_ACCOUNT_REQUIRED" {
		t.Fatalf("bot err = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}
}

// transcribeTrialCooldownForTest mirrors what help.getAppConfig asks
// (app/transcription.TrialCooldown) using the router's own dependencies.
func (r *Router) transcribeTrialCooldownForTest(ctx context.Context, userID int64) (int, error) {
	limits := r.premiumGatingLimits()
	state, err := r.deps.TranscribeTrials.TranscribeTrialState(ctx, userID, 0, int(r.clock.Now().Unix()), limits.TranscribeTrialWeekly)
	if err != nil || state.Remaining > 0 {
		return 0, err
	}
	return state.UntilDate, nil
}
