package bots

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type fakePremiumSource struct {
	plans        []domain.PremiumPlan
	entitlements []domain.PremiumEntitlement
}

func (f *fakePremiumSource) Plans(context.Context) ([]domain.PremiumPlan, error) {
	return f.plans, nil
}

func (f *fakePremiumSource) Entitlements(_ context.Context, _ int64, limit int) ([]domain.PremiumEntitlement, error) {
	if len(f.entitlements) > limit {
		return f.entitlements[:limit], nil
	}
	return f.entitlements, nil
}

type fakeStarsSource struct {
	balance  int64
	withheld bool
	claimed  bool
	claims   int
}

func (f *fakeStarsSource) ClaimMonthly(_ context.Context, userID, amount int64, cooldown time.Duration) (domain.StarsBalance, bool, time.Time, error) {
	f.claims++
	next := time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)
	if f.claimed {
		return domain.StarsBalance{UserID: userID, Balance: f.balance}, false, next, nil
	}
	f.claimed = true
	f.balance += amount
	return domain.StarsBalance{UserID: userID, Balance: f.balance}, true, next, nil
}

func (f *fakeStarsSource) GuardClaim(context.Context, int64) (bool, error) { return f.withheld, nil }

func (f *fakeStarsSource) GetBalance(_ context.Context, userID int64) (domain.StarsBalance, error) {
	return domain.StarsBalance{UserID: userID, Balance: f.balance}, nil
}

type premiumBotFixture struct {
	svc      *Service
	users    *memory.UserStore
	messages *memory.MessageStore
	premium  *fakePremiumSource
	stars    *fakeStarsSource
	userID   int64
	now      time.Time
}

func newPremiumBotFixture(t *testing.T, opts ...Option) *premiumBotFixture {
	t.Helper()
	users := memory.NewUserStore()
	bots := memory.NewBotStore(users)
	messages := memory.NewMessageStore(memory.NewDialogStore())
	f := &premiumBotFixture{
		users:    users,
		messages: messages,
		premium: &fakePremiumSource{plans: []domain.PremiumPlan{
			{Months: 1, DurationDays: 30, AmountStars: 500, Enabled: true, Label: "1 month", Version: 1},
			{Months: 3, DurationDays: 90, AmountStars: 1200, Enabled: true, Label: "3 months", Version: 1},
			{Months: 12, DurationDays: 365, AmountStars: 4000, Enabled: false, Label: "1 year", Version: 1},
		}},
		stars: &fakeStarsSource{balance: 250},
		now:   time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC),
	}
	user, err := users.Create(context.Background(), domain.User{FirstName: "Ann", Phone: "15550001111"})
	if err != nil {
		t.Fatal(err)
	}
	f.userID = user.ID
	all := append([]Option{
		WithNow(func() time.Time { return f.now }),
		WithStarsMonthlyClaim(100, 30*24*time.Hour),
	}, opts...)
	f.svc = NewService(users, bots, messages, all...)
	f.svc.SetPremiumSource(f.premium)
	f.svc.SetStarsSource(f.stars)
	return f
}

