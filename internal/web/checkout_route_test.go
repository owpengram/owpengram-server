package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// /pay/ is the crypto checkout's: it sets its own framing rules (the web
// client frames it), so the landing pages' DENY must not be added on top.
func TestCryptoCheckoutRouteMounted(t *testing.T) {
	pay := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'self' https://web.example.test")
		_, _ = w.Write([]byte("pay:" + r.URL.Path))
	})
	h, err := NewHandler(Config{StickerSets: fakeResolver{}, PublicBaseURL: "https://links.example.test", CryptoCheckout: pay})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	for _, path := range []string{"/pay/BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB", "/pay/BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB/state", "/pay/static/checkout.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "pay:"+path {
			t.Fatalf("%s: %d %q", path, rec.Code, rec.Body.String())
		}
		if xfo := rec.Header().Get("X-Frame-Options"); xfo != "" {
			t.Fatalf("%s: X-Frame-Options %q", path, xfo)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); csp != "frame-ancestors 'self' https://web.example.test" {
			t.Fatalf("%s: CSP %q", path, csp)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/payx", nil))
	if rec.Body.String() == "pay:/payx" || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("/payx: %q, X-Frame-Options %q", rec.Body.String(), rec.Header().Get("X-Frame-Options"))
	}
}
