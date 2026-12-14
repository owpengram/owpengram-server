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

// fakeSealer stands in for the server wallet's sealing (hotwallet.Manager).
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
		_, _ = io.WriteString(w, `{"currencies":["btc","eth"]}`)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/min-amount":
		f.minGets++
		coin := r.URL.Query().Get("currency_from")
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
	var err error
	h.svc, err = cryptopay.NewService(cryptopay.Settings{}, h.store, nil,
		cryptopay.WithClock(func() time.Time { return h.now }), cryptopay.WithNowPaymentsAPI(h.api.srv.URL, h.api.srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	h.svc.SetNotifier(h.notify)
	if sealer != nil {
		h.svc.SetSecretSealer(sealer)
	}
	h.svc.SetCheckoutBaseURL(npBase)
	_ = h.svc.LoadOverride(context.Background())
	return h
}

func (h *npHarness) selectNowPayments(t *testing.T) {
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
	if !h.svc.Enabled() || h.svc.CheckoutProvider() != "nowpayments" || !h.svc.Testnet() || len(h.svc.Coins()) != 0 {
		t.Fatalf("enabled=%v provider=%q testnet=%v coins=%d", h.svc.Enabled(), h.svc.CheckoutProvider(), h.svc.Testnet(), len(h.svc.Coins()))
	}
	if len(h.svc.Packages()) == 0 || !strings.Contains(h.svc.CoinsLabel(), "NOWPayments") {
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
	// Stored by a server whose wallet key was lost since.
	if _, err := st.SaveProviderSettings(ctx, domain.CryptoPayProviderSettings{Provider: "nowpayments",
		NowPaymentsAPIKeySealed: []byte("garbage"), NowPaymentsIPNSecretSealed: []byte("garbage"), NowPaymentsKeyCheck: "other"}, 0); err != nil {
		t.Fatal(err)
	}
	for name, sealer := range map[string]cryptopay.SecretSealer{"no wallet key": nil, "wrong wallet key": fakeSealer{broken: true}, "garbage": fakeSealer{}} {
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
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{Provider: "hotwallet", ExpectedVersion: 0}, "ops"); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("stale version: %v", err)
	}
	// Back to the server wallet: off (it is not enabled here).
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{Provider: "hotwallet", ExpectedVersion: v.Version}, "ops"); err != nil {
		t.Fatal(err)
	}
	if h.svc.Enabled() || h.svc.CheckoutProvider() != "" {
		t.Fatal("still on NOWPayments")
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

func (f *npFake) minAmountCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.minGets
}

// While NOWPayments takes checkouts, the packages below its smallest
// minimum payment (over every coin enabled on the account) are not offered
// anywhere; until every coin has an answer nothing is hidden; and an invoice
// NOWPayments refuses as too small is a clear error, not a broken checkout.
func TestNowPaymentsMinimumPayment(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t)
	if got := h.svc.Packages(); len(got) != 15 || got[0].USDCents != 51 {
		t.Fatalf("packages before any check = %+v", got)
	}

	// eth cannot be priced: it may be the cheapest coin, so nothing is hidden.
	h.api.setMins(map[string]string{"btc": "12.4871"}, false)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	if got := h.svc.Packages(); len(got) != 15 {
		t.Fatalf("packages after an incomplete check = %d", len(got))
	}
	if v, _ := h.svc.ProviderView(ctx); v.MinimumUSD != "" {
		t.Fatalf("minimum after an incomplete check = %q", v.MinimumUSD)
	}

	// Retried after npMinRetry; every coin priced: the floor is eth's
	// $2.1834, rounded up to $2.19.
	h.api.setMins(map[string]string{"btc": "12.4871", "eth": "2.1834"}, false)
	h.now = h.now.Add(16 * time.Minute)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	got := h.svc.Packages()
	if len(got) != 11 || got[0] != (cryptopay.Package{Stars: 500, USDCents: 237}) {
		t.Fatalf("packages above the minimum = %+v", got)
	}
	v, err := h.svc.ProviderView(ctx)
	if err != nil || v.MinimumUSD != "$2.19" || v.MinimumCoin != "ETH" || len(v.Packages) != 15 ||
		!strings.Contains(v.Packages[0], "not offered") || strings.Contains(v.Packages[4], "not offered") {
		t.Fatalf("view = %+v, %v", v, err)
	}
	// A hidden package cannot be bought either.
	if _, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 100, FormID: 9}); !errors.Is(err, cryptopay.ErrUnknownPackage) {
		t.Fatalf("checkout of a hidden package: %v", err)
	}
	// Measured again only after npMinRefresh.
	calls := h.api.minAmountCalls()
	h.now = h.now.Add(time.Hour)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	if h.api.minAmountCalls() != calls {
		t.Fatal("measured again before the refresh interval")
	}
	// A failed refresh keeps the last complete measurement.
	h.api.setMins(map[string]string{"btc": "12.4871"}, false)
	h.now = h.now.Add(6 * time.Hour)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h.svc)
	if h.api.minAmountCalls() == calls || len(h.svc.Packages()) != 11 {
		t.Fatalf("after a failed refresh: calls=%d packages=%d", h.api.minAmountCalls(), len(h.svc.Packages()))
	}

	// NOWPayments refusing the invoice as too small: a clear error.
	h.api.setMins(map[string]string{"btc": "12.4871", "eth": "2.1834"}, true)
	token, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 500, FormID: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.CheckoutInvoice(ctx, token, cryptopay.CheckoutCoinNowPayments); !errors.Is(err, cryptopay.ErrBelowProviderMinimum) {
		t.Fatalf("below-minimum invoice: %v", err)
	}
}
