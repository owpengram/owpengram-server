package bots

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/nowpayments"
	"telesrv/internal/domain"
)

// Test-only credentials; never real ones.
const (
	npBotKey    = "bot-test-api-key-0001"
	npBotSecret = "bot-test-ipn-secret-0001"
)

// npBotFake is an httptest NOWPayments API: the invoices asked for and the
// payments the test sets.
type npBotFake struct {
	mu       sync.Mutex
	srv      *httptest.Server
	invoices []map[string]any
	payments map[string]map[string]any
}

func newNPBotFake(t *testing.T) *npBotFake {
	f := &npBotFake{payments: map[string]map[string]any{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/status":
			_, _ = io.WriteString(w, `{"message":"OK"}`)
		case r.Header.Get("x-api-key") != npBotKey:
			w.WriteHeader(http.StatusForbidden)
		case r.URL.Path == "/v1/merchant/coins":
			_, _ = io.WriteString(w, `{"currencies":["btc","eth"]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/invoice":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.invoices = append(f.invoices, req)
			id := 5100 + len(f.invoices)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": fmt.Sprint(id), "order_id": req["order_id"], "price_amount": fmt.Sprint(req["price_amount"]),
				"price_currency": "usd", "invoice_url": fmt.Sprintf("https://nowpayments.example/payment/?iid=%d", id)})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/payment/"):
			p, ok := f.payments[strings.TrimPrefix(r.URL.Path, "/v1/payment/")]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(p)
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"message":"not in this fake"}`)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *npBotFake) invoiceCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.invoices)
}

type npBotSealer struct{}

func (npBotSealer) SealSecret(label, plaintext string) ([]byte, string, error) {
	return []byte(label + "|" + plaintext), "check", nil
}

func (npBotSealer) OpenSecret(label string, sealed []byte, _ string) (string, error) {
	v, ok := strings.CutPrefix(string(sealed), label+"|")
	if !ok {
		return "", errors.New("not sealed with this label")
	}
	return v, nil
}

// selectProvider switches the app checkouts' provider ("nowpayments" in
// the sandbox, or "hotwallet").
func (f *cryptoBotFixture) selectProvider(t *testing.T, provider string) {
	t.Helper()
	ctx := context.Background()
	v, err := f.cp.ProviderView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ch := cryptopay.ProviderChange{Provider: provider, ExpectedVersion: v.Version}
	if provider == cryptopay.ProviderNowPayments && !v.APIKeySet {
		sb := true
		ch.APIKey, ch.IPNSecret, ch.Sandbox = npBotKey, npBotSecret, &sb
	}
	if _, err := f.cp.ApplyProviderSettings(ctx, ch, "ops"); err != nil {
		t.Fatal(err)
	}
}

func newNPBotFixture(t *testing.T) (*cryptoBotFixture, *npBotFake) {
	t.Helper()
	api := newNPBotFake(t)
	f := newCryptoBotFixture(t, false, cryptopay.WithNowPaymentsAPI(api.srv.URL, api.srv.Client()))
	f.cp.SetSecretSealer(npBotSealer{})
	f.cp.SetCheckoutBaseURL("https://web.example.test")
	f.selectProvider(t, cryptopay.ProviderNowPayments)
	if f.cp.CheckoutProvider() != cryptopay.ProviderNowPayments {
		t.Fatal("NOWPayments is not taking the payments")
	}
	return f, api
}

func botTexts(msg domain.Message) string {
	var b strings.Builder
	b.WriteString(msg.Body)
	for _, row := range rowTexts(msg) {
		b.WriteString("\n" + strings.Join(row, " | "))
	}
	return b.String()
}

