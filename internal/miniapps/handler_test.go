package miniapps

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	botsapp "telesrv/internal/app/bots"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type testEnv struct {
	t        *testing.T
	svc      *botsapp.Service
	users    *memory.UserStore
	bots     *memory.BotStore
	messages *memory.MessageStore
	h        *Handler
	now      time.Time
	premium  *fakePremium
	stars    *fakeStars
}

func newTestEnv(t *testing.T, opts ...botsapp.Option) *testEnv {
	t.Helper()
	users := memory.NewUserStore()
	bots := memory.NewBotStore(users)
	messages := memory.NewMessageStore(memory.NewDialogStore())
	now := time.Unix(1_800_000_000, 0)
	opts = append(opts, botsapp.WithNow(func() time.Time { return now }), botsapp.WithStarsMonthlyClaim(25, 30*24*time.Hour))
	svc := botsapp.NewService(users, bots, messages, opts...)
	premium := &fakePremium{plans: []domain.PremiumPlan{
		{Months: 1, DurationDays: 30, AmountStars: 100, Enabled: true, Label: "1 month", Version: 1},
		{Months: 12, DurationDays: 365, AmountStars: 900, Enabled: true, Label: "12 months", Version: 1},
	}}
	stars := &fakeStars{balance: map[int64]int64{}}
	svc.SetPremiumSource(premium)
	svc.SetStarsSource(stars)
	if _, err := svc.EnsureBuiltinWebAppSecret(context.Background(), domain.BotFatherUserID); err != nil {
		t.Fatalf("ensure BotFather secret: %v", err)
	}
	env := &testEnv{t: t, svc: svc, users: users, bots: bots, messages: messages, now: now, premium: premium, stars: stars}
	h, err := NewHandler(Config{
		Enabled:        true,
		BotFather:      svc,
		Premium:        svc,
		Users:          svc,
		Tokens:         premiumTokenShim{svc},
		FrameAncestors: []string{"https://web.example.org"},
		BotAPIURL:      "https://botapi.example.org",
		PublicBaseURL:  "https://me.example.org",
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	env.h = h
	return env
}

// The memory store seeds @BotFather but not @PremiumBot, so the Premium
// app's signing token comes from here in tests.
const testPremiumToken = "1250000017:PPPPPPPPPPPPPPPPPPPPPPPPPPPPPPPPPPP"

type premiumTokenShim struct{ svc *botsapp.Service }

func (s premiumTokenShim) BuiltinWebAppToken(ctx context.Context, botUserID int64) (string, error) {
	if botUserID == domain.PremiumBotUserID {
		return testPremiumToken, nil
	}
	return s.svc.BuiltinWebAppToken(ctx, botUserID)
}

func (e *testEnv) user(phone, name string) domain.User {
	e.t.Helper()
	u, err := e.users.Create(context.Background(), domain.User{AccessHash: 1, Phone: phone, FirstName: name})
	if err != nil {
		e.t.Fatalf("create user: %v", err)
	}
	return u
}

func (e *testEnv) botFatherToken() string {
	e.t.Helper()
	token, err := e.svc.BuiltinWebAppToken(context.Background(), domain.BotFatherUserID)
	if err != nil {
		e.t.Fatalf("BotFather token: %v", err)
	}
	return token
}

func (e *testEnv) launch(token string, userID int64, issued time.Time) string {
	v := url.Values{}
	v.Set("query_id", "q1")
	v.Set("user", `{"id":`+strconv.FormatInt(userID, 10)+`,"first_name":"Owner"}`)
	v.Set("auth_date", strconv.FormatInt(issued.Unix(), 10))
	return SignInitData(v, token)
}

type apiResult struct {
	code int
	body map[string]any
	raw  string
}

func (e *testEnv) do(method, path, launch string, body any) apiResult {
	e.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if launch != "" {
		req.Header.Set("Authorization", "tma "+launch)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	out := apiResult{code: rec.Code, raw: rec.Body.String()}
	_ = json.Unmarshal(rec.Body.Bytes(), &out.body)
	return out
}

func TestPagesAndStaticAreServedWithFramingRules(t *testing.T) {
	env := newTestEnv(t)
	for _, p := range []string{BotFatherPath, PremiumPath} {
		rec := httptest.NewRecorder()
		env.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p+"?tgWebAppData=x", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", p, rec.Code)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "frame-ancestors 'self' https://web.example.org") || !strings.Contains(csp, "script-src 'self'") {
			t.Fatalf("%s CSP = %q", p, csp)
		}
		if xfo := rec.Header().Get("X-Frame-Options"); xfo != "" {
			t.Fatalf("%s: X-Frame-Options %q would block the web client's iframe", p, xfo)
		}
		page := rec.Body.String()
		if !strings.Contains(page, `../static/bridge.js?v=`) || strings.Contains(page, "telegram.org") {
			t.Fatalf("%s page does not load the embedded bridge only:\n%s", p, page)
		}
	}
	rec := httptest.NewRecorder()
	env.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/miniapps/static/bridge.js", nil))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("bridge.js: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if strings.Contains(rec.Body.String(), "telegram.org/js") {
		t.Fatal("bridge.js references telegram.org scripts")
	}
	rec = httptest.NewRecorder()
	env.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/miniapps/botfather?x=1", nil))
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/miniapps/botfather/?x=1" {
		t.Fatalf("slashless redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, p := range []string{"/miniapps/static/../handler.go", "/miniapps/nope/", "/miniapps/static/missing.js"} {
		rec = httptest.NewRecorder()
		env.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d, want 404", p, rec.Code)
		}
	}

	off, err := NewHandler(Config{Enabled: false, BotFather: env.svc, Premium: env.svc})
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	off.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, BotFatherPath, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled page: %d", rec.Code)
	}
}