// botMessages returns @premiumbot's own (bot-box) messages to the user, oldest
// first. Callback queries name a message by its bot-box id.
func (f *premiumBotFixture) botMessages(t *testing.T) []domain.Message {
	t.Helper()
	list, err := f.messages.ListByUser(context.Background(), domain.PremiumBotUserID, domain.MessageFilter{
		HasPeer: true,
		Peer:    domain.Peer{Type: domain.PeerTypeUser, ID: f.userID},
		Limit:   200,
	})
	if err != nil {
		t.Fatal(err)
	}
	out := append([]domain.Message(nil), list.Messages...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// userView is the user's copy of a bot message, i.e. what the client shows.
func (f *premiumBotFixture) userView(t *testing.T, botMsg domain.Message) domain.Message {
	t.Helper()
	list, err := f.messages.ListByUser(context.Background(), f.userID, domain.MessageFilter{
		HasPeer: true,
		Peer:    domain.Peer{Type: domain.PeerTypeUser, ID: domain.PremiumBotUserID},
		Limit:   200,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list.Messages {
		if m.UID == botMsg.UID {
			return m
		}
	}
	t.Fatalf("user has no copy of bot message %d", botMsg.ID)
	return domain.Message{}
}

func (f *premiumBotFixture) send(t *testing.T, text string) domain.Message {
	t.Helper()
	f.svc.respondAsPremium(f.userID, domain.Message{
		From: domain.Peer{Type: domain.PeerTypeUser, ID: f.userID},
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: domain.PremiumBotUserID},
		Body: text,
	})
	msgs := f.botMessages(t)
	if len(msgs) == 0 {
		t.Fatalf("no reply to %q", text)
	}
	return msgs[len(msgs)-1]
}

func (f *premiumBotFixture) pressData(t *testing.T, msg domain.Message, data string) domain.BotCallbackAnswer {
	t.Helper()
	answer, handled, err := f.svc.OnCallbackQuery(context.Background(), domain.BotCallbackQuery{
		ID: 1, BotUserID: domain.PremiumBotUserID, UserID: f.userID,
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: f.userID}, MessageID: msg.ID,
		Data: []byte(data),
	})
	if err != nil || !handled {
		t.Fatalf("callback %q: handled=%v err=%v", data, handled, err)
	}
	return answer
}

// press taps the button whose label contains label and returns the answer and
// the (re-read) tapped message.
func (f *premiumBotFixture) press(t *testing.T, msg domain.Message, label string) (domain.BotCallbackAnswer, domain.Message) {
	t.Helper()
	button, ok := premiumFindButton(msg, label)
	if !ok {
		t.Fatalf("button %q not in %q: %+v", label, msg.Body, msg.ReplyMarkup)
	}
	if button.Type != domain.MarkupButtonCallback {
		t.Fatalf("button %q is %s, not callback", label, button.Type)
	}
	answer := f.pressData(t, msg, string(button.Data))
	return answer, f.reload(t, msg)
}

func (f *premiumBotFixture) reload(t *testing.T, msg domain.Message) domain.Message {
	t.Helper()
	for _, m := range f.botMessages(t) {
		if m.ID == msg.ID {
			return m
		}
	}
	t.Fatalf("message %d vanished", msg.ID)
	return domain.Message{}
}

func premiumFindButton(msg domain.Message, label string) (domain.MarkupButton, bool) {
	if msg.ReplyMarkup == nil {
		return domain.MarkupButton{}, false
	}
	for _, row := range msg.ReplyMarkup.Inline {
		for _, b := range row {
			if strings.Contains(b.Text, label) {
				return b, true
			}
		}
	}
	return domain.MarkupButton{}, false
}

func assertPremiumKeyboard(t *testing.T, msg domain.Message) {
	t.Helper()
	if err := domain.ValidateReplyMarkup(msg.ReplyMarkup); err != nil {
		t.Fatalf("markup invalid: %v", err)
	}
	if msg.ReplyMarkup == nil {
		return
	}
	for _, row := range msg.ReplyMarkup.Inline {
		for _, b := range row {
			if b.Type != domain.MarkupButtonCallback {
				continue
			}
			if !strings.HasPrefix(string(b.Data), premiumCBPrefix) || len(b.Data) > domain.MaxCallbackDataLen {
				t.Fatalf("button %q has bad callback data %q", b.Text, b.Data)
			}
		}
	}
}

func rowTexts(msg domain.Message) [][]string {
	var out [][]string
	if msg.ReplyMarkup == nil {
		return nil
	}
	for _, row := range msg.ReplyMarkup.Inline {
		var texts []string
		for _, b := range row {
			texts = append(texts, b.Text)
		}
		out = append(out, texts)
	}
	return out
}

func TestPremiumBotMainMenuRender(t *testing.T) {
	f := newPremiumBotFixture(t)
	if _, err := f.users.SetPremiumUntil(context.Background(), f.userID, int(f.now.Add(40*24*time.Hour).Unix())); err != nil {
		t.Fatal(err)
	}
	menu := f.send(t, "/start")
	assertPremiumKeyboard(t, menu)
	for _, want := range []string{"Premium until", "2027-01-21", "250", "Stars"} {
		if !strings.Contains(menu.Body, want) {
			t.Fatalf("header %q lacks %q", menu.Body, want)
		}
	}
	if len(menu.Entities) == 0 {
		t.Fatal("header has no formatting entities")
	}
	rows := rowTexts(menu)
	wantShape := []int{1, 2, 2, 1}
	if len(rows) != len(wantShape) {
		t.Fatalf("rows = %q", rows)
	}
	for i, n := range wantShape {
		if len(rows[i]) != n {
			t.Fatalf("row %d = %q, want %d buttons", i, rows[i], n)
		}
	}
	if rows[0][0] != "⭐ Premium until 2027-01-21" {
		t.Fatalf("status row = %q", rows[0][0])
	}
	if rows[1][0] != "💎 Buy Premium" || rows[1][1] != "🎁 Gift Premium" ||
		rows[2][0] != "⭐ Free Stars" || rows[2][1] != "📜 History" || rows[3][0] != "ℹ️ About" {
		t.Fatalf("rows = %q", rows)
	}
	if _, ok := premiumFindButton(menu, "Open app"); ok {
		t.Fatal("Open app shown without a mini app URL")
	}
	if _, ok := premiumFindButton(menu, "Donate"); ok {
		t.Fatal("Donate must not be offered")
	}
}

func TestPremiumBotMainMenuWithoutPremiumAndWithMiniApp(t *testing.T) {
	f := newPremiumBotFixture(t, WithPremiumMiniAppURL("https://me.example.org/miniapps/premium/"))
	menu := f.send(t, "hello there")
	assertPremiumKeyboard(t, menu)
	rows := menu.ReplyMarkup.Inline
	if got := rows[0][0].Text; got != "⭐ Get Premium" {
		t.Fatalf("status row = %q", got)
	}
	last := rows[len(rows)-1]
	if len(last) != 1 || last[0].Type != domain.MarkupButtonWebView || last[0].URL != "https://me.example.org/miniapps/premium/" {
		t.Fatalf("last row = %+v, want full-width Open app web_app", last)
	}
	if !strings.Contains(menu.Body, "Premium: not active") {
		t.Fatalf("header = %q", menu.Body)
	}
}

func TestPremiumBotMenuWithoutClaimShowsBalanceButton(t *testing.T) {
	f := newPremiumBotFixture(t, WithStarsMonthlyClaim(0, 0))
	menu := f.send(t, "/menu")
	if _, ok := premiumFindButton(menu, "⭐ Stars"); !ok {
		t.Fatalf("rows = %q", rowTexts(menu))
	}
	_, page := f.press(t, menu, "⭐ Stars")
	if _, ok := premiumFindButton(page, "Claim"); ok {
		t.Fatalf("claim offered while disabled: %q", rowTexts(page))
	}
}

func TestPremiumBotMenuNavigatesInPlace(t *testing.T) {
	f := newPremiumBotFixture(t)
	menu := f.send(t, "/menu")
	mainBody := menu.Body

	pages := []struct {
		button string
		want   string
	}{
		{"Get Premium", "Premium status"},
		{"Buy Premium", "Choose a plan"},
		{"Gift Premium", "To gift"},
		{"Free Stars", "Your balance: 250"},
		{"History", "no Premium purchases yet"},
		{"About", "/premium - buy Premium"},
	}
	for _, p := range pages {
		answer, page := f.press(t, menu, p.button)
		if answer.Message != "" || answer.Alert {
			t.Fatalf("%s: unexpected answer %+v", p.button, answer)
		}
		if !strings.Contains(page.Body, p.want) {
			t.Fatalf("%s: page %q lacks %q", p.button, page.Body, p.want)
		}
		assertPremiumKeyboard(t, page)
		if !page.HideEdited || page.EditDate == 0 {
			t.Fatalf("%s: edit flags = hide %v date %d", p.button, page.HideEdited, page.EditDate)
		}
		if view := f.userView(t, page); view.Body != page.Body {
			t.Fatalf("%s: user copy not edited: %q", p.button, view.Body)
		}
		_, back := f.press(t, page, "‹ Back")
		if back.Body != mainBody {
			t.Fatalf("%s: Back gave %q", p.button, back.Body)
		}
		menu = back
	}
	if n := len(f.botMessages(t)); n != 1 {
		t.Fatalf("navigation posted %d messages, want the one menu edited in place", n)
	}
}

func TestPremiumBotBuyPlanSendsInvoice(t *testing.T) {
	f := newPremiumBotFixture(t)
	menu := f.send(t, "/menu")
	_, buy := f.press(t, menu, "Buy Premium")
	rows := rowTexts(buy)
	// two enabled plans + Back; the disabled yearly plan is not offered.
	if len(rows) != 3 || rows[0][0] != "💎 1 month · 500 Stars" || rows[1][0] != "💎 3 months · 1200 Stars" || rows[2][0] != "‹ Back" {
		t.Fatalf("plan rows = %q", rows)
	}
	answer, after := f.press(t, buy, "3 months")
	if answer.Message != premiumInvoiceSentText {
		t.Fatalf("answer = %+v", answer)
	}
	if after.Body != buy.Body {
		t.Fatal("the plan list must stay as it is")
	}
	msgs := f.botMessages(t)
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want menu + invoice", len(msgs))
	}
	inv := msgs[1]
	if inv.Media == nil || inv.Media.Kind != domain.MessageMediaKindInvoice || inv.Media.PremiumInvoice == nil ||
		inv.Media.PremiumInvoice.Months != 3 || inv.Media.PremiumInvoice.AmountStars != 1200 {
		t.Fatalf("invoice = %+v", inv.Media)
	}
	if b, ok := premiumFindButton(inv, "Pay 1200"); !ok || b.Type != domain.MarkupButtonBuy {
		t.Fatalf("invoice markup = %+v", inv.ReplyMarkup)
	}

	// A plan disabled after the list was rendered: toast + refreshed list.
	answer = f.pressData(t, buy, premiumCBInvoice+"12")
	if !strings.Contains(answer.Message, "no longer available") {
		t.Fatalf("answer = %+v", answer)
	}
	if n := len(f.botMessages(t)); n != 2 {
		t.Fatalf("stale plan posted a message: %d", n)
	}
}

func TestPremiumBotClaimButton(t *testing.T) {
	f := newPremiumBotFixture(t)
	menu := f.send(t, "/menu")
	_, stars := f.press(t, menu, "Free Stars")
	if !strings.Contains(stars.Body, "100 free Stars") || !strings.Contains(stars.Body, "once a month") {
		t.Fatalf("stars page = %q", stars.Body)
	}
	_, claimed := f.press(t, stars, "Claim 100 Stars")
	if !strings.Contains(claimed.Body, "You claimed 100") || !strings.Contains(claimed.Body, "balance is now 350") {
		t.Fatalf("claim page = %q", claimed.Body)
	}
	_, back := f.press(t, claimed, "‹ Back")
	if !strings.Contains(back.Body, "Your balance: 350") {
		t.Fatalf("back to stars = %q", back.Body)
	}
	_, again := f.press(t, back, "Claim 100 Stars")
	if !strings.Contains(again.Body, "already claimed") {
		t.Fatalf("second claim = %q", again.Body)
	}
}

func TestPremiumBotClaimWithheldKeepsAntiAbuseWording(t *testing.T) {
	f := newPremiumBotFixture(t)
	f.stars.withheld = true
	menu := f.send(t, "/menu")
	_, stars := f.press(t, menu, "Free Stars")
	_, page := f.press(t, stars, "Claim 100 Stars")
	if !strings.Contains(page.Body, "claim is not available for this account right now") {
		t.Fatalf("page = %q", page.Body)
	}
	if f.stars.claims != 0 {
		t.Fatal("withheld claim must not reach ClaimMonthly")
	}
	if strings.Contains(strings.ToLower(page.Body), "device") || strings.Contains(page.Body, "IP") {
		t.Fatalf("withheld wording reveals the check: %q", page.Body)
	}
}

func TestPremiumBotStaleAndNoopCallbacks(t *testing.T) {
	f := newPremiumBotFixture(t)
	menu := f.send(t, "/menu")
	_, page := f.press(t, menu, "Gift Premium")

	answer := f.pressData(t, page, "pm:v0:gift")
	if answer.Message != premiumStaleButtonText {
		t.Fatalf("stale answer = %+v", answer)
	}
	if got := f.reload(t, page); !strings.Contains(got.Body, "⭐ Premium") {
		t.Fatalf("stale tap should refresh to the main menu, got %q", got.Body)
	}
	if answer := f.pressData(t, page, premiumCBNoop); answer != (domain.BotCallbackAnswer{}) {
		t.Fatalf("noop answer = %+v", answer)
	}
}

func TestPremiumBotOldMenuPostsNewMessage(t *testing.T) {
	f := newPremiumBotFixture(t)
	menu := f.send(t, "/menu")
	f.now = f.now.Add(premiumMenuEditMaxAge + time.Hour)
	f.press(t, menu, "History")
	msgs := f.botMessages(t)
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want the old menu untouched plus a new page", len(msgs))
	}
	if msgs[0].Body != menu.Body || !strings.Contains(msgs[1].Body, "History") {
		t.Fatalf("old = %q, new = %q", msgs[0].Body, msgs[1].Body)
	}
}

