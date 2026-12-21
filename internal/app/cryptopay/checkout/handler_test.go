package checkout

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/nowpayments"
	"telesrv/internal/domain"
)

const testToken = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" // 43 chars, 32 zero bytes

type fakeService struct {
	checkout domain.CryptoCheckout
	invoices []domain.CryptoInvoice
	created  []string
	checks   int
	provider string // "" = crypto payments off
	// methods overrides the methods on offer (nil = NOWPayments alone when
	// provider is set).
	methods []cryptopay.CheckoutMethod
	ipnBody []byte
	ipnSig  string
	ipnErr  error
}

func (f *fakeService) Checkout(_ context.Context, token string) (domain.CryptoCheckout, error) {
	if token != testToken {
		return domain.CryptoCheckout{}, domain.ErrCryptoCheckoutNotFound
	}
	return f.checkout, nil
}
func (f *fakeService) CheckoutInvoices(context.Context, domain.CryptoCheckout) ([]domain.CryptoInvoice, error) {
	return f.invoices, nil
}
func (f *fakeService) CheckoutInvoice(_ context.Context, token, coin string) (domain.CryptoInvoice, error) {
	if f.provider == "" {
		return domain.CryptoInvoice{}, cryptopay.ErrDisabled
	}
	if coin != cryptopay.CheckoutCoinNowPayments {
		return domain.CryptoInvoice{}, cryptopay.ErrUnknownCoin
	}
	f.created = append(f.created, coin)
	inv := domain.CryptoInvoice{ID: 7, Provider: "nowpayments", ProviderURL: "https://nowpayments.example/payment/?iid=1",
		Chain: "nowpayments", Asset: "USD", Address: "nowpayments:1", Stars: 100, USDCents: 199,
		Status: domain.CryptoInvoicePending, ExpiresAt: time.Now().Add(time.Hour)}
	f.invoices = append(f.invoices, inv)
	return inv, nil
}
func (f *fakeService) CheckoutCheckNow(context.Context, string) (domain.CryptoInvoice, error) {
	f.checks++
	if len(f.invoices) == 0 {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	f.invoices[0].Status = domain.CryptoInvoiceCredited
	f.invoices[0].StarsCredited = 100
	return f.invoices[0], nil
}
func (f *fakeService) CheckoutProvider() string { return f.provider }
func (f *fakeService) CheckoutMethods() []cryptopay.CheckoutMethod {
	if f.methods != nil {
		return f.methods
	}
	if f.provider == "" {
		return nil
	}
	return []cryptopay.CheckoutMethod{{ID: f.provider, Title: "Crypto", Hint: "BTC, ETH, USDT and many more coins",
		Kind: cryptopay.ProviderKindCrypto, Provider: "NOWPayments"}}
}
func (f *fakeService) HandleNowPaymentsIPN(_ context.Context, body []byte, sig string) error {
	f.ipnBody, f.ipnSig = body, sig
	return f.ipnErr
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// The full page: crypto payments off (it says so), then a NOWPayments
// invoice opened from the page itself.
func TestCheckoutPageFlow(t *testing.T) {
	svc := &fakeService{checkout: domain.CryptoCheckout{ID: "x", UserID: 5, Stars: 100, USDCents: 199}}
	h := NewHandler(Config{Service: svc, FrameAncestors: []string{"https://web.example.test"}})

	page := do(t, h, http.MethodGet, "/pay/"+testToken, "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "/pay/static/checkout.js?v=") ||
		!strings.Contains(page.Body.String(), "Payments are not available") || strings.Contains(page.Body.String(), "NOWPayments") {
		t.Fatalf("page: %d %s", page.Code, page.Body.String())
	}
	csp := page.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'self' https://web.example.test") || strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("csp: %q", csp)
	}
	if page.Header().Get("X-Frame-Options") != "" || page.Header().Get("Cache-Control") != "no-store" ||
		page.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("headers: %v", page.Header())
	}

	var st State
	res := do(t, h, http.MethodGet, "/pay/"+testToken+"/state", "")
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &st) != nil {
		t.Fatalf("state: %d %s", res.Code, res.Body.String())
	}
	if st.Stars != 100 || st.USD != "$1.99" || st.Invoice != nil || st.Paid || st.Provider != "" {
		t.Fatalf("state: %+v", st)
	}
	// Off: no invoice can be made.
	if res := do(t, h, http.MethodPost, "/pay/"+testToken+"/invoice", `{"coin":"nowpayments"}`); res.Code != http.StatusServiceUnavailable ||
		!strings.Contains(res.Body.String(), "DISABLED") {
		t.Fatalf("invoice while off: %d %s", res.Code, res.Body.String())
	}

	svc.provider = cryptopay.ProviderNowPayments
	if res := do(t, h, http.MethodPost, "/pay/"+testToken+"/invoice", `{"coin":"sepolia:ETH"}`); res.Code != http.StatusBadRequest {
		t.Fatalf("unknown coin: %d", res.Code)
	}
	if res := do(t, h, http.MethodPost, "/pay/"+testToken+"/invoice", `{"coin":"nowpayments","x":1}`); res.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", res.Code)
	}
	res = do(t, h, http.MethodPost, "/pay/"+testToken+"/invoice", `{"coin":"nowpayments"}`)
	st = State{}
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &st) != nil || st.Invoice == nil {
		t.Fatalf("invoice: %d %s", res.Code, res.Body.String())
	}
	if inv := st.Invoice; inv.Amount != "$1.99" || inv.PayURL != "https://nowpayments.example/payment/?iid=1" || inv.Status != "pending" || st.Paid ||
		st.Provider != "nowpayments" {
		t.Fatalf("invoice view: %+v", inv)
	}

	res = do(t, h, http.MethodPost, "/pay/"+testToken+"/check", "")
	st = State{}
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &st) != nil || !st.Paid || svc.checks != 1 {
		t.Fatalf("check: %d %s", res.Code, res.Body.String())
	}
}