func TestAPIRejectsMissingForeignAndExpiredLaunchData(t *testing.T) {
	env := newTestEnv(t)
	owner := env.user("+1001", "Owner")
	if r := env.do(http.MethodGet, "/miniapps/api/botfather/bots", "", nil); r.code != http.StatusUnauthorized || r.body["error"] != "INIT_DATA_MISSING" {
		t.Fatalf("no launch data: %d %s", r.code, r.raw)
	}
	// Launch data of another bot (here @PremiumBot's) never opens the
	// BotFather API, and vice versa.
	foreign := env.launch(testPremiumToken, owner.ID, env.now)
	if r := env.do(http.MethodGet, "/miniapps/api/botfather/bots", foreign, nil); r.code != http.StatusUnauthorized || r.body["error"] != "INIT_DATA_INVALID" {
		t.Fatalf("foreign bot launch: %d %s", r.code, r.raw)
	}
	if r := env.do(http.MethodGet, "/miniapps/api/premium/state", env.launch(env.botFatherToken(), owner.ID, env.now), nil); r.code != http.StatusUnauthorized {
		t.Fatalf("BotFather launch on premium API: %d %s", r.code, r.raw)
	}
	// A user bot's own token is not BotFather's either.
	_, userBotToken, err := env.svc.CreateBot(context.Background(), owner.ID, "Mine", "mine_test_bot")
	if err != nil {
		t.Fatal(err)
	}
	if r := env.do(http.MethodGet, "/miniapps/api/botfather/bots", env.launch(userBotToken, owner.ID, env.now), nil); r.code != http.StatusUnauthorized {
		t.Fatalf("user bot launch: %d %s", r.code, r.raw)
	}
	expired := env.launch(env.botFatherToken(), owner.ID, env.now.Add(-2*DefaultMaxAge))
	if r := env.do(http.MethodGet, "/miniapps/api/botfather/bots", expired, nil); r.code != http.StatusUnauthorized || r.body["error"] != "INIT_DATA_EXPIRED" {
		t.Fatalf("expired launch: %d %s", r.code, r.raw)
	}
	// A validly signed launch for an account that does not exist is refused.
	if r := env.do(http.MethodGet, "/miniapps/api/botfather/bots", env.launch(env.botFatherToken(), 999999999, env.now), nil); r.code != http.StatusUnauthorized || r.body["error"] != "USER_INVALID" {
		t.Fatalf("unknown user: %d %s", r.code, r.raw)
	}
	// So is one naming a built-in account.
	if r := env.do(http.MethodGet, "/miniapps/api/botfather/bots", env.launch(env.botFatherToken(), domain.BotFatherUserID, env.now), nil); r.code != http.StatusUnauthorized {
		t.Fatalf("system user launch: %d %s", r.code, r.raw)
	}
}

