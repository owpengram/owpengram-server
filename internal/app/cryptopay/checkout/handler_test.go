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
	"telesrv/internal/app/cryptopay/hdkey"
	"telesrv/internal/domain"
)

const testToken = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" // 43 chars, 32 zero bytes

type fakeService struct {
	checkout domain.CryptoCheckout
	invoices []domain.CryptoInvoice
	created  []string
	checks   int
}

func (f *fakeService) Enabled() bool { return true }
func (f *fakeService) Coins() []cryptopay.Coin {
	return []cryptopay.Coin{{Asset: cryptopay.Asset{Chain: "sepolia", Symbol: "ETH", Decimals: 18},
		Chain: cryptopay.ChainConfig{Key: "sepolia", Name: "Sepolia", Testnet: true}}}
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
	if coin != "sepolia:ETH" {
		return domain.CryptoInvoice{}, cryptopay.ErrUnknownCoin
	}
	f.created = append(f.created, coin)
	inv := domain.CryptoInvoice{ID: 7, Chain: "sepolia", Asset: "ETH", Decimals: 18, Address: "0x00000000000000000000000000000000000000aa",
		Stars: 100, USDCents: 199, AmountRaw: "663333333333334", ReceivedRaw: "0", Confirmations: 3,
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
func (f *fakeService) View(_ context.Context, inv domain.CryptoInvoice) (cryptopay.InvoiceView, error) {
	return cryptopay.InvoiceView{Invoice: inv, ChainName: "Sepolia", Testnet: true, Received: "0",
		PaymentURI: "ethereum:" + inv.Address + "@11155111?value=663333333333334", Required: inv.Confirmations}, nil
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

func TestCheckoutPageFlow(t *testing.T) {
	svc := &fakeService{checkout: domain.CryptoCheckout{ID: "x", UserID: 5, Stars: 100, USDCents: 199}}
	h := NewHandler(Config{Service: svc, FrameAncestors: []string{"https://web.example.test"}})

	page := do(t, h, http.MethodGet, "/pay/"+testToken, "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "/pay/static/checkout.js?v=") {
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
	if st.Stars != 100 || st.USD != "$1.99" || st.Invoice != nil || st.Paid || len(st.Coins) != 1 || st.Coins[0].Key != "sepolia:ETH" {
		t.Fatalf("state: %+v", st)
	}

	if res := do(t, h, http.MethodPost, "/pay/"+testToken+"/invoice", `{"coin":"tron:TRX"}`); res.Code != http.StatusBadRequest {
		t.Fatalf("unknown coin: %d", res.Code)
	}
	if res := do(t, h, http.MethodPost, "/pay/"+testToken+"/invoice", `{"coin":"sepolia:ETH","x":1}`); res.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", res.Code)
	}
	res = do(t, h, http.MethodPost, "/pay/"+testToken+"/invoice", `{"coin":"sepolia:ETH"}`)
	st = State{}
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &st) != nil || st.Invoice == nil {
		t.Fatalf("invoice: %d %s", res.Code, res.Body.String())
	}
	inv := st.Invoice
	if inv.Amount != "0.000663333333333334" || inv.Address != hdkey.ChecksumAddress("0x00000000000000000000000000000000000000aa") || !strings.HasPrefix(inv.QR, "data:image/svg+xml;base64,") ||
		!inv.Testnet || inv.Chain != "Sepolia" || inv.Received != "" || inv.Status != "pending" || st.Paid {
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
