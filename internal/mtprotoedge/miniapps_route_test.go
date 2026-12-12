package mtprotoedge

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMiniAppsRouteHandler(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("next")) })
	apps := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("apps")) })
	serve := func(h http.Handler, path string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Body.String()
	}
	h := miniAppsRouteHandler(next, apps)
	for path, want := range map[string]string{
		"/miniapps":                   "apps",
		"/miniapps/botfather/":        "apps",
		"/miniapps/api/premium/state": "apps",
		"/miniappsx":                  "next",
		"/maptiles/1/0/0.png":         "next",
		"/":                           "next",
		"/apiws":                      "next",
	} {
		if got := serve(h, path); got != want {
			t.Errorf("GET %s = %q, want %q", path, got, want)
		}
	}
	if got := serve(miniAppsRouteHandler(next, nil), "/miniapps/botfather/"); got != "next" {
		t.Errorf("without mini apps handler = %q, want next", got)
	}
}