func TestBotFatherAPICreateRenameCommandsRevoke(t *testing.T) {
	env := newTestEnv(t, botsapp.WithReservedUsernames([]string{"reserved_name_bot"}))
	ctx := context.Background()
	owner := env.user("+1002", "Owner")
	launch := env.launch(env.botFatherToken(), owner.ID, env.now)

	r := env.do(http.MethodPost, "/miniapps/api/botfather/bots", launch, map[string]string{"name": "Weather", "username": "weather_test_bot"})
	if r.code != http.StatusOK {
		t.Fatalf("create: %d %s", r.code, r.raw)
	}
	created := r.body["bot"].(map[string]any)
	botID, _ := strconv.ParseInt(created["id"].(string), 10, 64)
	token := r.body["token"].(string)
	if botID == 0 || !strings.HasPrefix(token, created["id"].(string)+":") {
		t.Fatalf("create result = %s", r.raw)
	}
	// The same validation as the chat flow: taken, reserved, malformed.
	for _, c := range []struct{ username, code string }{
		{"weather_test_bot", "USERNAME_OCCUPIED"},
		{"reserved_name_bot", "USERNAME_OCCUPIED"},
		{"no", "USERNAME_INVALID"},
		{"BotFather", "USERNAME_INVALID"},
	} {
		if r := env.do(http.MethodPost, "/miniapps/api/botfather/bots", launch, map[string]string{"name": "X", "username": c.username}); r.body["error"] != c.code {
			t.Fatalf("create %q: %d %s, want %s", c.username, r.code, r.raw, c.code)
		}
	}
	if r := env.do(http.MethodGet, "/miniapps/api/botfather/username?username=reserved_name_bot", launch, nil); r.body["ok"] != false {
		t.Fatalf("username check of a reserved name: %s", r.raw)
	}
	if r := env.do(http.MethodGet, "/miniapps/api/botfather/username?username=free_name_bot", launch, nil); r.body["ok"] != true {
		t.Fatalf("username check of a free name: %s", r.raw)
	}

	r = env.do(http.MethodGet, "/miniapps/api/botfather/bots", launch, nil)
	if list := r.body["bots"].([]any); len(list) != 1 {
		t.Fatalf("list: %s", r.raw)
	}
	base := "/miniapps/api/botfather/bots/" + strconv.FormatInt(botID, 10)
	r = env.do(http.MethodGet, base, launch, nil)
	if r.code != http.StatusOK || r.body["bot"].(map[string]any)["token"] != token {
		t.Fatalf("details: %d %s", r.code, r.raw)
	}

	if r := env.do(http.MethodPost, base+"/info", launch, map[string]string{"name": "Weather Pro", "about": "Forecasts"}); r.code != http.StatusOK {
		t.Fatalf("rename: %d %s", r.code, r.raw)
	}
	name, about, _, err := env.svc.GetBotInfo(ctx, botID)
	if err != nil || name != "Weather Pro" || about != "Forecasts" {
		t.Fatalf("after rename: %q %q %v", name, about, err)
	}
	if r := env.do(http.MethodPost, base+"/info", launch, map[string]string{"name": "  "}); r.body["error"] != "INFO_INVALID" {
		t.Fatalf("empty name: %s", r.raw)
	}

	cmds := map[string]any{"commands": []map[string]string{{"command": "/Start", "description": "Begin"}, {"command": "help", "description": "Help"}}}
	if r := env.do(http.MethodPost, base+"/commands", launch, cmds); r.code != http.StatusOK {
		t.Fatalf("commands: %d %s", r.code, r.raw)
	}
	got, err := env.svc.GetBotCommands(ctx, botID)
	if err != nil || len(got) != 2 || got[0].Command != "start" || got[1].Command != "help" {
		t.Fatalf("commands after set: %+v %v", got, err)
	}
	bad := map[string]any{"commands": []map[string]string{{"command": "bad command", "description": "x"}}}
	if r := env.do(http.MethodPost, base+"/commands", launch, bad); r.body["error"] != "COMMANDS_INVALID" {
		t.Fatalf("bad commands: %s", r.raw)
	}

	if r := env.do(http.MethodPost, base+"/settings", launch, map[string]any{"inline_placeholder": "Search...", "join_groups": false, "privacy": false}); r.code != http.StatusOK {
		t.Fatalf("settings: %d %s", r.code, r.raw)
	}
	profile, _, _ := env.svc.BotInfo(ctx, botID)
	if profile.InlinePlaceholder != "Search..." || !profile.Nochats || !profile.ChatHistory {
		t.Fatalf("settings not applied: %+v", profile)
	}
	if r := env.do(http.MethodPost, base+"/menu-button", launch, map[string]string{"type": "web_app", "text": "Open", "url": "http://insecure.example"}); r.body["error"] != "MENU_BUTTON_INVALID" {
		t.Fatalf("http menu button: %s", r.raw)
	}
	if r := env.do(http.MethodPost, base+"/menu-button", launch, map[string]string{"type": "web_app", "text": "Open", "url": "https://app.example.org/"}); r.code != http.StatusOK {
		t.Fatalf("menu button: %d %s", r.code, r.raw)
	}
	if app, found, _ := env.svc.GetMainBotApp(ctx, botID); !found || app.URL != "https://app.example.org/" {
		t.Fatalf("main app after menu button: %+v %v", app, found)
	}

	r = env.do(http.MethodPost, base+"/revoke", launch, map[string]any{})
	newToken, _ := r.body["token"].(string)
	if r.code != http.StatusOK || newToken == "" || newToken == token {
		t.Fatalf("revoke: %d %s", r.code, r.raw)
	}
	if exported, _ := env.svc.ExportBotToken(ctx, owner.ID, botID, false); exported != newToken {
		t.Fatalf("token after revoke = %q, want %q", exported, newToken)
	}

	// Deleting needs the username echoed back; the memory store cannot
	// delete accounts, which the API reports instead of pretending.
	if r := env.do(http.MethodPost, base+"/delete", launch, map[string]string{"confirm": "other_bot"}); r.body["error"] != "CONFIRM_REQUIRED" {
		t.Fatalf("delete without confirm: %s", r.raw)
	}
	if r := env.do(http.MethodPost, base+"/delete", launch, map[string]string{"confirm": "@weather_test_bot"}); r.code == http.StatusOK {
		t.Fatalf("delete on a store without deletion: %d %s", r.code, r.raw)
	}
}

