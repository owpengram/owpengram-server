package mtprotoedge

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"telesrv/internal/publicstats"
)

// The public stats sit next to /owpengram/server-info on the same-port HTTP
// side; every other path still reaches the next handler.
func TestPublicStatsRouteHandler(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("next")) })
	stats := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("stats")) })
	serve := func(h http.Handler, path string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Body.String()
	}
	h := publicStatsRouteHandler(next, stats)
	for path, want := range map[string]string{
		publicstats.Path:           "stats",
		publicstats.Path + "/":     "next",
		"/owpengram/public-statsx": "next",
		ServerInfoPath:             "next",
		"/":                        "next",
		"/apiws":                   "next",
	} {
		if got := serve(h, path); got != want {
			t.Errorf("GET %s = %q, want %q", path, got, want)
		}
	}
	if got := serve(publicStatsRouteHandler(next, nil), publicstats.Path); got != "next" {
		t.Errorf("without stats handler = %q, want next", got)
	}
}
