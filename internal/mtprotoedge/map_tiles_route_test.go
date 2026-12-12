package mtprotoedge

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMapTilesRouteHandler(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("next")) })
	tiles := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("tiles")) })
	serve := func(h http.Handler, path string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Body.String()
	}
	h := mapTilesRouteHandler(next, tiles)
	for path, want := range map[string]string{
		"/maptiles/1/0/0.png":    "tiles",
		"/maptiles/x":            "tiles",
		"/maptiles":              "next",
		"/":                      "next",
		"/owpengram/server-info": "next",
		"/apiws":                 "next",
	} {
		if got := serve(h, path); got != want {
			t.Errorf("GET %s = %q, want %q", path, got, want)
		}
	}
	if got := serve(mapTilesRouteHandler(next, nil), "/maptiles/1/0/0.png"); got != "next" {
		t.Errorf("without tiles handler = %q, want next", got)
	}
}