func TestBotFatherAPIRejectsSomeoneElsesBot(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	alice := env.user("+1003", "Alice")
	mallory := env.user("+1004", "Mallory")
	bot, token, err := env.svc.CreateBot(ctx, alice.ID, "Alice Bot", "alice_test_bot")
	if err != nil {
		t.Fatal(err)
	}
	launch := env.launch(env.botFatherToken(), mallory.ID, env.now)
	base := "/miniapps/api/botfather/bots/" + strconv.FormatInt(bot.ID, 10)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, base, nil},
		{http.MethodPost, base + "/revoke", map[string]any{}},
		{http.MethodPost, base + "/info", map[string]string{"name": "Pwned"}},
		{http.MethodPost, base + "/commands", map[string]any{"commands": []any{}}},
		{http.MethodPost, base + "/settings", map[string]any{"privacy": false}},
		{http.MethodPost, base + "/menu-button", map[string]string{"type": "default"}},
		{http.MethodPost, base + "/delete", map[string]string{"confirm": "alice_test_bot"}},
		// @BotFather itself is nobody's bot.
		{http.MethodGet, "/miniapps/api/botfather/bots/" + strconv.FormatInt(domain.BotFatherUserID, 10), nil},
	} {
		if r := env.do(c.method, c.path, launch, c.body); r.code != http.StatusNotFound || r.body["error"] != "BOT_NOT_FOUND" {
			t.Fatalf("%s %s by a stranger: %d %s", c.method, c.path, r.code, r.raw)
		}
	}
	if name, _, _, _ := env.svc.GetBotInfo(ctx, bot.ID); name != "Alice Bot" {
		t.Fatalf("name changed by a stranger: %q", name)
	}
	if exported, _ := env.svc.ExportBotToken(ctx, alice.ID, bot.ID, false); exported != token {
		t.Fatal("token changed by a stranger")
	}
	if r := env.do(http.MethodGet, "/miniapps/api/botfather/bots", launch, nil); len(r.body["bots"].([]any)) != 0 {
		t.Fatalf("stranger sees bots: %s", r.raw)
	}
}

