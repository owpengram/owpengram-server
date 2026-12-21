package cryptopay_test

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
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/nowpayments"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// Test-only credentials; never real ones.
const (
	npTestKey    = "test-api-key-0001"
	npTestSecret = "test-ipn-secret-0001"
	npBase       = "https://web.example.test"
)

// userID is the buying account of the tests.
const userID = 42

// recorder is a Notifier that records what it is told.
type recorder struct {
	mu       sync.Mutex
	changed  []domain.CryptoInvoice
	credited []domain.CryptoInvoice
}

func (r *recorder) CryptoInvoiceChanged(_ context.Context, inv domain.CryptoInvoice) {
	r.mu.Lock()
	r.changed = append(r.changed, inv)
	r.mu.Unlock()
}

func (r *recorder) CryptoInvoiceCredited(_ context.Context, inv domain.CryptoInvoice) {
	r.mu.Lock()
	r.credited = append(r.credited, inv)
	r.mu.Unlock()
}

// fakeSealer stands in for the credentials key (credkey.Vault).
type fakeSealer struct{ broken bool }

func (f fakeSealer) SealSecret(label, plaintext string) ([]byte, string, error) {
	return []byte(label + "|" + plaintext), "kc", nil
}

func (f fakeSealer) OpenSecret(label string, sealed []byte, keyCheck string) (string, error) {
	if f.broken || keyCheck != "kc" {
		return "", errors.New("wrong wallet key")
	}
	v, ok := strings.CutPrefix(string(sealed), label+"|")
	if !ok {
		return "", errors.New("not sealed with this label")
	}
	return v, nil
}

// npFake is an httptest NOWPayments API: invoices it was asked for, and
// payments the test sets (GET /v1/payment/{id} answers them).
type npFake struct {
	mu       sync.Mutex
	srv      *httptest.Server
	invoices []map[string]any
	payments map[string]map[string]any
	gets     int
	down     bool
	// mins: GET /v1/min-amount's fiat_equivalent per coin (a coin not
	// listed answers 400); minGets counts those calls. belowMin: POST
	// /v1/invoice answers NOWPayments' below-minimum refusal.
	mins     map[string]string
	minGets  int
	belowMin bool
	// minFail: the next min-amount calls per coin that answer 502.
	minFail map[string]int
	// coins: the account's enabled coins (nil = btc and eth).
	coins []string
	// minFee: each min-amount call's is_fee_paid_by_user ("" = absent).
	minFee []string
}

