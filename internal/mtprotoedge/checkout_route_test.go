package mtprotoedge

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The crypto checkout is served on the web client's port too, so a payment
// form can point at the web client's host instead of the t.me alias that the
// apps swallow as an internal link.
func TestCryptoCheckoutRouteHandler(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("next")) })
	pay := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("pay")) })
	serve := func(h http.Handler, path string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Body.String()
	}
	h := cryptoCheckoutRouteHandler(next, pay)
	for path, want := range map[string]string{
		"/pay/AAAA":                "pay",
		"/pay/AAAA/state":          "pay",
		"/pay/static/checkout.js":  "pay",
		"/pay":                     "next",
		"/payx/":                   "next",
		"/miniapps/botfather/":     "next",
		"/":                        "next",
		"/apiws":                   "next",
		"/static/pay/something.js": "next",
	} {
		if got := serve(h, path); got != want {
			t.Errorf("GET %s = %q, want %q", path, got, want)
		}
	}
	if got := serve(cryptoCheckoutRouteHandler(next, nil), "/pay/AAAA"); got != "next" {
		t.Errorf("without checkout handler = %q, want next", got)
	}
}
