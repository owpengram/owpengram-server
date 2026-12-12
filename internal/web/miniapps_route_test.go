package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMiniAppsRouteMounted(t *testing.T) {
	apps := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'self' https://web.example.test")
		_, _ = w.Write([]byte("apps:" + r.URL.Path))
	})
	h, err := NewHandler(Config{StickerSets: fakeResolver{}, PublicBaseURL: "https://links.example.test", MiniApps: apps})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	for _, path := range []string{"/miniapps", "/miniapps/botfather/", "/miniapps/premium/", "/miniapps/api/premium/state", "/miniapps/static/ui.css"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "apps:"+path {
			t.Fatalf("%s: %d %q", path, rec.Code, rec.Body.String())
		}
		// The page sets its own framing rules; the landing pages' DENY must
		// not be added on top, or the web client could not embed it.
		if xfo := rec.Header().Get("X-Frame-Options"); xfo != "" {
			t.Fatalf("%s: X-Frame-Options %q", path, xfo)
		}
	}
	// Other paths still get the landing pages and their headers.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/miniappsx/", nil))
	if rec.Body.String() == "apps:/miniappsx/" {
		t.Fatal("/miniappsx/ routed to the mini apps")
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("landing headers lost: %q", rec.Header().Get("X-Frame-Options"))
	}
	plain, err := NewHandler(Config{StickerSets: fakeResolver{}, PublicBaseURL: "https://links.example.test"})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rec = httptest.NewRecorder()
	plain.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/miniapps/botfather/", nil))
	if rec.Body.String() == "apps:/miniapps/botfather/" {
		t.Fatal("unmounted mini apps served")
	}
}