func TestPremiumBotCallbackOnNonMenuMessagePostsNewMessage(t *testing.T) {
	f := newPremiumBotFixture(t)
	menu := f.send(t, "/menu")
	_, buy := f.press(t, menu, "Buy Premium")
	f.press(t, buy, "1 month")
	inv := f.botMessages(t)[1]
	// An invoice (media) message is never rewritten into a text page.
	f.pressData(t, inv, premiumCBMain)
	msgs := f.botMessages(t)
	if len(msgs) != 3 || msgs[1].Media == nil || !strings.Contains(msgs[2].Body, "⭐ Premium") {
		t.Fatalf("messages = %d", len(msgs))
	}
}

func TestPremiumBotSlashCommandsStillWork(t *testing.T) {
	f := newPremiumBotFixture(t)
	cases := []struct {
		cmd  string
		want string
	}{
		{"/status", "You do not have an active Premium"},
		{"/history", "no Premium purchases yet"},
		{"/gift", "To gift"},
		{"/help", "/claim - claim"},
		{"/claim", "You claimed 100"},
		{"/menu", "⭐ Premium"},
		{"/whatever", "⭐ Premium"},
		{"/start settings", "Choose a plan"},
	}
	for _, c := range cases {
		msg := f.send(t, c.cmd)
		if !strings.Contains(msg.Body, c.want) {
			t.Fatalf("%s -> %q, want %q", c.cmd, msg.Body, c.want)
		}
		assertPremiumKeyboard(t, msg)
		if c.cmd != "/menu" && c.cmd != "/whatever" {
			if _, ok := premiumFindButton(msg, "‹ Back"); !ok {
				t.Fatalf("%s page has no Back", c.cmd)
			}
		}
	}
	before := len(f.botMessages(t))
	saved := premiumBotInvoicePause
	premiumBotInvoicePause = 0
	defer func() { premiumBotInvoicePause = saved }()
	f.send(t, "/premium")
	msgs := f.botMessages(t)
	if len(msgs)-before != 2 {
		t.Fatalf("/premium sent %d invoices, want 2", len(msgs)-before)
	}
	if _, handled, _ := f.svc.OnCallbackQuery(context.Background(), domain.BotCallbackQuery{
		BotUserID: domain.PremiumBotUserID, UserID: f.userID, Data: []byte("pm:v1:m"),
	}); !handled {
		t.Fatal("@premiumbot callbacks must be handled in-process")
	}
}

