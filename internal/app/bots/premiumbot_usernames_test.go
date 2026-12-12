package bots

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"telesrv/internal/app/usernames"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// fakeInvoicePayments is the memory stand-in for the PostgreSQL bot invoice
// aggregate (store.BotInvoicePayments): it posts the invoice message, keeps the
// invoice row and moves Stars between the payer and the bot exactly once per
// charge.
type fakeInvoicePayments struct {
	*memory.MessageStore
	mu       sync.Mutex
	nextID   int64
	invoices map[int64]*domain.BotInvoice
	balances map[int64]int64
	refunds  int
}

func newFakeInvoicePayments() *fakeInvoicePayments {
	return &fakeInvoicePayments{
		MessageStore: memory.NewMessageStore(memory.NewDialogStore()),
		invoices:     map[int64]*domain.BotInvoice{},
		balances:     map[int64]int64{},
	}
}

func (f *fakeInvoicePayments) CreateBotInvoiceMessage(ctx context.Context, invoice domain.BotInvoice, req domain.SendPrivateTextRequest) (domain.SendPrivateTextResult, error) {
	if req.SenderUserID != invoice.BotUserID || req.RecipientUserID != invoice.ChatID {
		return domain.SendPrivateTextResult{}, domain.ErrBotInvoiceInvalid
	}
	res, err := f.MessageStore.SendPrivateText(ctx, req)
	if err != nil {
		return res, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	invoice.ID = f.nextID
	invoice.MessageID = res.RecipientMessage.ID
	f.invoices[invoice.ID] = &invoice
	return res, nil
}

func (f *fakeInvoicePayments) PayBotInvoice(_ context.Context, invoiceID, payerID int64, date int) (domain.SendPrivateTextResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	inv, ok := f.invoices[invoiceID]
	if !ok || inv.ChatID != payerID {
		return domain.SendPrivateTextResult{}, domain.ErrBotInvoiceNotFound
	}
	if inv.Refunded {
		return domain.SendPrivateTextResult{}, domain.ErrBotInvoiceRefunded
	}
	if inv.Paid {
		return domain.SendPrivateTextResult{Duplicate: true}, nil
	}
	if f.balances[payerID] < inv.Amount {
		return domain.SendPrivateTextResult{}, domain.ErrStarsInsufficient
	}
	f.balances[payerID] -= inv.Amount
	f.balances[inv.BotUserID] += inv.Amount
	inv.Paid, inv.PayerID, inv.PaidAt, inv.ChargeID = true, payerID, date, fmt.Sprintf("botinv-%d", inv.ID)
	return domain.SendPrivateTextResult{}, nil
}

func (f *fakeInvoicePayments) RefundBotInvoice(_ context.Context, botID, payerID int64, chargeID string, _ int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inv := range f.invoices {
		if inv.ChargeID != chargeID || inv.BotUserID != botID || inv.PayerID != payerID {
			continue
		}
		if !inv.Paid {
			return domain.ErrBotInvoiceInvalid
		}
		if inv.Refunded {
			return nil
		}
		inv.Refunded = true
		f.balances[botID] -= inv.Amount
		f.balances[payerID] += inv.Amount
		f.refunds++
		return nil
	}
	return domain.ErrBotInvoiceNotFound
}

func (f *fakeInvoicePayments) invoiceByMessage(chatID int64, msgID int) (domain.BotInvoice, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inv := range f.invoices {
		if inv.ChatID == chatID && inv.MessageID == msgID {
			return *inv, true
		}
	}
	return domain.BotInvoice{}, false
}

func (f *fakeInvoicePayments) balance(userID int64) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.balances[userID]
}

type usernameShopFixture struct {
	t         *testing.T
	svc       *Service
	users     *memory.UserStore
	payments  *fakeInvoicePayments
	registry  *memory.CollectibleUsernameStore
	usernames *usernames.Service
	stars     *fakeStarsSource
	userID    int64
}

func newUsernameShopFixture(t *testing.T, opts ...Option) *usernameShopFixture {
	t.Helper()
	users := memory.NewUserStore()
	registry := memory.NewCollectibleUsernameStore()
	users.AttachUsernameRegistry(registry)
	bots := memory.NewBotStore(users)
	payments := newFakeInvoicePayments()
	user, err := users.Create(context.Background(), domain.User{FirstName: "Ann", Phone: "15550002222"})
	if err != nil {
		t.Fatal(err)
	}
	f := &usernameShopFixture{
		t: t, users: users, payments: payments, registry: registry,
		usernames: usernames.NewService(usernames.WithRegistryStore(registry), usernames.WithCollectibleStore(registry)),
		stars:     &fakeStarsSource{balance: 5000},
		userID:    user.ID,
	}
	all := append([]Option{
		WithReservedUsernames([]string{"admin", "support", "owpengram"}),
		WithCollectibleUsernameSales(true, domain.MustParseCollectibleUsernamePrices(domain.DefaultCollectibleUsernamePrices)),
	}, opts...)
	f.svc = NewService(users, bots, payments, all...)
	f.svc.SetStarsSource(f.stars)
	f.svc.SetCollectibleUsernames(f.usernames)
	payments.balances[user.ID] = 5000
	return f
}