func TestCheckoutRejectsBadTokensAndMethods(t *testing.T) {
	h := NewHandler(Config{Service: &fakeService{}})
	other := strings.Repeat("B", 43)
	for _, tc := range []struct {
		method, path string
		code         int
	}{
		{http.MethodGet, "/pay/short", http.StatusNotFound},
		{http.MethodGet, "/pay/" + strings.Repeat("*", 43), http.StatusNotFound},
		{http.MethodGet, "/pay/" + other + "/state", http.StatusNotFound},
		{http.MethodPost, "/pay/" + testToken, http.StatusMethodNotAllowed},
		{http.MethodGet, "/pay/" + testToken + "/invoice", http.StatusMethodNotAllowed},
		{http.MethodGet, "/pay/" + testToken + "/nope", http.StatusNotFound},
		{http.MethodGet, "/pay/static/nope.js", http.StatusNotFound},
		{http.MethodGet, "/pay/static/checkout.css", http.StatusOK},
	} {
		if res := do(t, h, tc.method, tc.path, ""); res.Code != tc.code {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, res.Code, tc.code)
		}
	}
	// A token that is not stored is "expired", with a message for the page.
	res := do(t, h, http.MethodGet, "/pay/"+other+"/state", "")
	if !strings.Contains(res.Body.String(), "CHECKOUT_NOT_FOUND") || res.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("not found body: %s", res.Body.String())
	}
}

// fakeProviderService is a Service whose checkouts go to NOWPayments.
type fakeProviderService struct {
	fakeService
}

func newFakeProviderService() *fakeProviderService {
	return &fakeProviderService{fakeService: fakeService{checkout: domain.CryptoCheckout{ID: "x", UserID: 5, Stars: 100, USDCents: 199},
		provider: cryptopay.ProviderNowPayments}}
}