func TestPremiumMiniAppURLRule(t *testing.T) {
	cases := []struct {
		base    string
		served  bool
		enabled bool
		want    string
	}{
		{"https://me.example.org", true, true, "https://me.example.org/miniapps/premium/"},
		{"https://me.example.org/", true, true, "https://me.example.org/miniapps/premium/"},
		{"https://me.example.org", false, true, ""},
		{"https://me.example.org", true, false, ""},
		{"https://owpengram.org", true, true, ""}, // project default: not this installation
		{"http://me.example.org", true, true, ""}, // web_app needs https
		{"", true, true, ""},
	}
	for _, c := range cases {
		if got := PremiumMiniAppURL(c.base, c.served, c.enabled); got != c.want {
			t.Fatalf("PremiumMiniAppURL(%q, %v, %v) = %q, want %q", c.base, c.served, c.enabled, got, c.want)
		}
	}
	svc := NewService(nil, nil, nil, WithPremiumMiniAppURL("http://insecure.example"))
	if svc.premiumMiniAppURL != "" {
		t.Fatal("non-https mini app URL accepted")
	}
}

func TestPremiumTextEntityOffsetsAreUTF16(t *testing.T) {
	var txt premiumText
	txt.plain("⭐ 🎁 ")
	txt.bold("Premium")
	r := txt.reply(nil)
	if len(r.Entities) != 1 || r.Entities[0].Offset != 5 || r.Entities[0].Length != 7 {
		t.Fatalf("entities = %+v", r.Entities)
	}
}

