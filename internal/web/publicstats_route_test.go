package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"telesrv/internal/publicstats"
)

type fakePublicCounts struct{}

func (fakePublicCounts) PublicCounts(context.Context, time.Time) (publicstats.Counts, error) {
	return publicstats.Counts{Users: 1234, OnlineNow: 56, Messages24h: 789}, nil
}

// The public stats are read by a website on another origin over this
// listener's https address, so the route must answer with its own CORS and
// cache headers, not fall through to the username landing page.
func TestPublicStatsRouteMounted(t *testing.T) {
	stats := publicstats.NewHandler(publicstats.Config{Enabled: true, Source: fakePublicCounts{}})
	h, err := NewHandler(Config{StickerSets: fakeResolver{}, PublicBaseURL: "https://links.example.test", PublicStats: stats})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, publicstats.Path, nil)
	req.Header.Set("Origin", "https://owpengram.org")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"users":1200`) {
		t.Fatalf("GET %s: %d %q", publicstats.Path, rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("Access-Control-Allow-Origin %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=300" {
		t.Fatalf("Cache-Control %q", got)
	}

	// The preflight a browser may send is answered too, not 405'd by the
	// GET-only landing page routes.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, publicstats.Path, nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS %s: %d", publicstats.Path, rec.Code)
	}

	// Switched off it is a plain 404, still not the landing pages.
	off, err := NewHandler(Config{StickerSets: fakeResolver{}, PublicBaseURL: "https://links.example.test", PublicStats: publicstats.NewHandler(publicstats.Config{Source: fakePublicCounts{}})})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rec = httptest.NewRecorder()
	off.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, publicstats.Path, nil))
	if rec.Code != http.StatusNotFound || rec.Header().Get("X-Frame-Options") != "" {
		t.Fatalf("disabled: %d, X-Frame-Options %q", rec.Code, rec.Header().Get("X-Frame-Options"))
	}
}