func TestNowPaymentsIPNRoute(t *testing.T) {
	svc := newFakeProviderService()
	h := NewHandler(Config{Service: svc})
	r := httptest.NewRequest(http.MethodPost, "/pay/nowpayments/ipn", strings.NewReader(`{"payment_id":1}`))
	r.Header.Set("x-nowpayments-sig", "abc")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || string(svc.ipnBody) != `{"payment_id":1}` || svc.ipnSig != "abc" {
		t.Fatalf("status=%d body=%q sig=%q", w.Code, svc.ipnBody, svc.ipnSig)
	}
	svc.ipnErr = nowpayments.ErrBadSignature
	if w := do(t, h, http.MethodPost, "/pay/nowpayments/ipn", `{}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d", w.Code)
	}
	svc.ipnErr = cryptopay.ErrIPNNotConfigured
	if w := do(t, h, http.MethodPost, "/pay/nowpayments/ipn", `{}`); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("not configured: %d", w.Code)
	}
	if w := do(t, h, http.MethodGet, "/pay/nowpayments/ipn", ""); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", w.Code)
	}
	svc.ipnErr = nil
	if w := do(t, h, http.MethodPost, "/pay/nowpayments/ipn", strings.Repeat("x", maxIPNBody+1)); w.Code != http.StatusBadRequest {
		t.Fatalf("oversized: %d", w.Code)
	}
	// No service: no IPN endpoint.
	if w := do(t, NewHandler(Config{}), http.MethodPost, "/pay/nowpayments/ipn", `{}`); w.Code != http.StatusNotFound {
		t.Fatalf("no service: %d", w.Code)
	}
	// State says where the checkout is paid.
	w = do(t, h, http.MethodGet, "/pay/"+testToken+"/state", "")
	var st State
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || st.Provider != "nowpayments" {
		t.Fatalf("state %s: %+v %v", w.Body.String(), st, err)
	}
	// A provider invoice shows its hosted page.
	svc.invoices = []domain.CryptoInvoice{{ID: 9, Provider: "nowpayments", ProviderURL: "https://nowpayments.example/payment/?iid=1",
		ProviderSandbox: true, Chain: "nowpayments", Asset: "USD", Address: "nowpayments:1", Stars: 100, USDCents: 199,
		Status: domain.CryptoInvoicePending, ExpiresAt: time.Now().Add(time.Hour)}}
	w = do(t, h, http.MethodGet, "/pay/"+testToken+"/state", "")
	st = State{}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || st.Invoice == nil || st.Invoice.PayURL != svc.invoices[0].ProviderURL ||
		st.Invoice.Amount != "$1.99" || !st.Invoice.Testnet {
		t.Fatalf("provider invoice state %s", w.Body.String())
	}
}

// With NOWPayments the app's form page only hands the credentials over (no
// UI); NOWPayments returns to the done page, which tells the app.
func TestNowPaymentsHandoffAndDonePages(t *testing.T) {
	svc := newFakeProviderService()
	h := NewHandler(Config{Service: svc, FrameAncestors: []string{"https://web.example.test"}})
	page := do(t, h, http.MethodGet, "/pay/"+testToken, "")
	body := page.Body.String()
	if page.Code != http.StatusOK || !strings.Contains(body, "/pay/static/handoff.js?v=") || strings.Contains(body, "checkout.js") ||
		strings.Contains(body, "Continue to payment") {
		t.Fatalf("hand-off page: %d %s", page.Code, body)
	}
	if csp := page.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'self' https://web.example.test") {
		t.Fatalf("hand-off csp: %q", csp)
	}
	js := do(t, h, http.MethodGet, "/pay/static/handoff.js", "")
	if js.Code != http.StatusOK || !strings.Contains(js.Body.String(), "payment_form_submit") || !strings.Contains(js.Body.String(), "owpengram_crypto") {
		t.Fatalf("handoff.js: %d", js.Code)
	}
	done := do(t, h, http.MethodGet, "/pay/"+testToken+"/done", "")
	if done.Code != http.StatusOK || !strings.Contains(done.Body.String(), "/pay/static/done.js?v=") ||
		!strings.Contains(done.Body.String(), `data-bot="premiumbot"`) {
		t.Fatalf("done page: %d %s", done.Code, done.Body.String())
	}
	djs := do(t, h, http.MethodGet, "/pay/static/done.js", "")
	if djs.Code != http.StatusOK || !strings.Contains(djs.Body.String(), "web_app_open_tg_link") || !strings.Contains(djs.Body.String(), "https://t.me/") {
		t.Fatalf("done.js: %d", djs.Code)
	}
	if w := do(t, h, http.MethodPost, "/pay/"+testToken+"/done", ""); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST done: %d", w.Code)
	}
	// An unpaid invoice of the removed server wallet is left aside: the
	// hand-off page, and the state does not show it.
	svc.invoices = []domain.CryptoInvoice{{ID: 3, Chain: "sepolia", Asset: "ETH", Address: "0x00000000000000000000000000000000000000aa",
		AmountRaw: "1", Status: domain.CryptoInvoicePending, ExpiresAt: time.Now().Add(time.Hour)}}
	if p := do(t, h, http.MethodGet, "/pay/"+testToken, ""); !strings.Contains(p.Body.String(), "handoff.js") {
		t.Fatalf("unpaid wallet invoice: %s", p.Body.String())
	}
	var st State
	if w := do(t, h, http.MethodGet, "/pay/"+testToken+"/state", ""); json.Unmarshal(w.Body.Bytes(), &st) != nil || st.Invoice != nil {
		t.Fatalf("state with an unpaid wallet invoice: %s", w.Body.String())
	}
	// A credited one keeps the full page (its paid state, with its
	// transaction).
	svc.invoices[0].Status = domain.CryptoInvoiceCredited
	svc.invoices[0].StarsCredited = 100
	svc.invoices[0].CreditTxHash = "0xabc"
	svc.invoices[0].TxURLTemplate = "https://sepolia.etherscan.io/tx/{tx}"
	if p := do(t, h, http.MethodGet, "/pay/"+testToken, ""); !strings.Contains(p.Body.String(), "checkout.js") {
		t.Fatalf("credited wallet invoice: %s", p.Body.String())
	}
	st = State{}
	if w := do(t, h, http.MethodGet, "/pay/"+testToken+"/state", ""); json.Unmarshal(w.Body.Bytes(), &st) != nil || !st.Paid || st.Invoice == nil ||
		st.Invoice.TxURL != "https://sepolia.etherscan.io/tx/0xabc" {
		t.Fatalf("state with a credited wallet invoice: %s", w.Body.String())
	}
	// Crypto payments off: the full page (it says so).
	svc.provider = ""
	if p := do(t, h, http.MethodGet, "/pay/"+testToken, ""); !strings.Contains(p.Body.String(), "checkout.js") {
		t.Fatalf("off: %s", p.Body.String())
	}
}

// fakeReturnService also takes NOWPayments' return-URL payment id.
type fakeReturnService struct {
	fakeProviderService
	returns chan string
}

func (f *fakeReturnService) CheckoutProviderReturn(_ context.Context, token, paymentID string) (domain.CryptoInvoice, error) {
	f.returns <- token + " " + paymentID
	return domain.CryptoInvoice{}, nil
}

// NOWPayments' return URL carries the payment id (NP_id): the done page
// load and the page's check hand it to the receiver, which checks it with
// the API.
func TestNowPaymentsReturnURLPaymentID(t *testing.T) {
	svc := &fakeReturnService{fakeProviderService: *newFakeProviderService(), returns: make(chan string, 8)}
	h := NewHandler(Config{Service: svc})
	next := func(what string) string {
		t.Helper()
		select {
		case got := <-svc.returns:
			return got
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the payment id was not handed over", what)
			return ""
		}
	}
	if w := do(t, h, http.MethodGet, "/pay/"+testToken+"/done?NP_id=4420245229", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "done.js") {
		t.Fatalf("done page: %d", w.Code)
	}
	if got := next("done page"); got != testToken+" 4420245229" {
		t.Fatalf("done page handed %q", got)
	}
	if w := do(t, h, http.MethodGet, "/pay/"+testToken+"?NP_id=77", ""); w.Code != http.StatusOK {
		t.Fatalf("hand-off page: %d", w.Code)
	}
	if got := next("hand-off page"); got != testToken+" 77" {
		t.Fatalf("hand-off page handed %q", got)
	}
	// The check is synchronous: handed over before the state is answered.
	if w := do(t, h, http.MethodPost, "/pay/"+testToken+"/check?NP_id=4420245229", ""); w.Code != http.StatusOK {
		t.Fatalf("check: %d %s", w.Code, w.Body.String())
	}
	select {
	case got := <-svc.returns:
		if got != testToken+" 4420245229" {
			t.Fatalf("check handed %q", got)
		}
	default:
		t.Fatal("check: the payment id was not handed over before the answer")
	}
	// Without NP_id nothing is handed over.
	do(t, h, http.MethodGet, "/pay/"+testToken+"/done", "")
	do(t, h, http.MethodPost, "/pay/"+testToken+"/check", "")
	select {
	case got := <-svc.returns:
		t.Fatalf("handed %q without NP_id", got)
	case <-time.After(200 * time.Millisecond):
	}
	djs := do(t, h, http.MethodGet, "/pay/static/done.js", "")
	if !strings.Contains(djs.Body.String(), "NP_id") {
		t.Fatal("done.js does not forward NP_id")
	}
}

// The hand-off page: one way to pay hands the credentials over at once
// (data-method, nothing to choose); several show "Choose how to pay" with
// the purchase, each method's provider named only as "Processed by"; none
// is the full page saying payments are not available.
func TestHandoffChooseHowToPay(t *testing.T) {
	svc := newFakeProviderService()
	svc.checkout = domain.CryptoCheckout{ID: "x", UserID: 5, Stars: 2500, USDCents: 1175}
	h := NewHandler(Config{Service: svc})

	one := do(t, h, http.MethodGet, "/pay/"+testToken, "").Body.String()
	if !strings.Contains(one, `data-method="nowpayments"`) || !strings.Contains(one, `data-title="Crypto"`) ||
		strings.Contains(one, "Choose how to pay</h2>") || !strings.Contains(one, "handoff.js") {
		t.Fatalf("one method: %s", one)
	}

	svc.methods = []cryptopay.CheckoutMethod{
		{ID: "cardco", Title: "Card", Hint: "Visa, Mastercard", Kind: cryptopay.ProviderKindCard, Provider: "CardCo"},
		{ID: "nowpayments", Title: "Crypto", Hint: "BTC, ETH and more", Kind: cryptopay.ProviderKindCrypto, Provider: "NOWPayments", TestMode: true},
	}
	two := do(t, h, http.MethodGet, "/pay/"+testToken, "").Body.String()
	for _, want := range []string{"Choose how to pay</h2>", "<h1>2,500 ", "$11.75", `data-method="cardco"`, `data-method="nowpayments"`,
		`data-title="Crypto (test)"`, "Processed by CardCo", "Processed by NOWPayments", "handoff.js"} {
		if !strings.Contains(two, want) {
			t.Fatalf("two methods lack %q: %s", want, two)
		}
	}
	if strings.Index(two, "cardco") > strings.Index(two, `data-method="nowpayments"`) {
		t.Fatal("methods not in the server's order")
	}
	var st State
	if w := do(t, h, http.MethodGet, "/pay/"+testToken+"/state", ""); json.Unmarshal(w.Body.Bytes(), &st) != nil || len(st.Methods) != 2 ||
		st.Methods[0].ID != "cardco" {
		t.Fatalf("state methods: %s", w.Body.String())
	}

	svc.methods, svc.provider = []cryptopay.CheckoutMethod{}, ""
	none := do(t, h, http.MethodGet, "/pay/"+testToken, "").Body.String()
	if !strings.Contains(none, "checkout.js") || !strings.Contains(none, "Payments are not available") || strings.Contains(none, `data-method=`) {
		t.Fatalf("no method: %s", none)
	}
	if w := do(t, h, http.MethodPost, "/pay/"+testToken+"/invoice", `{"coin":"nowpayments"}`); w.Code != http.StatusServiceUnavailable ||
		!strings.Contains(w.Body.String(), "not available on this server") {
		t.Fatalf("invoice with no method: %d %s", w.Code, w.Body.String())
	}
}