func (f *usernameShopFixture) newUser(phone string) int64 {
	f.t.Helper()
	u, err := f.users.Create(context.Background(), domain.User{FirstName: "Other", Phone: phone})
	if err != nil {
		f.t.Fatal(err)
	}
	f.payments.balances[u.ID] = 5000
	return u.ID
}

func (f *usernameShopFixture) botMessages(userID int64) []domain.Message {
	f.t.Helper()
	list, err := f.payments.ListByUser(context.Background(), domain.PremiumBotUserID, domain.MessageFilter{
		HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: userID}, Limit: 200,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	out := append([]domain.Message(nil), list.Messages...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].ID < out[i].ID {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func (f *usernameShopFixture) last(userID int64) domain.Message {
	f.t.Helper()
	msgs := f.botMessages(userID)
	if len(msgs) == 0 {
		f.t.Fatal("no bot messages")
	}
	return msgs[len(msgs)-1]
}

func (f *usernameShopFixture) sendAs(userID int64, text string) domain.Message {
	f.t.Helper()
	f.svc.respondAsPremium(userID, domain.Message{
		From: domain.Peer{Type: domain.PeerTypeUser, ID: userID},
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: domain.PremiumBotUserID},
		Body: text,
	})
	return f.last(userID)
}

func (f *usernameShopFixture) tapAs(userID int64, msg domain.Message, data string) (domain.BotCallbackAnswer, domain.Message) {
	f.t.Helper()
	answer, handled, err := f.svc.OnCallbackQuery(context.Background(), domain.BotCallbackQuery{
		ID: 1, BotUserID: domain.PremiumBotUserID, UserID: userID,
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: userID}, MessageID: msg.ID, Data: []byte(data),
	})
	if err != nil || !handled {
		f.t.Fatalf("callback %q: handled=%v err=%v", data, handled, err)
	}
	for _, m := range f.botMessages(userID) {
		if m.ID == msg.ID {
			return answer, m
		}
	}
	return answer, f.last(userID)
}

func (f *usernameShopFixture) press(userID int64, msg domain.Message, label string) (domain.BotCallbackAnswer, domain.Message) {
	f.t.Helper()
	b, ok := premiumFindButton(msg, label)
	if !ok {
		f.t.Fatalf("button %q not in %q: %q", label, msg.Body, rowTexts(msg))
	}
	return f.tapAs(userID, msg, string(b.Data))
}

// find walks menu → Usernames → Find a username → types name, and returns the
// bot's answer to the typed name.
func (f *usernameShopFixture) find(userID int64, name string) domain.Message {
	f.t.Helper()
	menu := f.sendAs(userID, "/menu")
	_, page := f.press(userID, menu, "🏷 Usernames")
	_, prompt := f.press(userID, page, "Find a username")
	if !strings.Contains(prompt.Body, "Send me the name") {
		f.t.Fatalf("find prompt = %q", prompt.Body)
	}
	return f.sendAs(userID, name)
}

// buy taps "Buy for" on an offer and returns the posted invoice message.
func (f *usernameShopFixture) buy(userID int64, offer domain.Message) (domain.BotCallbackAnswer, domain.BotInvoice) {
	f.t.Helper()
	answer, _ := f.press(userID, offer, "Buy for")
	inv := f.last(userID)
	if inv.Media == nil || inv.Media.ProductInvoice == nil {
		return answer, domain.BotInvoice{}
	}
	// The bot box id and the user box id coincide only by accident in the
	// memory store, so resolve the user's copy by UID.
	list, err := f.payments.ListByUser(context.Background(), userID, domain.MessageFilter{
		HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: domain.PremiumBotUserID}, Limit: 200,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	for _, m := range list.Messages {
		if m.UID == inv.UID {
			stored, ok := f.payments.invoiceByMessage(userID, m.ID)
			if !ok {
				f.t.Fatalf("invoice row missing for message %d", m.ID)
			}
			return answer, stored
		}
	}
	f.t.Fatal("user has no copy of the invoice")
	return answer, domain.BotInvoice{}
}

// pay runs what botInvoiceSettle runs: pre-checkout, the charge, fulfilment.
func (f *usernameShopFixture) pay(userID int64, inv domain.BotInvoice) (domain.BotPreCheckoutAnswer, error) {
	f.t.Helper()
	ctx := context.Background()
	if !inv.Paid {
		ans, handled, err := f.svc.OnPreCheckoutQuery(ctx, domain.BotPreCheckoutQuery{
			BotUserID: inv.BotUserID, UserID: userID, Currency: inv.Currency, TotalAmount: inv.Amount, Payload: inv.Payload,
		})
		if err != nil || !handled {
			f.t.Fatalf("pre-checkout: handled=%v err=%v", handled, err)
		}
		if !ans.OK {
			return ans, nil
		}
	}
	if _, err := f.payments.PayBotInvoice(ctx, inv.ID, userID, 1700000000); err != nil {
		return domain.BotPreCheckoutAnswer{OK: true}, err
	}
	f.fulfil(userID, inv.ID)
	return domain.BotPreCheckoutAnswer{OK: true}, nil
}

func (f *usernameShopFixture) fulfil(userID, invoiceID int64) {
	f.t.Helper()
	f.payments.mu.Lock()
	paid := *f.payments.invoices[invoiceID]
	f.payments.mu.Unlock()
	if !f.svc.OnBotInvoicePaid(context.Background(), paid) {
		f.t.Fatal("fulfilment not handled")
	}
}

func (f *usernameShopFixture) owner(name string) domain.Peer {
	f.t.Helper()
	asset, err := f.usernames.Collectible(context.Background(), name)
	if err != nil {
		return domain.Peer{}
	}
	return asset.Owner
}

func (f *usernameShopFixture) assertCollectible(userID int64, name string) {
	f.t.Helper()
	rows, err := f.usernames.PeerUsernames(context.Background(), domain.Peer{Type: domain.PeerTypeUser, ID: userID})
	if err != nil {
		f.t.Fatal(err)
	}
	for _, row := range rows {
		if strings.EqualFold(row.Username, name) {
			if !row.Collectible() || row.Editable {
				f.t.Fatalf("@%s is not a collectible row: %+v", name, row)
			}
			return
		}
	}
	f.t.Fatalf("@%s not in PeerUsernames %+v", name, rows)
}

func TestPremiumUsernamesMenuButton(t *testing.T) {
	f := newUsernameShopFixture(t)
	menu := f.sendAs(f.userID, "/menu")
	rows := rowTexts(menu)
	if len(rows) != 4 || len(rows[3]) != 2 || rows[3][0] != "ℹ️ About" || rows[3][1] != "🏷 Usernames" {
		t.Fatalf("rows = %q, want Usernames paired with About", rows)
	}
	assertPremiumKeyboard(t, menu)
	_, page := f.press(f.userID, menu, "🏷 Usernames")
	if !strings.Contains(page.Body, "collectible username") {
		t.Fatalf("usernames page = %q", page.Body)
	}
	assertPremiumKeyboard(t, page)
	got := rowTexts(page)
	if len(got) != 3 || got[0][0] != "🔎 Find a username" || got[1][0] != "📋 My usernames" || got[2][0] != "‹ Back" {
		t.Fatalf("usernames page rows = %q", got)
	}
	if n := len(f.botMessages(f.userID)); n != 1 {
		t.Fatalf("usernames page posted %d messages, want an in-place edit", n)
	}
}

func TestPremiumUsernameAvailability(t *testing.T) {
	ctx := context.Background()
	f := newUsernameShopFixture(t)
	other := f.newUser("15550003333")
	if _, err := f.users.UpdateUsername(ctx, other, "takenname"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.users.UpdateUsername(ctx, f.userID, "AnnOwn"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.usernames.Mint(ctx, domain.MintCollectibleUsernameRequest{
		Username: "vaultname", Currency: domain.CollectibleCurrencyStars, Amount: 1, CommandKey: "seed-vault",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.usernames.Mint(ctx, domain.MintCollectibleUsernameRequest{
		Username: "heldnft", Owner: domain.Peer{Type: domain.PeerTypeUser, ID: other},
		Currency: domain.CollectibleCurrencyStars, Amount: 1, CommandKey: "seed-held",
	}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		in      string
		verdict usernameVerdict
		source  usernameSource
		price   int64
	}{
		{"@freename", usernameAvailable, usernameSourceFree, 200},
		{"abcd", usernameAvailable, usernameSourceFree, 1000},
		{"abcde", usernameAvailable, usernameSourceFree, 500},
		{"abcdef", usernameAvailable, usernameSourceFree, 300},
		{"abcdefghijk", usernameAvailable, usernameSourceFree, 100},
		{"TakenName", usernameTaken, 0, 0},
		{"heldnft", usernameTaken, 0, 0},
		{"admin", usernameUnavailable, 0, 0},
		{"@Support", usernameUnavailable, 0, 0},
		{"vaultname", usernameAvailable, usernameSourceVault, 100},
		{"annown", usernameAvailable, usernameSourceOwn, 300},
		{"abc", usernameInvalid, 0, 0},
		{"1abcd", usernameInvalid, 0, 0},
		{"ab-cd", usernameInvalid, 0, 0},
		{strings.Repeat("a", 33), usernameInvalid, 0, 0},
	}
	for _, c := range cases {
		offer, err := f.svc.checkCollectibleUsername(ctx, f.userID, c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if offer.verdict != c.verdict {
			t.Fatalf("%s: verdict = %d, want %d", c.in, offer.verdict, c.verdict)
		}
		if c.verdict == usernameAvailable && (offer.source != c.source || offer.price != c.price) {
			t.Fatalf("%s: source=%d price=%d, want %d/%d", c.in, offer.source, offer.price, c.source, c.price)
		}
	}
	// The own username keeps its casing for the mint.
	if offer, _ := f.svc.checkCollectibleUsername(ctx, f.userID, "annown"); offer.name != "AnnOwn" {
		t.Fatalf("own name = %q", offer.name)
	}
	// Somebody else's plain username is the buyer's "taken", never "own".
	if offer, _ := f.svc.checkCollectibleUsername(ctx, other, "annown"); offer.verdict != usernameTaken {
		t.Fatalf("other user sees own name as %d", offer.verdict)
	}

	// The texts the user sees.
	for in, want := range map[string]string{
		"takenname": "@takenname is taken.",
		"admin":     "@admin isn't available.",
		"abc":       "That isn't a valid username.\nUse 4–32 characters",
	} {
		msg := f.find(f.userID, in)
		if !strings.HasPrefix(msg.Body, want) {
			t.Fatalf("%s: reply %q, want prefix %q", in, msg.Body, want)
		}
		if in != "abc" {
			if _, ok := premiumFindButton(msg, "Try another"); !ok {
				t.Fatalf("%s: no Try another button: %q", in, rowTexts(msg))
			}
		}
		_ = f.sendAs(f.userID, "/cancel")
	}
	offer := f.find(f.userID, "@FreeName")
	for _, want := range []string{"@FreeName", "is available", "Price: 200 ⭐", "Your balance: 5000 ⭐"} {
		if !strings.Contains(offer.Body, want) {
			t.Fatalf("offer %q lacks %q", offer.Body, want)
		}
	}
	rows := rowTexts(offer)
	if len(rows) != 2 || rows[0][0] != "Buy for 200 ⭐" || rows[1][0] != "‹ Back" {
		t.Fatalf("offer rows = %q", rows)
	}
	assertPremiumKeyboard(t, offer)
}

func TestPremiumUsernameFindStateCancelAndInvalidRetry(t *testing.T) {
	f := newUsernameShopFixture(t)
	bad := f.find(f.userID, "ab")
	if !strings.Contains(bad.Body, "isn't a valid username") {
		t.Fatalf("invalid reply = %q", bad.Body)
	}
	// Still armed after an invalid name: the next message is a lookup too.
	good := f.sendAs(f.userID, "goodname")
	if !strings.Contains(good.Body, "is available") {
		t.Fatalf("retry reply = %q", good.Body)
	}
	// A lookup ends the step: plain text opens the menu again.
	if menu := f.sendAs(f.userID, "goodname"); !strings.Contains(menu.Body, "Premium") {
		t.Fatalf("after lookup = %q", menu.Body)
	}
	// /cancel leaves the step.
	menu := f.sendAs(f.userID, "/menu")
	_, page := f.press(f.userID, menu, "🏷 Usernames")
	_, _ = f.press(f.userID, page, "Find a username")
	cancelled := f.sendAs(f.userID, "/cancel")
	if !strings.Contains(cancelled.Body, "🏷 Usernames") {
		t.Fatalf("/cancel reply = %q", cancelled.Body)
	}
	if after := f.sendAs(f.userID, "othername"); strings.Contains(after.Body, "available") {
		t.Fatalf("text after /cancel was still a lookup: %q", after.Body)
	}
	// Back also leaves it.
	menu = f.sendAs(f.userID, "/menu")
	_, page = f.press(f.userID, menu, "🏷 Usernames")
	_, prompt := f.press(f.userID, page, "Find a username")
	_, _ = f.press(f.userID, prompt, "‹ Back")
	if after := f.sendAs(f.userID, "othername"); strings.Contains(after.Body, "available") {
		t.Fatalf("text after Back was still a lookup: %q", after.Body)
	}
}

func TestPremiumUsernameBuyFlowMintsCollectible(t *testing.T) {
	f := newUsernameShopFixture(t)
	offer := f.find(f.userID, "@ShinyN")
	answer, inv := f.buy(f.userID, offer)
	if answer.Message != premiumInvoiceSentText {
		t.Fatalf("buy answer = %+v", answer)
	}
	if inv.Amount != 300 || inv.Currency != domain.PremiumCurrencyStars || inv.Payload != "un:v1:ShinyN" ||
		inv.BotUserID != domain.PremiumBotUserID || inv.ChatID != f.userID {
		t.Fatalf("invoice = %+v", inv)
	}
	invMsg := f.last(f.userID)
	if b, ok := premiumFindButton(invMsg, "Pay 300"); !ok || b.Type != domain.MarkupButtonBuy {
		t.Fatalf("invoice markup = %+v", invMsg.ReplyMarkup)
	}
	if !invMsg.Media.ProductInvoice.Valid() {
		t.Fatalf("invoice media invalid: %+v", invMsg.Media.ProductInvoice)
	}
	if ans, err := f.pay(f.userID, inv); err != nil || !ans.OK {
		t.Fatalf("pay: %+v %v", ans, err)
	}
	if f.payments.balance(f.userID) != 4700 || f.payments.balance(domain.PremiumBotUserID) != 300 {
		t.Fatalf("balances buyer=%d bot=%d", f.payments.balance(f.userID), f.payments.balance(domain.PremiumBotUserID))
	}
	if f.owner("shinyn") != (domain.Peer{Type: domain.PeerTypeUser, ID: f.userID}) {
		t.Fatal("name not minted to the buyer")
	}
	f.assertCollectible(f.userID, "ShinyN")
	asset, _ := f.usernames.Collectible(context.Background(), "shinyn")
	if asset.Currency != domain.CollectibleCurrencyStars || asset.Amount != 300 || asset.Username != "ShinyN" {
		t.Fatalf("asset = %+v", asset)
	}
	done := f.last(f.userID)
	if !strings.HasPrefix(done.Body, "🎉 @ShinyN is yours.") || !strings.Contains(done.Body, "Settings → Username") {
		t.Fatalf("success = %q", done.Body)
	}
	rows := rowTexts(done)
	if len(rows) != 2 || rows[0][0] != "📋 My usernames" || rows[1][0] != "‹ Back to menu" {
		t.Fatalf("success rows = %q", rows)
	}
	assertPremiumKeyboard(t, done)

	// My usernames lists it with its state and purchase date.
	_, mine := f.press(f.userID, done, "My usernames")
	if !strings.Contains(mine.Body, "@ShinyN — on · bought ") {
		t.Fatalf("my usernames = %q", mine.Body)
	}
	if _, err := f.usernames.ToggleUsername(context.Background(), domain.Peer{Type: domain.PeerTypeUser, ID: f.userID}, "ShinyN", false); err != nil {
		t.Fatal(err)
	}
	_, mine = f.tapAs(f.userID, mine, premiumCBUsernameMine)
	if !strings.Contains(mine.Body, "@ShinyN — off") {
		t.Fatalf("my usernames after toggle = %q", mine.Body)
	}
	// It now reads as already yours.
	if again := f.find(f.userID, "shinyn"); !strings.Contains(again.Body, "is already yours") {
		t.Fatalf("lookup of own collectible = %q", again.Body)
	}
}

func TestPremiumMyUsernamesEmpty(t *testing.T) {
	f := newUsernameShopFixture(t)
	menu := f.sendAs(f.userID, "/menu")
	_, page := f.press(f.userID, menu, "🏷 Usernames")
	_, mine := f.press(f.userID, page, "My usernames")
	if !strings.Contains(mine.Body, "You don't have collectible usernames yet.") {
		t.Fatalf("empty list = %q", mine.Body)
	}
}

func TestPremiumUsernameReplayedPaymentMintsOnce(t *testing.T) {
	f := newUsernameShopFixture(t)
	_, inv := f.buy(f.userID, f.find(f.userID, "onceonly"))
	if _, err := f.pay(f.userID, inv); err != nil {
		t.Fatal(err)
	}
	msgs := len(f.botMessages(f.userID))
	// The client retries sendStarsForm: the charge replays and the fulfilment
	// hook runs again with the same charge id.
	f.fulfil(f.userID, inv.ID)
	f.fulfil(f.userID, inv.ID)
	if f.payments.balance(f.userID) != 4800 || f.payments.refunds != 0 {
		t.Fatalf("buyer balance %d refunds %d", f.payments.balance(f.userID), f.payments.refunds)
	}
	assets, _ := f.usernames.List(context.Background(), domain.CollectibleUsernameFilter{Query: "onceonly"})
	if len(assets) != 1 {
		t.Fatalf("assets = %+v", assets)
	}
	transfers, _ := f.usernames.Transfers(context.Background(), assets[0].ID, 10)
	if len(transfers) != 1 {
		t.Fatalf("provenance rows = %d, want one mint", len(transfers))
	}
	if n := len(f.botMessages(f.userID)); n != msgs {
		t.Fatalf("replay posted %d more messages", n-msgs)
	}
}

func TestPremiumUsernameTakenBeforePaymentIsRefunded(t *testing.T) {
	ctx := context.Background()
	f := newUsernameShopFixture(t)
	_, inv := f.buy(f.userID, f.find(f.userID, "racename"))
	// Pre-checkout passed; then somebody else takes the name as a plain
	// username before the charge is fulfilled.
	ans, handled, err := f.svc.OnPreCheckoutQuery(ctx, domain.BotPreCheckoutQuery{
		BotUserID: domain.PremiumBotUserID, UserID: f.userID, Currency: "XTR", TotalAmount: inv.Amount, Payload: inv.Payload,
	})
	if err != nil || !handled || !ans.OK {
		t.Fatalf("pre-checkout = %+v %v %v", ans, handled, err)
	}
	other := f.newUser("15550004444")
	if _, err := f.users.UpdateUsername(ctx, other, "racename"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.payments.PayBotInvoice(ctx, inv.ID, f.userID, 1700000000); err != nil {
		t.Fatal(err)
	}
	f.fulfil(f.userID, inv.ID)
	if f.payments.balance(f.userID) != 5000 || f.payments.refunds != 1 {
		t.Fatalf("buyer balance %d refunds %d, want a full refund", f.payments.balance(f.userID), f.payments.refunds)
	}
	if f.owner("racename").ID != 0 {
		t.Fatal("name was minted despite being taken")
	}
	msg := f.last(f.userID)
	if !strings.Contains(msg.Body, "@racename was taken before your payment went through. 200 ⭐ were refunded.") {
		t.Fatalf("refund message = %q", msg.Body)
	}
	// And a fresh payment attempt is declined at pre-checkout, before any charge.
	_, inv2 := f.buy(f.userID, f.find(f.userID, "racename2"))
	if _, err := f.users.UpdateUsername(ctx, other, "racename2"); err != nil {
		t.Fatal(err)
	}
	if ans, err := f.pay(f.userID, inv2); err != nil || ans.OK || !strings.Contains(ans.Error, "no longer available") {
		t.Fatalf("pre-checkout after taken = %+v %v", ans, err)
	}
	if f.payments.balance(f.userID) != 5000 {
		t.Fatalf("declined payment charged: %d", f.payments.balance(f.userID))
	}
}

func TestPremiumUsernameTwoBuyersRace(t *testing.T) {
	f := newUsernameShopFixture(t)
	second := f.newUser("15550005555")
	_, inv1 := f.buy(f.userID, f.find(f.userID, "hotname"))
	_, inv2 := f.buy(second, f.find(second, "hotname"))
	ctx := context.Background()
	// Both pass pre-checkout and both are charged before either is fulfilled.
	for _, p := range []struct {
		user int64
		inv  domain.BotInvoice
	}{{f.userID, inv1}, {second, inv2}} {
		ans, _, err := f.svc.OnPreCheckoutQuery(ctx, domain.BotPreCheckoutQuery{
			BotUserID: domain.PremiumBotUserID, UserID: p.user, Currency: "XTR", TotalAmount: p.inv.Amount, Payload: p.inv.Payload,
		})
		if err != nil || !ans.OK {
			t.Fatalf("pre-checkout %d: %+v %v", p.user, ans, err)
		}
		if _, err := f.payments.PayBotInvoice(ctx, p.inv.ID, p.user, 1700000000); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for _, p := range []struct {
		user int64
		id   int64
	}{{f.userID, inv1.ID}, {second, inv2.ID}} {
		wg.Add(1)
		go func(user, id int64) {
			defer wg.Done()
			f.payments.mu.Lock()
			paid := *f.payments.invoices[id]
			f.payments.mu.Unlock()
			f.svc.OnBotInvoicePaid(ctx, paid)
		}(p.user, p.id)
	}
	wg.Wait()
	winner := f.owner("hotname")
	if winner.ID != f.userID && winner.ID != second {
		t.Fatalf("owner = %+v", winner)
	}
	if f.payments.refunds != 1 {
		t.Fatalf("refunds = %d, want exactly the loser refunded", f.payments.refunds)
	}
	loser := second
	if winner.ID == second {
		loser = f.userID
	}
	if f.payments.balance(loser) != 5000 || f.payments.balance(winner.ID) != 4800 {
		t.Fatalf("balances winner=%d loser=%d", f.payments.balance(winner.ID), f.payments.balance(loser))
	}
	if !strings.Contains(f.last(loser).Body, "were refunded") {
		t.Fatalf("loser message = %q", f.last(loser).Body)
	}
}

func TestPremiumUsernameVaultSale(t *testing.T) {
	ctx := context.Background()
	f := newUsernameShopFixture(t)
	if _, _, err := f.usernames.Mint(ctx, domain.MintCollectibleUsernameRequest{
		Username: "VaultOne", Currency: domain.CollectibleCurrencyStars, Amount: 1, CommandKey: "seed-vault-one",
	}); err != nil {
		t.Fatal(err)
	}
	second := f.newUser("15550006666")
	_, inv1 := f.buy(f.userID, f.find(f.userID, "vaultone"))
	_, inv2 := f.buy(second, f.find(second, "vaultone"))
	if inv1.Payload != "un:v1:VaultOne" {
		t.Fatalf("vault payload = %q, want the asset's own casing", inv1.Payload)
	}
	if _, err := f.pay(f.userID, inv1); err != nil {
		t.Fatal(err)
	}
	f.assertCollectible(f.userID, "VaultOne")
	// The second buyer was charged before the first fulfilment ran: the vault
	// transfer must not take the name away from the first buyer.
	if _, err := f.payments.PayBotInvoice(ctx, inv2.ID, second, 1700000000); err != nil {
		t.Fatal(err)
	}
	f.fulfil(second, inv2.ID)
	if f.owner("vaultone").ID != f.userID {
		t.Fatalf("owner = %+v, want the first buyer", f.owner("vaultone"))
	}
	if f.payments.refunds != 1 || f.payments.balance(second) != 5000 {
		t.Fatalf("second buyer: refunds %d balance %d", f.payments.refunds, f.payments.balance(second))
	}
}

func TestPremiumUsernameOwnUsernameConverts(t *testing.T) {
	ctx := context.Background()
	f := newUsernameShopFixture(t)
	if _, err := f.users.UpdateUsername(ctx, f.userID, "MyHandle"); err != nil {
		t.Fatal(err)
	}
	offer := f.find(f.userID, "myhandle")
	if !strings.Contains(offer.Body, "This is your current username") {
		t.Fatalf("own offer = %q", offer.Body)
	}
	_, inv := f.buy(f.userID, offer)
	if _, err := f.pay(f.userID, inv); err != nil {
		t.Fatal(err)
	}
	rows, _ := f.usernames.PeerUsernames(ctx, domain.Peer{Type: domain.PeerTypeUser, ID: f.userID})
	if len(rows) != 1 || !rows[0].Collectible() || rows[0].Editable || rows[0].Username != "MyHandle" {
		t.Fatalf("rows after conversion = %+v", rows)
	}
	if f.payments.refunds != 0 {
		t.Fatal("conversion was refunded")
	}
}

func TestPremiumUsernameReservedNeverSold(t *testing.T) {
	ctx := context.Background()

	t.Run("own reserved username", func(t *testing.T) {
		f := newUsernameShopFixture(t)
		// An operator gave the user a reserved name; it still is not for sale.
		if _, err := f.users.UpdateUsername(ctx, f.userID, "support"); err != nil {
			t.Fatal(err)
		}
		if msg := f.find(f.userID, "support"); !strings.HasPrefix(msg.Body, "@support isn't available.") {
			t.Fatalf("reply = %q", msg.Body)
		}
		if _, err := f.svc.checkCollectibleUsername(ctx, f.userID, "support"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("reserved name in the vault", func(t *testing.T) {
		f := newUsernameShopFixture(t)
		if _, _, err := f.usernames.Mint(ctx, domain.MintCollectibleUsernameRequest{
			Username: "admin", Currency: domain.CollectibleCurrencyStars, Amount: 1, CommandKey: "seed-admin",
		}); err != nil {
			t.Fatal(err)
		}
		if msg := f.find(f.userID, "admin"); !strings.HasPrefix(msg.Body, "@admin isn't available.") {
			t.Fatalf("reply = %q", msg.Body)
		}
		// A forged buy tap is refused the same way, without an invoice.
		menu := f.sendAs(f.userID, "/menu")
		answer, _ := f.tapAs(f.userID, menu, premiumCBUsernameBuy+"admin")
		if !strings.Contains(answer.Message, "no longer available") {
			t.Fatalf("forged buy answer = %+v", answer)
		}
		if len(f.payments.invoices) != 0 {
			t.Fatal("an invoice was posted for a reserved name")
		}
	})

	t.Run("reserved between invoice and payment", func(t *testing.T) {
		f := newUsernameShopFixture(t)
		_, inv := f.buy(f.userID, f.find(f.userID, "laterreserved"))
		if _, err := f.payments.PayBotInvoice(ctx, inv.ID, f.userID, 1700000000); err != nil {
			t.Fatal(err)
		}
		// The operator adds the name to TELESRV_RESERVED_USERNAMES (a restart
		// between the invoice and the payment).
		WithReservedUsernames([]string{"admin", "LaterReserved"})(f.svc)
		f.fulfil(f.userID, inv.ID)
		if f.owner("laterreserved").ID != 0 {
			t.Fatal("reserved name was minted")
		}
		if f.payments.refunds != 1 || f.payments.balance(f.userID) != 5000 {
			t.Fatalf("refunds %d balance %d", f.payments.refunds, f.payments.balance(f.userID))
		}
		if msg := f.last(f.userID); !strings.HasPrefix(msg.Body, "@laterreserved isn't available. 100 ⭐ were refunded.") {
			t.Fatalf("refund message = %q", msg.Body)
		}
		// And pre-checkout declines it before charging.
		_, inv2 := f.buy(f.userID, f.find(f.userID, "otherfree"))
		WithReservedUsernames([]string{"otherfree"})(f.svc)
		if ans, err := f.pay(f.userID, inv2); err != nil || ans.OK {
			t.Fatalf("pre-checkout of a newly reserved name = %+v %v", ans, err)
		}
	})
}

func TestPremiumUsernameStaleAndForgedCallbacks(t *testing.T) {
	ctx := context.Background()
	f := newUsernameShopFixture(t)
	offer := f.find(f.userID, "staleone")
	// Somebody else takes it while the offer is open: the stale Buy re-checks.
	other := f.newUser("15550007777")
	if _, err := f.users.UpdateUsername(ctx, other, "staleone"); err != nil {
		t.Fatal(err)
	}
	answer, page := f.press(f.userID, offer, "Buy for")
	if !strings.Contains(answer.Message, "no longer available") || !strings.Contains(page.Body, "@staleone is taken.") {
		t.Fatalf("stale buy: %+v / %q", answer, page.Body)
	}
	if len(f.payments.invoices) != 0 {
		t.Fatal("stale buy posted an invoice")
	}
	// Forged/garbage username data.
	menu := f.sendAs(f.userID, "/menu")
	for _, data := range []string{premiumCBUsernameBuy + "a!", premiumCBUsernameBuy, premiumCBUsernames + ":nope", "pm:v0:un:buy:abcd"} {
		answer, _ := f.tapAs(f.userID, menu, data)
		if answer.Message != premiumStaleButtonText {
			t.Fatalf("%q: answer = %+v", data, answer)
		}
	}
	// The price comes from the server, not from anything the client sends:
	// pre-checkout with a forged payload is declined.
	ans, _, _ := f.svc.OnPreCheckoutQuery(ctx, domain.BotPreCheckoutQuery{
		BotUserID: domain.PremiumBotUserID, UserID: f.userID, Currency: "XTR", TotalAmount: 1, Payload: "garbage",
	})
	if ans.OK {
		t.Fatal("forged payload approved")
	}
	// Other bots are not answered here.
	if _, handled, _ := f.svc.OnPreCheckoutQuery(ctx, domain.BotPreCheckoutQuery{BotUserID: 424242}); handled {
		t.Fatal("pre-checkout handled for a foreign bot")
	}
	if f.svc.OnBotInvoicePaid(ctx, domain.BotInvoice{BotUserID: 424242}) {
		t.Fatal("fulfilment handled for a foreign bot")
	}
}

func TestPremiumUsernameSalesDisabled(t *testing.T) {
	f := newUsernameShopFixture(t)
	menu := f.sendAs(f.userID, "/menu")
	_, page := f.press(f.userID, menu, "🏷 Usernames")
	_, prompt := f.press(f.userID, page, "Find a username")
	offer := f.sendAs(f.userID, "laterclosed")
	_, inv := f.buy(f.userID, offer)

	WithCollectibleUsernameSales(false, f.svc.usernamePrices)(f.svc)
	fresh := f.sendAs(f.userID, "/menu")
	if _, ok := premiumFindButton(fresh, "Usernames"); ok {
		t.Fatalf("Usernames shown while sales are off: %q", rowTexts(fresh))
	}
	if rows := rowTexts(fresh); len(rows[3]) != 1 {
		t.Fatalf("about row = %q", rows[3])
	}
	for _, m := range []domain.Message{page, prompt, offer} {
		for _, data := range []string{premiumCBUsernames, premiumCBUsernameFind, premiumCBUsernameMine, premiumCBUsernameBuy + "laterclosed"} {
			answer, _ := f.tapAs(f.userID, m, data)
			if answer.Message != usernameSalesPaused {
				t.Fatalf("%q: answer = %+v", data, answer)
			}
		}
	}
	if ans, err := f.pay(f.userID, inv); err != nil || ans.OK || ans.Error != usernameSalesPaused {
		t.Fatalf("pre-checkout while closed = %+v %v", ans, err)
	}
	if f.payments.balance(f.userID) != 5000 {
		t.Fatal("charged while sales are closed")
	}
}

func TestPremiumUsernamesHiddenWithoutRegistry(t *testing.T) {
	f := newPremiumBotFixture(t)
	menu := f.send(t, "/menu")
	if _, ok := premiumFindButton(menu, "Usernames"); ok {
		t.Fatal("Usernames shown without a registry")
	}
}

func TestPremiumUsernameBotSuffixNeverSold(t *testing.T) {
	ctx := context.Background()
	f := newUsernameShopFixture(t)
	for _, name := range []string{"coolbot", "CoolBOT", "@my_Bot"} {
		offer, err := f.svc.checkCollectibleUsername(ctx, f.userID, name)
		if err != nil || offer.verdict != usernameUnavailable {
			t.Fatalf("%s: verdict %d err %v, want unavailable", name, offer.verdict, err)
		}
	}
	if msg := f.find(f.userID, "CoolBot"); !strings.HasPrefix(msg.Body, "@CoolBot isn't available.") {
		t.Fatalf("reply = %q", msg.Body)
	}
	// Even sitting in the vault it is not offered.
	if _, _, err := f.usernames.Mint(ctx, domain.MintCollectibleUsernameRequest{
		Username: "vaultbot", Currency: domain.CollectibleCurrencyStars, Amount: 1, CommandKey: "seed-vaultbot",
	}); err != nil {
		t.Fatal(err)
	}
	if offer, _ := f.svc.checkCollectibleUsername(ctx, f.userID, "vaultbot"); offer.verdict != usernameUnavailable {
		t.Fatalf("vault bot name verdict = %d", offer.verdict)
	}
	// Pre-checkout declines and fulfilment refunds a forged/paid bot-only name.
	ans, _, _ := f.svc.OnPreCheckoutQuery(ctx, domain.BotPreCheckoutQuery{
		BotUserID: domain.PremiumBotUserID, UserID: f.userID, Currency: "XTR", TotalAmount: 300, Payload: "un:v1:shopbot",
	})
	if ans.OK {
		t.Fatal("pre-checkout approved a bot-only name")
	}
	f.payments.mu.Lock()
	f.payments.nextID++
	id := f.payments.nextID
	f.payments.invoices[id] = &domain.BotInvoice{
		ID: id, BotUserID: domain.PremiumBotUserID, ChatID: f.userID, Amount: 300,
		Currency: domain.PremiumCurrencyStars, Payload: "un:v1:shopbot", Title: "t", Description: "d",
	}
	f.payments.mu.Unlock()
	if _, err := f.payments.PayBotInvoice(ctx, id, f.userID, 1700000000); err != nil {
		t.Fatal(err)
	}
	f.fulfil(f.userID, id)
	if f.owner("shopbot").ID != 0 || f.payments.refunds != 1 || f.payments.balance(f.userID) != 5000 {
		t.Fatalf("bot-only fulfilment: owner %+v refunds %d balance %d", f.owner("shopbot"), f.payments.refunds, f.payments.balance(f.userID))
	}
	if msg := f.last(f.userID); !strings.HasPrefix(msg.Body, "@shopbot isn't available.") {
		t.Fatalf("refund message = %q", msg.Body)
	}
}