// TestPremiumBotTermsLinks: with the server's terms pages the buy and about
// pages link them (text_url entities); without them nothing is added.
func TestPremiumBotTermsLinks(t *testing.T) {
	const starsURL, premiumURL = "https://me.example.org/tos/stars", "https://me.example.org/tos/premium"
	linked := func(r botReply, url string) bool {
		for _, e := range r.Entities {
			if e.Type == domain.MessageEntityTextURL && e.URL == url {
				return true
			}
		}
		return false
	}
	f := newPremiumBotFixture(t, WithTermsURLs(starsURL, premiumURL))
	buy := f.svc.premiumBuyPage(context.Background())
	if !linked(buy, premiumURL) || !strings.Contains(buy.Text, "By paying you accept the ") {
		t.Fatalf("buy page lacks the Premium terms link: %q %+v", buy.Text, buy.Entities)
	}
	about := f.svc.premiumAboutPage()
	if !linked(about, starsURL) || !linked(about, premiumURL) {
		t.Fatalf("about page lacks the terms links: %q %+v", about.Text, about.Entities)
	}

	plain := newPremiumBotFixture(t)
	for _, r := range []botReply{plain.svc.premiumBuyPage(context.Background()), plain.svc.premiumAboutPage()} {
		for _, e := range r.Entities {
			if e.Type == domain.MessageEntityTextURL {
				t.Fatalf("terms link without terms pages: %+v", e)
			}
		}
		if strings.Contains(r.Text, "terms") {
			t.Fatalf("terms text without terms pages: %q", r.Text)
		}
	}
	if svc := NewService(nil, nil, nil, WithTermsURLs("javascript:alert(1)", "/tos/premium")); svc.starsTermsURL != "" || svc.premiumTermsURL != "" {
		t.Fatal("non-absolute terms URLs accepted")
	}
}