func newNPFake(t *testing.T) *npFake {
	t.Helper()
	f := &npFake{payments: map[string]map[string]any{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *npFake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if f.down {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if r.URL.Path != "/v1/status" && r.Header.Get("x-api-key") != npTestKey {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"Invalid api key"}`)
		return
	}
	switch {
	case r.URL.Path == "/v1/status":
		_, _ = io.WriteString(w, `{"message":"OK"}`)
	case r.URL.Path == "/v1/merchant/coins":
		coins := f.coins
		if coins == nil {
			coins = []string{"btc", "eth"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"currencies": coins})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/min-amount":
		f.minGets++
		f.minFee = append(f.minFee, r.URL.Query().Get("is_fee_paid_by_user"))
		coin := r.URL.Query().Get("currency_from")
		if f.minFail[coin] > 0 {
			f.minFail[coin]--
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		fiat, ok := f.mins[coin]
		if !ok || r.URL.Query().Get("fiat_equivalent") != "usd" || r.URL.Query().Has("currency_to") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"message":"currency not supported"}`)
			return
		}
		_, _ = io.WriteString(w, `{"currency_from":"`+coin+`","currency_to":"usdttrc20","min_amount":0.001,"fiat_equivalent":`+fiat+`}`)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/invoice" && f.belowMin:
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"statusCode":400,"code":"AMOUNT_MINIMAL_ERROR","message":"Crypto amount 0.0001 is less than minimal"}`)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/invoice":
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.invoices = append(f.invoices, req)
		id := 4522625840 + len(f.invoices)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": fmt.Sprint(id), "order_id": req["order_id"], "price_amount": fmt.Sprint(req["price_amount"]),
			"price_currency": "usd", "invoice_url": fmt.Sprintf("https://nowpayments.example/payment/?iid=%d", id)})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/payment/"):
		f.gets++
		p, ok := f.payments[strings.TrimPrefix(r.URL.Path, "/v1/payment/")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"Payment not found"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(p)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *npFake) setPayment(id string, p map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p["payment_id"] = json.Number(id)
	f.payments[id] = p
}

type npHarness struct {
	store  *memory.CryptoPayStore
	stars  *memory.StarsStore
	svc    *cryptopay.Service
	api    *npFake
	notify *recorder
	now    time.Time
	sleeps []time.Duration // the minimum check's waits
}

func newNPHarness(t *testing.T, sealer cryptopay.SecretSealer, st *memory.CryptoPayStore, api *npFake) *npHarness {
	t.Helper()
	h := &npHarness{store: st, api: api, notify: &recorder{}, now: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}
	if h.store == nil {
		h.stars = memory.NewStarsStore()
		h.store = memory.NewCryptoPayStore(h.stars)
	}
	if h.api == nil {
		h.api = newNPFake(t)
	}
	h.svc = cryptopay.NewService(h.store,
		cryptopay.WithClock(func() time.Time { return h.now }), cryptopay.WithNowPaymentsAPI(h.api.srv.URL, h.api.srv.Client()))
	h.svc.SetNotifier(h.notify)
	cryptopay.SetNowPaymentsMinimumSleep(h.svc, func(d time.Duration) { h.sleeps = append(h.sleeps, d) })
	if sealer != nil {
		h.svc.SetSecretSealer(sealer)
	}
	h.svc.SetCheckoutBaseURL(npBase)
	_ = h.svc.LoadOverride(context.Background())
	return h
}

// selectNowPayments selects NOWPayments and measures a low minimum (BTC and
// ETH $0.20), so every package is offered.
func (h *npHarness) selectNowPayments(t *testing.T) {
	t.Helper()
	h.selectNowPaymentsUnmeasured(t)
	h.api.mu.Lock()
	if h.api.mins == nil {
		h.api.mins = map[string]string{"btc": "0.20", "eth": "0.20"}
	}
	h.api.mu.Unlock()
	cryptopay.RefreshNowPaymentsMinimum(context.Background(), h.svc)
}

// selectNowPaymentsUnmeasured selects NOWPayments without measuring its
// minimum (the built-in default floor applies).
func (h *npHarness) selectNowPaymentsUnmeasured(t *testing.T) {
	t.Helper()
	sb := true
	v, err := h.svc.ProviderView(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ApplyProviderSettings(context.Background(), cryptopay.ProviderChange{Provider: "nowpayments",
		APIKey: npTestKey, IPNSecret: npTestSecret, Sandbox: &sb, ExpectedVersion: v.Version}, "ops"); err != nil {
		t.Fatal(err)
	}
}

func (h *npHarness) checkout(t *testing.T) (string, domain.CryptoInvoice) {
	t.Helper()
	ctx := context.Background()
	token, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 100, FormID: 7})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := h.svc.CheckoutInvoice(ctx, token, cryptopay.CheckoutCoinNowPayments)
	if err != nil {
		t.Fatal(err)
	}
	return token, inv
}

// ipn signs body the way NOWPayments does and delivers it.
func (h *npHarness) ipn(t *testing.T, fields map[string]any) error {
	t.Helper()
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := nowpayments.Sign(body, npTestSecret)
	if err != nil {
		t.Fatal(err)
	}
	return h.svc.HandleNowPaymentsIPN(context.Background(), body, sig)
}

func (h *npHarness) invoice(t *testing.T, id int64) domain.CryptoInvoice {
	t.Helper()
	inv, ok, err := h.store.GetInvoice(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("invoice %d: ok=%v err=%v", id, ok, err)
	}
	return inv
}

func (h *npHarness) balance(t *testing.T) int64 {
	t.Helper()
	b, err := h.stars.GetBalance(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return b.Balance
}

func npPayment(inv domain.CryptoInvoice, status string) map[string]any {
	return map[string]any{"payment_status": status, "invoice_id": json.Number(inv.ProviderInvoiceID),
		"order_id": fmt.Sprintf("owpg-%d", inv.ID), "price_amount": json.Number(fmt.Sprintf("%d.%02d", inv.USDCents/100, inv.USDCents%100)), "price_currency": "usd",
		"pay_currency": "btc", "pay_amount": json.Number("0.00002"), "actually_paid": json.Number("0.00002"),
		"outcome_amount": json.Number("1.95"), "outcome_currency": "usdttrc20", "parent_payment_id": nil}
}

func TestNowPaymentsCheckoutCreditsExactlyOnce(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	if h.svc.Enabled() {
		t.Fatal("nothing configured: crypto payments must be off")
	}
	h.selectNowPayments(t)
	if !h.svc.Enabled() || h.svc.CheckoutProvider() != "nowpayments" || !h.svc.Testnet() {
		t.Fatalf("enabled=%v provider=%q testnet=%v", h.svc.Enabled(), h.svc.CheckoutProvider(), h.svc.Testnet())
	}
	// The label names the coins, not the company.
	if len(h.svc.Packages()) == 0 || !strings.Contains(h.svc.CoinsLabel(), "USDT") || strings.Contains(h.svc.CoinsLabel(), "NOWPayments") {
		t.Fatalf("packages=%v label=%q", h.svc.Packages(), h.svc.CoinsLabel())
	}
	token, inv := h.checkout(t)
	if inv.Provider != "nowpayments" || !inv.ProviderSandbox || inv.ProviderInvoiceID == "" || !strings.HasPrefix(inv.ProviderURL, "https://") ||
		inv.USDCents != 51 || inv.Status != domain.CryptoInvoicePending {
		t.Fatalf("invoice %+v", inv)
	}
	if len(h.api.invoices) != 1 {
		t.Fatalf("NOWPayments invoices = %d", len(h.api.invoices))
	}
	req := h.api.invoices[0]
	back := npBase + "/pay/" + token + "/done"
	if req["price_amount"] != 0.51 || req["price_currency"] != "usd" || req["order_id"] != fmt.Sprintf("owpg-%d", inv.ID) ||
		req["ipn_callback_url"] != npBase+"/pay/nowpayments/ipn" || req["success_url"] != back || req["cancel_url"] != back ||
		req["partially_paid_url"] != back || req["pay_currency"] != nil {
		t.Fatalf("invoice request %v", req)
	}
	// The page asking again reuses the invoice.
	again, err := h.svc.CheckoutInvoice(ctx, token, cryptopay.CheckoutCoinNowPayments)
	if err != nil || again.ID != inv.ID || len(h.api.invoices) != 1 {
		t.Fatalf("reuse: %+v %v (%d remote invoices)", again, err, len(h.api.invoices))
	}
	if _, err := h.svc.CheckoutInvoice(ctx, token, "sepolia:ETH"); !errors.Is(err, cryptopay.ErrUnknownCoin) {
		t.Fatalf("a chain coin with NOWPayments selected: %v", err)
	}

	// Unsigned or wrongly signed: rejected, nothing recorded.
	body, _ := json.Marshal(npPayment(inv, "finished"))
	if err := h.svc.HandleNowPaymentsIPN(ctx, body, ""); !errors.Is(err, nowpayments.ErrBadSignature) {
		t.Fatalf("unsigned IPN: %v", err)
	}
	other, _ := nowpayments.Sign(body, "some-other-secret")
	if err := h.svc.HandleNowPaymentsIPN(ctx, body, other); !errors.Is(err, nowpayments.ErrBadSignature) {
		t.Fatalf("badly signed IPN: %v", err)
	}

	// confirming: in progress, not credited.
	p := npPayment(inv, "confirming")
	p["payment_id"] = json.Number("5001")
	if err := h.ipn(t, p); err != nil {
		t.Fatal(err)
	}
	if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoiceSeen || got.ProviderPaymentID != "5001" || h.balance(t) != 0 {
		t.Fatalf("after confirming: %s %q balance %d", got.Status, got.ProviderPaymentID, h.balance(t))
	}

	// finished (and the API agrees): credited once, however often the IPN
	// comes.
	h.api.setPayment("5001", npPayment(inv, "finished"))
	p = npPayment(inv, "finished")
	p["payment_id"] = json.Number("5001")
	for i := 0; i < 3; i++ {
		if err := h.ipn(t, p); err != nil {
			t.Fatal(err)
		}
	}
	got := h.invoice(t, inv.ID)
	if got.Status != domain.CryptoInvoiceCredited || got.StarsCredited != 100 || got.CreditTxHash != "5001" || got.CreditedBy != "nowpayments" ||
		got.PayCurrency != "btc" || got.ActuallyPaid != "0.00002" || got.OutcomeAmount != "1.95" {
		t.Fatalf("after finished: %+v", got)
	}
	if h.balance(t) != 100 || len(h.notify.credited) != 1 {
		t.Fatalf("balance %d, credited events %d", h.balance(t), len(h.notify.credited))
	}
	// A late stale notification changes nothing.
	p["payment_status"] = "confirming"
	if err := h.ipn(t, p); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.svc.ReconcileProviderPayment(ctx, inv.ID, "", false); err != nil {
		t.Fatal(err)
	}
	if h.balance(t) != 100 || len(h.notify.credited) != 1 || h.invoice(t, inv.ID).Status != domain.CryptoInvoiceCredited {
		t.Fatal("credited twice or uncredited")
	}
	// The checkout is paid now.
	if paid, err := h.svc.CheckoutInvoice(ctx, token, cryptopay.CheckoutCoinNowPayments); err != nil || paid.ID != inv.ID || !paid.Status.Credited() {
		t.Fatalf("paid checkout: %+v %v", paid, err)
	}
}

func TestNowPaymentsFinishedIPNIsReadBackAndPolled(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t)
	_, inv := h.checkout(t)

	// The IPN says finished but the API does not (yet): not credited.
	h.api.setPayment("6001", npPayment(inv, "sending"))
	p := npPayment(inv, "finished")
	p["payment_id"] = json.Number("6001")
	if err := h.ipn(t, p); err != nil {
		t.Fatal(err)
	}
	if got := h.invoice(t, inv.ID); got.Status.Credited() || h.balance(t) != 0 {
		t.Fatalf("credited without the API's word: %s", got.Status)
	}
	// The API cannot be reached: still not credited, recorded for later.
	h.api.down = true
	if err := h.ipn(t, p); err != nil {
		t.Fatal(err)
	}
	if got := h.invoice(t, inv.ID); got.Status.Credited() {
		t.Fatal("credited while the API was down")
	}
	// Polling picks it up once the API says finished (no further IPN).
	h.api.down = false
	h.api.setPayment("6001", npPayment(inv, "finished"))
	h.now = h.now.Add(2 * time.Minute)
	if _, _, err := h.svc.ReconcileProviderPayment(ctx, inv.ID, "", false); err != nil {
		t.Fatal(err)
	}
	if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoiceCredited || h.balance(t) != 100 {
		t.Fatalf("after poll: %s balance %d", got.Status, h.balance(t))
	}
}

func TestNowPaymentsMissedIPNReconcileByPaymentID(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t)
	_, inv := h.checkout(t)
	_, inv2 := func() (string, domain.CryptoInvoice) {
		token, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 100, FormID: 8})
		if err != nil {
			t.Fatal(err)
		}
		i, err := h.svc.CheckoutInvoice(ctx, token, cryptopay.CheckoutCoinNowPayments)
		if err != nil {
			t.Fatal(err)
		}
		return token, i
	}()
	h.api.setPayment("7001", npPayment(inv2, "finished"))
	// A payment of another order cannot settle this invoice.
	if _, _, err := h.svc.ReconcileProviderPayment(ctx, inv.ID, "7001", false); err == nil {
		t.Fatal("reconciled a foreign payment")
	}
	if _, _, err := h.svc.ReconcileProviderPayment(ctx, inv.ID, "404404", false); err == nil {
		t.Fatal("reconciled an unknown payment")
	}
	h.api.setPayment("7002", npPayment(inv, "finished"))
	if got, pay, err := h.svc.ReconcileProviderPayment(ctx, inv.ID, "7002", true); err != nil || got.Status.Credited() || pay.PaymentID != "7002" {
		t.Fatalf("dry run: %s %+v %v", got.Status, pay, err)
	}
	if got, _, err := h.svc.ReconcileProviderPayment(ctx, inv.ID, "7002", false); err != nil || got.Status != domain.CryptoInvoiceCredited {
		t.Fatalf("reconcile: %+v %v", got, err)
	}
	if h.balance(t) != 100 || h.invoice(t, inv2.ID).Status.Credited() {
		t.Fatal("wrong invoice credited")
	}
}

func TestNowPaymentsNotAutoCredited(t *testing.T) {
	cases := []struct {
		name   string
		edit   func(p map[string]any)
		status domain.CryptoInvoiceStatus
	}{
		{"partially paid", func(p map[string]any) { p["payment_status"] = "partially_paid" }, domain.CryptoInvoiceUnderpaid},
		{"other price", func(p map[string]any) { p["price_amount"] = json.Number("0.99") }, domain.CryptoInvoicePaid},
		{"other currency", func(p map[string]any) { p["price_currency"] = "eur" }, domain.CryptoInvoicePaid},
		{"repeated deposit", func(p map[string]any) { p["parent_payment_id"] = json.Number("8000") }, domain.CryptoInvoicePaid},
		{"failed", func(p map[string]any) { p["payment_status"] = "failed" }, domain.CryptoInvoiceExpired},
		{"expired", func(p map[string]any) { p["payment_status"] = "expired" }, domain.CryptoInvoiceExpired},
		{"waiting", func(p map[string]any) { p["payment_status"] = "waiting" }, domain.CryptoInvoicePending},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newNPHarness(t, fakeSealer{}, nil, nil)
			h.selectNowPayments(t)
			_, inv := h.checkout(t)
			p := npPayment(inv, "finished")
			c.edit(p)
			h.api.setPayment("9001", p)
			ipn := npPayment(inv, "finished")
			c.edit(ipn)
			ipn["payment_id"] = json.Number("9001")
			if err := h.ipn(t, ipn); err != nil {
				t.Fatal(err)
			}
			if got := h.invoice(t, inv.ID); got.Status != c.status || h.balance(t) != 0 {
				t.Fatalf("status %s (want %s), balance %d", got.Status, c.status, h.balance(t))
			}
		})
	}
}

func TestNowPaymentsIPNForeignOrders(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	h.selectNowPayments(t)
	_, inv := h.checkout(t)
	for name, edit := range map[string]func(map[string]any){
		"not our order id":     func(p map[string]any) { p["order_id"] = "shop-1" },
		"unknown invoice":      func(p map[string]any) { p["order_id"] = "owpg-999999" },
		"other remote invoice": func(p map[string]any) { p["invoice_id"] = json.Number("1") },
	} {
		p := npPayment(inv, "finished")
		edit(p)
		p["payment_id"] = json.Number("9100")
		h.api.setPayment("9100", p)
		if err := h.ipn(t, p); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoicePending || h.balance(t) != 0 {
			t.Fatalf("%s: invoice %s balance %d", name, got.Status, h.balance(t))
		}
	}
}

func TestNowPaymentsConfigNeverFatal(t *testing.T) {
	ctx := context.Background()
	stars := memory.NewStarsStore()
	st := memory.NewCryptoPayStore(stars)
	// Stored by a server whose credentials key was lost since.
	if _, err := st.SaveProviderSettings(ctx, domain.CryptoPayProviderSettings{Provider: "nowpayments",
		NowPaymentsAPIKeySealed: []byte("garbage"), NowPaymentsIPNSecretSealed: []byte("garbage"), NowPaymentsKeyCheck: "other"}, 0); err != nil {
		t.Fatal(err)
	}
	for name, sealer := range map[string]cryptopay.SecretSealer{"no credentials key": nil, "wrong credentials key": fakeSealer{broken: true}, "garbage": fakeSealer{}} {
		h := newNPHarness(t, sealer, st, nil)
		if h.svc.Enabled() || h.svc.CheckoutProvider() != "" {
			t.Fatalf("%s: provider active with unreadable credentials", name)
		}
		v, err := h.svc.ProviderView(ctx)
		if err != nil || len(v.Problems) == 0 || v.Active || v.APIKeySet {
			t.Fatalf("%s: view %+v %v", name, v, err)
		}
		if err := h.svc.HandleNowPaymentsIPN(ctx, []byte(`{}`), "00"); !errors.Is(err, cryptopay.ErrIPNNotConfigured) {
			t.Fatalf("%s: IPN without a secret: %v", name, err)
		}
	}
	// Selected but never given credentials, and no checkout base URL.
	st2 := memory.NewCryptoPayStore(stars)
	if _, err := st2.SaveProviderSettings(ctx, domain.CryptoPayProviderSettings{Provider: "nowpayments"}, 0); err != nil {
		t.Fatal(err)
	}
	h := newNPHarness(t, fakeSealer{}, st2, nil)
	if h.svc.Enabled() {
		t.Fatal("active without credentials")
	}
	// The admin can fix it: entering the credentials turns it on, no restart.
	h.selectNowPayments(t)
	if !h.svc.Enabled() {
		t.Fatal("not active after entering the credentials")
	}
	// A restart reads them back.
	h2 := newNPHarness(t, fakeSealer{}, st2, h.api)
	if h2.svc.CheckoutProvider() != "nowpayments" {
		v, _ := h2.svc.ProviderView(ctx)
		t.Fatalf("after restart: %+v", v)
	}
}

func TestNowPaymentsProviderSettingsChecks(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	sb := true
	// A key NOWPayments refuses cannot be selected.
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{Provider: "nowpayments", APIKey: "wrong-key-000",
		IPNSecret: npTestSecret, Sandbox: &sb}, "ops"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("refused key: %v", err)
	}
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{Provider: "nowpayments", APIKey: npTestKey}, "ops"); err == nil {
		t.Fatal("selected without an IPN secret")
	}
	h.selectNowPayments(t)
	v, err := h.svc.ProviderView(ctx)
	if err != nil || !v.Active || !v.APIKeySet || !v.IPNSecretSet || v.IPNCallbackURL != npBase+"/pay/nowpayments/ipn" {
		t.Fatalf("view %+v %v", v, err)
	}
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), npTestKey) || strings.Contains(string(raw), npTestSecret) {
		t.Fatal("the view leaks a credential")
	}
	// A stale version is refused.
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{Provider: cryptopay.ProviderOff, ExpectedVersion: 0}, "ops"); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("stale version: %v", err)
	}
	// Off: crypto payments stop, the credentials stay.
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{Provider: cryptopay.ProviderOff, ExpectedVersion: v.Version}, "ops"); err != nil {
		t.Fatal(err)
	}
	if h.svc.Enabled() || h.svc.CheckoutProvider() != "" || len(h.svc.Packages()) != 0 {
		t.Fatal("still on NOWPayments")
	}
	if v, _ := h.svc.ProviderView(ctx); v.Provider != cryptopay.ProviderOff || v.Active || !v.APIKeySet || !v.IPNSecretSet {
		t.Fatalf("view when off: %+v", v)
	}
	// A legacy "hotwallet" (the removed server wallet) also means off; an
	// unknown provider is refused.
	v, _ = h.svc.ProviderView(ctx)
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{Provider: "hotwallet", ExpectedVersion: v.Version}, "ops"); err != nil || h.svc.Enabled() {
		t.Fatalf("hotwallet: %v", err)
	}
	v, _ = h.svc.ProviderView(ctx)
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{Provider: "coinbase", ExpectedVersion: v.Version}, "ops"); err == nil {
		t.Fatal("unknown provider accepted")
	}
	// The audit copy of a change carries no credential.
	red, _ := json.Marshal(cryptopay.ProviderChange{APIKey: npTestKey, IPNSecret: npTestSecret}.Redacted())
	if strings.Contains(string(red), npTestKey) || strings.Contains(string(red), npTestSecret) || !strings.Contains(string(red), "sha256:") {
		t.Fatalf("redacted: %s", red)
	}
	res, err := h.svc.TestProviderConnection(ctx, "", nil)
	if err != nil || !res.StatusOK || !res.KeyOK || res.Coins != 2 {
		t.Fatalf("test connection: %+v %v", res, err)
	}
}

// A second payment for an invoice already credited (the buyer paid twice)
// is never credited automatically: it is flagged for the operator, who
// credits it once more (exactly once) or resolves it.
func TestNowPaymentsExtraPaymentFlaggedNotCredited(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t)
	_, inv := h.checkout(t)
	h.api.setPayment("5001", npPayment(inv, "finished"))
	p := npPayment(inv, "finished")
	p["payment_id"] = json.Number("5001")
	if err := h.ipn(t, p); err != nil {
		t.Fatal(err)
	}
	if h.balance(t) != 100 {
		t.Fatalf("first payment: balance %d", h.balance(t))
	}

	// The second payment goes through confirming first: the poller keeps
	// polling the credited invoice until that payment is final.
	h.now = h.now.Add(time.Minute)
	p2 := npPayment(inv, "confirming")
	p2["payment_id"] = json.Number("5002")
	p2["pay_currency"] = "eth"
	if err := h.ipn(t, p2); err != nil {
		t.Fatal(err)
	}
	polled, err := h.store.ListProviderInvoicesToPoll(ctx, cryptopay.ProviderNowPayments, h.now.Add(-time.Hour), 10)
	if err != nil || len(polled) != 1 || polled[0].ID != inv.ID {
		t.Fatalf("credited invoice with an unfinished payment not polled: %v %v", polled, err)
	}
	fin := npPayment(inv, "finished")
	fin["pay_currency"] = "eth"
	h.api.setPayment("5002", fin)
	h.now = h.now.Add(2 * time.Minute)
	if _, _, err := h.svc.ReconcileProviderPayment(ctx, inv.ID, "", false); err != nil {
		t.Fatal(err)
	}
	p2["payment_status"] = "finished"
	for i := 0; i < 3; i++ { // repeated IPNs
		if err := h.ipn(t, p2); err != nil {
			t.Fatal(err)
		}
	}
	if got := h.invoice(t, inv.ID); h.balance(t) != 100 || got.Status != domain.CryptoInvoiceCredited || got.CreditTxHash != "5001" ||
		len(h.notify.credited) != 1 {
		t.Fatalf("extra payment auto-credited: balance %d, %+v, %d events", h.balance(t), got, len(h.notify.credited))
	}
	extra, err := h.store.ListOpenExtraProviderPayments(ctx, cryptopay.ProviderNowPayments, 10)
	if err != nil || len(extra) != 1 || extra[0].PaymentID != "5002" || extra[0].Status != "finished" {
		t.Fatalf("extra payment not flagged: %+v %v", extra, err)
	}
	if v, err := h.svc.ProviderView(ctx); err != nil || v.NeedsAttention != 1 {
		t.Fatalf("needs attention = %d (%v)", v.NeedsAttention, err)
	}
	polled, _ = h.store.ListProviderInvoicesToPoll(ctx, cryptopay.ProviderNowPayments, h.now.Add(-time.Hour), 10)
	if len(polled) != 0 {
		t.Fatalf("still polled once every payment is final: %v", polled)
	}

	// The credited payment itself is not an extra one; nor is an unknown id.
	if _, err := h.svc.SettleExtraProviderPayment(ctx, inv.ID, "5001", true, "ops", "", false); err == nil {
		t.Fatal("credited the invoice's own payment again")
	}
	if _, err := h.svc.SettleExtraProviderPayment(ctx, inv.ID, "404", true, "ops", "", false); err == nil {
		t.Fatal("settled an unknown payment")
	}
	// Dry run changes nothing.
	if res, err := h.svc.SettleExtraProviderPayment(ctx, inv.ID, "5002", true, "ops", "", true); err != nil || res.Settled || h.balance(t) != 100 {
		t.Fatalf("dry run: %+v %v balance %d", res, err, h.balance(t))
	}
	// Credit: exactly one more credit, however often it is asked for.
	for i := 0; i < 3; i++ {
		res, err := h.svc.SettleExtraProviderPayment(ctx, inv.ID, "5002", true, "ops", "paid twice", false)
		if err != nil {
			t.Fatal(err)
		}
		if (i == 0) != res.Settled || res.Payment.Resolution != domain.CryptoExtraPaymentCredited || res.Payment.StarsCredited != 100 {
			t.Fatalf("credit #%d: %+v", i, res)
		}
	}
	if err := h.ipn(t, p2); err != nil {
		t.Fatal(err)
	}
	if h.balance(t) != 200 || len(h.notify.credited) != 2 {
		t.Fatalf("after Credit extra: balance %d, %d events", h.balance(t), len(h.notify.credited))
	}
	// Resolving it afterwards changes nothing.
	if res, err := h.svc.SettleExtraProviderPayment(ctx, inv.ID, "5002", false, "ops", "", false); err != nil || res.Settled ||
		res.Payment.Resolution != domain.CryptoExtraPaymentCredited || h.balance(t) != 200 {
		t.Fatalf("resolve after credit: %+v %v", res, err)
	}
	if extra, _ := h.store.ListOpenExtraProviderPayments(ctx, cryptopay.ProviderNowPayments, 10); len(extra) != 0 {
		t.Fatalf("still flagged: %+v", extra)
	}
	if v, _ := h.svc.ProviderView(ctx); v.NeedsAttention != 0 {
		t.Fatalf("needs attention = %d after Credit", v.NeedsAttention)
	}

	// A third, partial payment: Resolve marks it handled without Stars.
	p3 := npPayment(inv, "partially_paid")
	p3["payment_id"] = json.Number("5003")
	h.api.setPayment("5003", npPayment(inv, "partially_paid"))
	if err := h.ipn(t, p3); err != nil {
		t.Fatal(err)
	}
	if extra, _ := h.store.ListOpenExtraProviderPayments(ctx, cryptopay.ProviderNowPayments, 10); len(extra) != 1 || extra[0].PaymentID != "5003" {
		t.Fatalf("partial extra payment not flagged: %+v", extra)
	}
	res, err := h.svc.SettleExtraProviderPayment(ctx, inv.ID, "5003", false, "ops", "refunded by hand", false)
	if err != nil || !res.Settled || res.Credited || res.Payment.Resolution != domain.CryptoExtraPaymentResolved ||
		res.Payment.ResolvedBy != "admin:ops" || res.Payment.Note != "refunded by hand" || h.balance(t) != 200 {
		t.Fatalf("resolve: %+v %v balance %d", res, err, h.balance(t))
	}
	if extra, _ := h.store.ListOpenExtraProviderPayments(ctx, cryptopay.ProviderNowPayments, 10); len(extra) != 0 {
		t.Fatalf("still flagged after Resolve: %+v", extra)
	}
	// A later IPN for a decided payment keeps the decision.
	if err := h.ipn(t, p3); err != nil {
		t.Fatal(err)
	}
	pays, _ := h.svc.ProviderPayments(ctx, inv.ID)
	for _, pp := range pays {
		if pp.PaymentID == "5003" && pp.Resolution != domain.CryptoExtraPaymentResolved {
			t.Fatalf("IPN reset the decision: %+v", pp)
		}
	}
}

func (f *npFake) setMins(mins map[string]string, belowMin bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mins, f.belowMin = mins, belowMin
}

func (f *npFake) failMins(fails map[string]int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.minFail = fails
}

func (f *npFake) setDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

func (f *npFake) minAmountCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.minGets
}

func (f *npFake) setCoins(coins ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.coins = coins
}

func (h *npHarness) lastInvoicePrice(t *testing.T) any {
	t.Helper()
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	if len(h.api.invoices) == 0 {
		t.Fatal("no NOWPayments invoice")
	}
	return h.api.invoices[len(h.api.invoices)-1]["price_amount"]
}

func npStars(pkgs []cryptopay.Package) []int64 {
	out := make([]int64, 0, len(pkgs))
	for _, p := range pkgs {
		out = append(out, p.Stars)
	}
	return out
}

// While NOWPayments takes checkouts, the package list is shaped by its
// minimum payment: the floor is the highest minimum among the popular coins
// enabled and measured, times 1.10, rounded up to the cent (the cheapest
// coin's without any popular one); packages below it are left out, and a
// minimum package at the next package's per-Star price fills the gap. It
// never fails open: before anything is measured (or with nothing measured)
// the floor is the built-in $12.00 or the last one measured, and a coin
// that could not be checked does not cancel it. An invoice NOWPayments
// refuses as too small is a clear error, not a broken checkout.
func TestNowPaymentsMinimumPayment(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPaymentsUnmeasured(t)
	stars := npStars
	// Nothing measured yet: the built-in $12.00 hides 2500 Stars ($11.75)
	// and below; the minimum package at 5000 Stars' price ($23.25):
	// 12.00 / 0.465c = 2580.6 -> 2600 Stars = $12.09.
	if got := h.svc.Packages(); fmt.Sprint(stars(got)) != "[2600 5000 10000 25000 50000 100000 150000]" || got[0] != (cryptopay.Package{Stars: 2600, USDCents: 1209}) {
		t.Fatalf("packages before any check = %+v", got)
	}
	if v, _ := h.svc.ProviderView(ctx); v.MinimumUSD != "$12.00" || v.MinimumCoin != "" || !strings.Contains(v.MinimumRule, "built-in default") ||
		v.MinimumPackage != "2600 Stars = $12.09 (added)" || !strings.Contains(v.Packages[0], "minimum payment $12.00 = built-in default") {
		t.Fatalf("view before any check = %+v", v)
	}
	if _, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 100, FormID: 8}); !errors.Is(err, cryptopay.ErrUnknownPackage) {
		t.Fatalf("checkout below the default floor: %v", err)
	}

	// NOWPayments answering 502 to everything: retried with backoff, then
	// the floor stays the default.
	h.api.setDown(true)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	h.api.setDown(false)
	if fmt.Sprint(h.sleeps) != "[2s 4s]" || len(h.svc.Packages()) != 7 {
		t.Fatalf("all down: waits %v, packages %v", h.sleeps, stars(h.svc.Packages()))
	}

	// A partial check: ETH cannot be priced, BTC sets the floor alone
	// ($12.4871 x 1.10 = $13.74 -> 3000 Stars = $13.95), ETH is named.
	h.api.setMins(map[string]string{"btc": "12.4871"}, false)
	h.now = h.now.Add(16 * time.Minute)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	if got := h.svc.Packages(); got[0] != (cryptopay.Package{Stars: 3000, USDCents: 1395}) || len(got) != 7 {
		t.Fatalf("packages after a partial check = %+v", got)
	}
	if v, _ := h.svc.ProviderView(ctx); v.MinimumUSD != "$13.74" || v.MinimumCoin != "BTC" || !strings.Contains(v.MinimumRule, "not checked this time: ETH") {
		t.Fatalf("view after a partial check = %+v", v)
	}

	// Popular-max floor with the margin, and a gap: only the popular coins
	// are asked (the cheap junk coin and the niche XMR do not count); ETH's
	// $5.00 x 1.10 = $5.50 hides 100..1000 Stars, and the next package
	// (1500 Stars = $7.00) prices the minimum package: 5.50 / (7.00/1500) =
	// 1178.6 -> 1200 Stars = $5.60. The partial check is retried after
	// npMinRetry; the complete one replaces it.
	h.api.setCoins("btc", "eth", "quack", "xmr")
	h.api.setMins(map[string]string{"btc": "4.80", "eth": "5.00", "quack": "1.00", "xmr": "13.70"}, false)
	calls0 := h.api.minAmountCalls()
	h.now = h.now.Add(16 * time.Minute)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	if n := h.api.minAmountCalls() - calls0; n != 2 {
		t.Fatalf("min-amount calls = %d, want 2 (the popular coins only)", n)
	}
	got := h.svc.Packages()
	if fmt.Sprint(stars(got)) != "[1200 1500 2500 5000 10000 25000 50000 100000 150000]" || got[0] != (cryptopay.Package{Stars: 1200, USDCents: 560}) {
		t.Fatalf("packages with a minimum package = %+v", got)
	}
	v, err := h.svc.ProviderView(ctx)
	if err != nil || v.MinimumUSD != "$5.50" || v.MinimumCoin != "ETH" || v.MinimumCoinUSD != "$5.00" || v.MinimumMargin != "1.10" ||
		!strings.Contains(v.MinimumRule, "popular") || v.MinimumPackage != "1200 Stars = $5.60 (added)" ||
		!strings.Contains(v.Packages[0], "minimum payment $5.50") || !strings.Contains(v.Packages[1], "1200 Stars = $5.60 (added") ||
		!strings.Contains(v.Packages[2], "100 Stars = $0.51 (not offered") || !strings.Contains(v.Packages[9], "1500 Stars = $7.00") || strings.Contains(v.Packages[9], "not offered") {
		t.Fatalf("view = %+v, %v", v, err)
	}
	// The minimum package is a real package: a checkout and its NOWPayments
	// invoice at its price. A hidden package cannot be bought.
	if _, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 100, FormID: 9}); !errors.Is(err, cryptopay.ErrUnknownPackage) {
		t.Fatalf("checkout of a hidden package: %v", err)
	}
	token, c, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 1200, FormID: 10})
	if err != nil || c.USDCents != 560 {
		t.Fatalf("checkout of the minimum package: %+v, %v", c, err)
	}
	inv, err := h.svc.CheckoutInvoice(ctx, token, cryptopay.CheckoutCoinNowPayments)
	if err != nil || inv.Stars != 1200 || inv.USDCents != 560 || h.lastInvoicePrice(t) != 5.6 {
		t.Fatalf("invoice of the minimum package: %+v, %v, price %v", inv, err, h.lastInvoicePrice(t))
	}
	// Measured again only after npMinRefresh.
	calls := h.api.minAmountCalls()
	h.now = h.now.Add(time.Hour)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	if h.api.minAmountCalls() != calls {
		t.Fatal("measured again before the refresh interval")
	}
	// A form issued for the minimum package just before the floor changes.
	pending, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 1200, FormID: 11})
	if err != nil {
		t.Fatal(err)
	}

	// A minimum package colliding with a standard one: USDTERC20's $10.53
	// x 1.10 = $11.59 -> 2466 Stars -> 2500, which is the 2500 Stars =
	// $11.75 package already: nothing is added.
	h.api.setCoins("usdterc20", "btc", "quack")
	h.api.setMins(map[string]string{"usdterc20": "10.53", "btc": "10.33", "quack": "7.58"}, false)
	cryptopay.ForceNowPaymentsMinimum(ctx, h.svc)
	if got := stars(h.svc.Packages()); fmt.Sprint(got) != "[2500 5000 10000 25000 50000 100000 150000]" {
		t.Fatalf("packages without a minimum package = %v", got)
	}
	if v, _ := h.svc.ProviderView(ctx); v.MinimumUSD != "$11.59" || v.MinimumCoin != "USDTERC20" || v.MinimumPackage != "2500 Stars = $11.75 (standard)" {
		t.Fatalf("view = %+v", v)
	}
	// The form issued for the old minimum package fails cleanly: its
	// package is gone, nothing is charged at another price; a new form for
	// it is refused too.
	if _, err := h.svc.CheckoutInvoice(ctx, pending, cryptopay.CheckoutCoinNowPayments); !errors.Is(err, cryptopay.ErrCheckoutPackageGone) {
		t.Fatalf("checkout of a package no longer offered: %v", err)
	}
	if _, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 1200, FormID: 13}); !errors.Is(err, cryptopay.ErrUnknownPackage) {
		t.Fatalf("new checkout of a package no longer offered: %v", err)
	}

	// No popular coin measured: the cheapest coin's minimum, with the
	// margin: QUACK $7.58 x 1.10 = $8.34 -> 1775 -> 1800 Stars at 2500
	// Stars' price = $8.46.
	h.api.setCoins("quack", "xmr")
	h.api.setMins(map[string]string{"quack": "7.58", "xmr": "13.70"}, false)
	h.now = h.now.Add(6 * time.Hour)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	if got := h.svc.Packages(); len(got) != 8 || got[0] != (cryptopay.Package{Stars: 1800, USDCents: 846}) {
		t.Fatalf("packages by the cheapest coin = %+v", got)
	}
	if v, _ := h.svc.ProviderView(ctx); v.MinimumUSD != "$8.34" || v.MinimumCoin != "QUACK" || !strings.Contains(v.MinimumRule, "cheapest") {
		t.Fatalf("view = %+v", v)
	}

	// A non-popular coin failing does not cancel the floor.
	h.api.setMins(map[string]string{"quack": "7.58"}, false)
	calls = h.api.minAmountCalls()
	h.now = h.now.Add(6 * time.Hour)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	if h.api.minAmountCalls() == calls || len(h.svc.Packages()) != 8 {
		t.Fatalf("after a partial refresh: calls=%d packages=%d", h.api.minAmountCalls(), len(h.svc.Packages()))
	}
	// Nothing measured at all: the last floor stays, marked as such.
	h.api.setDown(true)
	h.now = h.now.Add(16 * time.Minute)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	h.api.setDown(false)
	if got := h.svc.Packages(); len(got) != 8 || got[0] != (cryptopay.Package{Stars: 1800, USDCents: 846}) {
		t.Fatalf("packages after a check that measured nothing = %+v", got)
	}
	if v, _ := h.svc.ProviderView(ctx); v.MinimumUSD != "$8.34" || !strings.Contains(v.MinimumRule, "the latest check measured nothing") {
		t.Fatalf("view after a check that measured nothing = %+v", v)
	}

	// NOWPayments refusing the invoice as too small: a clear error.
	h.api.setMins(map[string]string{"quack": "7.58", "xmr": "13.70"}, true)
	token, _, err = h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 2500, FormID: 12})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.CheckoutInvoice(ctx, token, cryptopay.CheckoutCoinNowPayments); !errors.Is(err, cryptopay.ErrBelowProviderMinimum) {
		t.Fatalf("below-minimum invoice: %v", err)
	}
}

// The minimum calls are spaced, a 5xx is retried with backoff, and a popular
// coin that still could not be checked counts with its last minimum until a
// complete check (after npMinRetry) replaces it.
func TestNowPaymentsMinimumRetriesAndPartialChecks(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPaymentsUnmeasured(t)
	h.api.setCoins("btc", "eth", "usdttrc20", "xmr")
	h.api.setMins(map[string]string{"btc": "9.00", "eth": "10.00", "usdttrc20": "9.43", "xmr": "13.70"}, false)
	h.api.failMins(map[string]int{"btc": 2})
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	// coins list, btc 502 (wait 2s) 502 (wait 4s) ok, eth, usdttrc20; XMR
	// is not asked.
	if n := h.api.minAmountCalls(); n != 5 {
		t.Fatalf("min-amount calls = %d", n)
	}
	if fmt.Sprint(h.sleeps) != "[250ms 2s 4s 250ms 250ms]" {
		t.Fatalf("waits = %v", h.sleeps)
	}
	// $10.00 x 1.10 = $11.00 hides 1500 Stars; 2500 Stars' price makes
	// 2350 Stars = $11.05.
	if got := h.svc.Packages(); got[0] != (cryptopay.Package{Stars: 2350, USDCents: 1105}) {
		t.Fatalf("packages = %+v", got)
	}
	v, _ := h.svc.ProviderView(ctx)
	if v.MinimumUSD != "$11.00" || v.MinimumCoin != "ETH" || strings.Contains(v.MinimumRule, "not checked") {
		t.Fatalf("view = %+v", v)
	}

	// ETH keeps failing: it counts with its last minimum ($10.00), named.
	h.api.failMins(map[string]int{"eth": 3})
	h.now = h.now.Add(6*time.Hour + time.Minute)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	v, _ = h.svc.ProviderView(ctx)
	if v.MinimumUSD != "$11.00" || v.MinimumCoin != "ETH" || !strings.Contains(v.MinimumRule, "not checked this time: ETH") {
		t.Fatalf("view after a partial check = %+v", v)
	}
	// Checked again after npMinRetry, completely: it replaces the partial one.
	h.api.setMins(map[string]string{"btc": "9.00", "eth": "9.50", "usdttrc20": "9.43"}, false)
	calls := h.api.minAmountCalls()
	h.now = h.now.Add(16 * time.Minute)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	v, _ = h.svc.ProviderView(ctx)
	if h.api.minAmountCalls() != calls+3 || v.MinimumUSD != "$10.45" || v.MinimumCoin != "ETH" || strings.Contains(v.MinimumRule, "not checked") {
		t.Fatalf("view after the complete check = %+v (calls %d)", v, h.api.minAmountCalls()-calls)
	}
}