func TestPremiumAPIStateInvoiceAndClaim(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	buyer := env.user("+1005", "Buyer")
	launch := env.launch(testPremiumToken, buyer.ID, env.now)
	env.stars.balance[buyer.ID] = 250

	r := env.do(http.MethodGet, "/miniapps/api/premium/state", launch, nil)
	if r.code != http.StatusOK {
		t.Fatalf("state: %d %s", r.code, r.raw)
	}
	if plans := r.body["plans"].([]any); len(plans) != 2 {
		t.Fatalf("plans: %s", r.raw)
	}
	if r.body["premium"].(map[string]any)["active"] != false || r.body["stars"].(map[string]any)["balance"] != float64(250) {
		t.Fatalf("state: %s", r.raw)
	}

	if r := env.do(http.MethodPost, "/miniapps/api/premium/invoice", launch, map[string]int{"months": 12}); r.code != http.StatusOK {
		t.Fatalf("invoice: %d %s", r.code, r.raw)
	}
	list, err := env.messages.ListByUser(ctx, buyer.ID, domain.MessageFilter{HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: domain.PremiumBotUserID}, Limit: 10})
	if err != nil || len(list.Messages) != 1 {
		t.Fatalf("invoice messages: %+v %v", list.Messages, err)
	}
	if inv := list.Messages[0].Media; inv == nil || inv.PremiumInvoice == nil || inv.PremiumInvoice.Months != 12 || inv.PremiumInvoice.AmountStars != 900 {
		t.Fatalf("invoice media = %+v", list.Messages[0].Media)
	}
	if r := env.do(http.MethodPost, "/miniapps/api/premium/invoice", launch, map[string]int{"months": 7}); r.body["error"] != "PLAN_UNAVAILABLE" {
		t.Fatalf("unknown plan: %s", r.raw)
	}

	if r := env.do(http.MethodPost, "/miniapps/api/premium/claim", launch, nil); r.body["outcome"] != "granted" || r.body["balance"] != float64(275) {
		t.Fatalf("claim: %s", r.raw)
	}
	if r := env.do(http.MethodPost, "/miniapps/api/premium/claim", launch, nil); r.body["outcome"] != "already_claimed" {
		t.Fatalf("second claim: %s", r.raw)
	}
	// The anti-abuse guard answers exactly like "not available".
	env.stars.withheld = true
	other := env.user("+1006", "Farmer")
	if r := env.do(http.MethodPost, "/miniapps/api/premium/claim", env.launch(testPremiumToken, other.ID, env.now), nil); r.body["outcome"] != "unavailable" {
		t.Fatalf("withheld claim: %s", r.raw)
	}
}

type fakePremium struct {
	plans []domain.PremiumPlan
}

func (f *fakePremium) Plans(context.Context) ([]domain.PremiumPlan, error) { return f.plans, nil }
func (f *fakePremium) Entitlements(context.Context, int64, int) ([]domain.PremiumEntitlement, error) {
	return nil, nil
}

type fakeStars struct {
	mu       sync.Mutex
	balance  map[int64]int64
	claimed  map[int64]time.Time
	withheld bool
}

func (f *fakeStars) ClaimMonthly(_ context.Context, userID, amount int64, cooldown time.Duration) (domain.StarsBalance, bool, time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.claimed == nil {
		f.claimed = map[int64]time.Time{}
	}
	now := time.Unix(1_800_000_000, 0)
	if at, ok := f.claimed[userID]; ok {
		return domain.StarsBalance{UserID: userID, Balance: f.balance[userID]}, false, at.Add(cooldown), nil
	}
	f.claimed[userID] = now
	f.balance[userID] += amount
	return domain.StarsBalance{UserID: userID, Balance: f.balance[userID]}, true, now.Add(cooldown), nil
}

func (f *fakeStars) GuardClaim(context.Context, int64) (bool, error) { return f.withheld, nil }

func (f *fakeStars) GetBalance(_ context.Context, userID int64) (domain.StarsBalance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return domain.StarsBalance{UserID: userID, Balance: f.balance[userID]}, nil
}