// TestPremiumBotStartBuyPlanPostsThatInvoice: the mobile Premium page opens
// the bot with start=buy_<months> (rpc premiumMobileStarsPeriodOptions); the
// bot answers with that plan's invoice, and with the plans page for a plan it
// does not sell.
func TestPremiumBotStartBuyPlanPostsThatInvoice(t *testing.T) {
	f := newPremiumBotFixture(t)
	saved := premiumBotInvoicePause
	premiumBotInvoicePause = 0
	defer func() { premiumBotInvoicePause = saved }()

	before := len(f.botMessages(t))
	f.send(t, "/start buy_3")
	msgs := f.botMessages(t)
	if len(msgs)-before != 1 {
		t.Fatalf("/start buy_3 sent %d messages, want one invoice", len(msgs)-before)
	}
	inv := msgs[len(msgs)-1]
	if inv.Media == nil || inv.Media.Kind != domain.MessageMediaKindInvoice || inv.Media.PremiumInvoice == nil ||
		inv.Media.PremiumInvoice.Months != 3 || inv.Media.PremiumInvoice.AmountStars != 1200 {
		t.Fatalf("invoice = %+v", inv.Media)
	}

	if msg := f.send(t, "/start buy_12"); msg.Media != nil {
		t.Fatalf("/start buy_12 (disabled plan) sent an invoice: %+v", msg.Media)
	}
	if msg := f.send(t, "/start buy_x"); !strings.Contains(msg.Body, "Choose a plan") {
		t.Fatalf("/start buy_x -> %q, want the plans page", msg.Body)
	}
}