// While NOWPayments takes the payments, @premiumbot sells the apps' package
// list through NOWPayments' page: no coin page, never the server wallet's
// (Sepolia) coins; a second tap reuses the open invoice; the IPN credits it
// once and the invoice message shows it.
func TestPremiumBotBuyStarsThroughNowPayments(t *testing.T) {
	f, api := newNPBotFixture(t)
	ctx := context.Background()
	menu := f.send(t, "/start")
	_, page := f.press(t, menu, "Stars")
	_, page = f.press(t, page, "Buy Stars")
	assertPremiumKeyboard(t, page)
	all := botTexts(page)
	if !strings.Contains(page.Body, "NOWPayments") || strings.Contains(all, "Sepolia") || strings.Contains(all, "ETH ·") ||
		len(rowTexts(page)) != len(f.cp.Packages())+1 || len(f.cp.Packages()) != 7 {
		t.Fatalf("packages page: %s", all)
	}
	// The apps' list (the default packages, NOWPayments' minimum applied:
	// not measured here, so the built-in $12.00 floor and its minimum
	// package), not the server wallet's.
	if _, ok := premiumFindButton(page, "2500 Stars"); ok {
		t.Fatalf("a package below the floor offered: %s", all)
	}
	if _, ok := premiumFindButton(page, "2600 Stars · $12.09"); !ok {
		t.Fatalf("no 2600 Stars · $12.09 in %s", all)
	}
	answer, _ := f.press(t, page, "2600 Stars · $12.09")
	if answer.Message != premiumInvoiceSentText {
		t.Fatalf("answer = %+v", answer)
	}
	msgs := f.botMessages(t)
	invMsg := msgs[len(msgs)-1]
	assertPremiumKeyboard(t, invMsg)
	body := botTexts(invMsg)
	for _, want := range []string{"Invoice #1", "2600 Stars for $12.09", "NOWPayments", "Waiting for payment"} {
		if !strings.Contains(body, want) {
			t.Fatalf("invoice lacks %q: %s", want, body)
		}
	}
	if strings.Contains(body, "Sepolia") || strings.Contains(body, "0x") || !invMsg.Media.IsZero() {
		t.Fatalf("server-wallet details in the invoice: %s", body)
	}
	pay, ok := premiumFindButton(invMsg, "Pay $12.09")
	if !ok || pay.Type != domain.MarkupButtonURL || pay.URL != "https://nowpayments.example/payment/?iid=5101" {
		t.Fatalf("pay button = %+v", pay)
	}
	if api.invoiceCount() != 1 || api.invoices[0]["price_amount"] != 12.09 {
		t.Fatalf("NOWPayments invoices = %v", api.invoices)
	}
	inv, _, _ := f.cp.Invoice(ctx, 1)
	if inv.Provider != cryptopay.ProviderNowPayments || inv.BotMessageID != invMsg.ID || inv.CheckoutID == "" {
		t.Fatalf("invoice = %+v", inv)
	}

	// The same package again: the open invoice, not a second one.
	answer, _ = f.press(t, page, "2600 Stars · $12.09")
	msgs = f.botMessages(t)
	if answer.Message != premiumInvoiceSentText || api.invoiceCount() != 1 || !strings.Contains(msgs[len(msgs)-1].Body, "Invoice #1") {
		t.Fatalf("second tap: answer %+v, invoices %d, %q", answer, api.invoiceCount(), msgs[len(msgs)-1].Body)
	}
	invMsg = msgs[len(msgs)-1]
	// A coin button from before the switch, and the receiver itself, never
	// sell the server wallet's coins.
	stale := f.pressData(t, page, premiumCBCryptoCoin+"2600:sepolia:ETH")
	if !strings.Contains(stale.Message, "no longer available") {
		t.Fatalf("stale coin button: %+v", stale)
	}
	if _, err := f.cp.CreateInvoice(ctx, f.userID, 100, "sepolia:ETH"); !errors.Is(err, cryptopay.ErrDisabled) {
		t.Fatalf("server-wallet invoice while NOWPayments is active: %v", err)
	}
	if api.invoiceCount() != 1 {
		t.Fatalf("invoices after the stale button = %d", api.invoiceCount())
	}

	// NOWPayments reports the payment finished: credited once, the invoice
	// message and a notification show it; a repeated IPN changes nothing.
	inv, _, _ = f.cp.Invoice(ctx, 1)
	payment := map[string]any{"payment_id": json.Number("77"), "payment_status": "finished", "invoice_id": json.Number(inv.ProviderInvoiceID),
		"order_id": fmt.Sprintf("owpg-%d", inv.ID), "price_amount": json.Number("12.09"), "price_currency": "usd",
		"pay_currency": "btc", "pay_amount": json.Number("0.00003"), "actually_paid": json.Number("0.00003"),
		"outcome_amount": json.Number("2.30"), "outcome_currency": "usdttrc20", "parent_payment_id": nil}
	api.mu.Lock()
	api.payments["77"] = payment
	api.mu.Unlock()
	raw, _ := json.Marshal(payment)
	sig, err := nowpayments.Sign(raw, npBotSecret)
	if err != nil {
		t.Fatal(err)
	}
	before := len(f.botMessages(t))
	for i := 0; i < 2; i++ {
		if err := f.cp.HandleNowPaymentsIPN(ctx, raw, sig); err != nil {
			t.Fatalf("IPN %d: %v", i, err)
		}
	}
	bal, _ := f.ledger.GetBalance(ctx, f.userID)
	if bal.Balance != 2600 {
		t.Fatalf("balance = %d", bal.Balance)
	}
	invMsg = f.reload(t, invMsg)
	if !strings.Contains(invMsg.Body, "✅ 2600 Stars credited") {
		t.Fatalf("credited invoice: %q", invMsg.Body)
	}
	if _, ok := premiumFindButton(invMsg, "Pay"); ok {
		t.Fatal("credited invoice still offers Pay")
	}
	msgs = f.botMessages(t)
	if len(msgs) != before+1 || !strings.Contains(msgs[len(msgs)-1].Body, "($12.09) is confirmed") {
		t.Fatalf("credit notification: %d -> %d %q", before, len(msgs), msgs[len(msgs)-1].Body)
	}

	// Paid: the next tap opens a new invoice.
	if answer, _ = f.press(t, page, "2600 Stars · $12.09"); answer.Message != premiumInvoiceSentText || api.invoiceCount() != 2 {
		t.Fatalf("after the credit: answer %+v, invoices %d", answer, api.invoiceCount())
	}
}

// Back on the server wallet, @premiumbot is as before: its own packages and
// the coin page.
func TestPremiumBotBuyStarsBackOnServerWallet(t *testing.T) {
	f, _ := newNPBotFixture(t)
	f.selectProvider(t, cryptopay.ProviderHotWallet)
	if f.cp.CheckoutProvider() != "" {
		t.Fatalf("provider = %q", f.cp.CheckoutProvider())
	}
	menu := f.send(t, "/start")
	_, page := f.press(t, menu, "Stars")
	_, page = f.press(t, page, "Buy Stars")
	if strings.Contains(page.Body, "NOWPayments") || len(rowTexts(page)) != 3 {
		t.Fatalf("packages page: %s", botTexts(page))
	}
	_, page = f.press(t, page, "500 Stars · $8.99")
	if !strings.Contains(page.Body, "0.002997 ETH") {
		t.Fatalf("coin page: %s", botTexts(page))
	}
	if answer, _ := f.press(t, page, "ETH · Sepolia"); answer.Message != premiumInvoiceSentText {
		t.Fatalf("answer = %+v", answer)
	}
}
