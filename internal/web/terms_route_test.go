package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestTermsRoutesMounted: /tos and its pages go to the terms handler, ahead
// of the t.me-style username route that would read "/tos" as a username.
func TestTermsRoutesMounted(t *testing.T) {
	terms := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("terms:" + r.URL.Path)) })
	h, err := NewHandler(Config{StickerSets: fakeResolver{}, PublicBaseURL: "https://links.example.test", Terms: terms})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	for _, path := range []string{"/tos", "/tos/", "/tos/stars", "/tos/stars/", "/tos/premium", "/tos/premium/"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s: %d", method, path, rec.Code)
			}
			if method == http.MethodGet && rec.Body.String() != "terms:"+path {
				t.Fatalf("%s body %q", path, rec.Body.String())
			}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatalf("%s: public security headers missing", path)
		}
	}
	// Without the handler "/tos" is an ordinary username path.
	plain, err := NewHandler(Config{StickerSets: fakeResolver{}, PublicBaseURL: "https://links.example.test"})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rec := httptest.NewRecorder()
	plain.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tos/stars", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unmounted terms route: %d", rec.Code)
	}
}
