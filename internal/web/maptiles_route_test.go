package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMapTilesRouteMounted(t *testing.T) {
	tiles := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("tiles:" + r.URL.Path)) })
	h, err := NewHandler(Config{StickerSets: fakeResolver{}, PublicBaseURL: "https://links.example.test", MapTiles: tiles})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/maptiles/3/2/1.png", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s tile: %d", method, rec.Code)
		}
		if method == http.MethodGet && rec.Body.String() != "tiles:/maptiles/3/2/1.png" {
			t.Fatalf("tile body %q", rec.Body.String())
		}
	}
	// Without the handler the path is not a tile route.
	plain, err := NewHandler(Config{StickerSets: fakeResolver{}, PublicBaseURL: "https://links.example.test"})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rec := httptest.NewRecorder()
	plain.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/maptiles/3/2/1.png", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unmounted tile route: %d", rec.Code)
	}
}
