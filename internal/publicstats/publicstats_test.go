package publicstats

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeSource struct {
	calls  atomic.Int32
	counts Counts
	err    error
	mu     sync.Mutex
}

func (f *fakeSource) PublicCounts(context.Context, time.Time) (Counts, error) {
	f.calls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts, f.err
}

func (f *fakeSource) set(c Counts, err error) {
	f.mu.Lock()
	f.counts, f.err = c, err
	f.mu.Unlock()
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestHandler(src Source, enabled bool) (*Handler, *clock) {
	clk := &clock{t: time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)}
	return NewHandler(Config{Enabled: enabled, Source: src, Release: "O11", Now: clk.now}), clk
}

func get(t *testing.T, h http.Handler, method string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, Path, nil)
	req.Header.Set("Origin", "https://owpengram.org")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) Response {
	t.Helper()
	var resp Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return resp
}

func TestRoundTo(t *testing.T) {
	cases := []struct{ n, step, want int64 }{
		{0, 100, 0},
		{-5, 100, 0},
		{49, 100, 0},
		{50, 100, 100},
		{3287, 100, 3300},
		{3249, 100, 3200},
		{4, 10, 0},
		{5, 10, 10},
		{58, 10, 60},
		{7, 1, 7},
	}
	for _, c := range cases {
		if got := RoundTo(c.n, c.step); got != c.want {
			t.Errorf("RoundTo(%d, %d) = %d, want %d", c.n, c.step, got, c.want)
		}
	}
}

func TestServesRoundedAggregates(t *testing.T) {
	src := &fakeSource{counts: Counts{
		Users:        3287,
		OnlineNow:    58,
		Messages24h:  395,
		FirstAccount: time.Date(2026, 8, 7, 2, 1, 59, 0, time.UTC),
	}}
	h, _ := newTestHandler(src, true)
	rec := get(t, h, http.MethodGet)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
	}
	want := `{"users":3300,"online_now":60,"messages_24h":400,"since":"2026-08-07","version":"O11","updated_at":"2026-12-23T18:00:00Z"}`
	if got := rec.Body.String(); got != want {
		t.Fatalf("body\n got %s\nwant %s", got, want)
	}
	for header, want := range map[string]string{
		"Access-Control-Allow-Origin": "*",
		"Cache-Control":               "public, max-age=300",
		"Content-Type":                "application/json; charset=utf-8",
		"Content-Length":              "122",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

func TestEmptyServerOmitsSince(t *testing.T) {
	h, _ := newTestHandler(&fakeSource{}, true)
	resp := decode(t, get(t, h, http.MethodGet))
	if resp.Since != "" || resp.Users != 0 || resp.UpdatedAt == "" {
		t.Fatalf("unexpected response %+v", resp)
	}
}

func TestCachesForTTL(t *testing.T) {
	src := &fakeSource{counts: Counts{Users: 1000}}
	h, clk := newTestHandler(src, true)
	for range 50 {
		get(t, h, http.MethodGet)
	}
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("source called %d times for 50 requests, want 1", n)
	}

	src.set(Counts{Users: 2000}, nil)
	clk.advance(DefaultTTL - time.Second)
	if got := decode(t, get(t, h, http.MethodGet)).Users; got != 1000 {
		t.Fatalf("users before TTL = %d, want the cached 1000", got)
	}
	clk.advance(time.Second)
	if got := decode(t, get(t, h, http.MethodGet)).Users; got != 2000 {
		t.Fatalf("users after TTL = %d, want the fresh 2000", got)
	}
	if n := src.calls.Load(); n != 2 {
		t.Fatalf("source called %d times, want 2", n)
	}
}

func TestConcurrentRequestsComputeOnce(t *testing.T) {
	src := &fakeSource{counts: Counts{Users: 100}}
	h, _ := newTestHandler(src, true)
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, Path, nil)
			h.ServeHTTP(httptest.NewRecorder(), req)
		}()
	}
	wg.Wait()
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("source called %d times, want 1", n)
	}
}

func TestFailureServesStaleThenBacksOff(t *testing.T) {
	src := &fakeSource{err: errors.New("db down")}
	h, clk := newTestHandler(src, true)

	// Nothing computed yet: 503, and the database is not asked again for
	// failureBackoff.
	rec := get(t, h, http.MethodGet)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("503 Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("503 Access-Control-Allow-Origin = %q, want *", got)
	}
	get(t, h, http.MethodGet)
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("source called %d times inside the backoff, want 1", n)
	}

	// Recovers after the backoff.
	src.set(Counts{Users: 500}, nil)
	clk.advance(failureBackoff)
	if got := decode(t, get(t, h, http.MethodGet)).Users; got != 500 {
		t.Fatalf("users = %d, want 500", got)
	}

	// A later failure keeps serving the last good numbers.
	src.set(Counts{}, errors.New("db down again"))
	clk.advance(DefaultTTL)
	rec = get(t, h, http.MethodGet)
	if rec.Code != http.StatusOK {
		t.Fatalf("status with a stale value = %d, want 200", rec.Code)
	}
	if resp := decode(t, rec); resp.Users != 500 || resp.UpdatedAt != "2026-12-23T18:00:30Z" {
		t.Fatalf("stale response = %+v", resp)
	}
}

func TestDisabledAnswers404(t *testing.T) {
	src := &fakeSource{counts: Counts{Users: 100}}
	h, _ := newTestHandler(src, false)
	rec := get(t, h, http.MethodGet)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if n := src.calls.Load(); n != 0 {
		t.Fatalf("disabled handler queried the source %d times", n)
	}
	// No source behaves like off.
	h, _ = newTestHandler(nil, true)
	if rec := get(t, h, http.MethodGet); rec.Code != http.StatusNotFound {
		t.Fatalf("status without a source = %d, want 404", rec.Code)
	}
}

func TestMethods(t *testing.T) {
	src := &fakeSource{counts: Counts{Users: 100}}
	h, _ := newTestHandler(src, true)

	rec := get(t, h, http.MethodHead)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") == "" {
		t.Fatalf("HEAD: status %d, body %d bytes, length %q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}

	rec = get(t, h, http.MethodOptions)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET, HEAD, OPTIONS" {
		t.Errorf("Access-Control-Allow-Methods = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("OPTIONS Access-Control-Allow-Origin = %q", got)
	}

	rec = get(t, h, http.MethodPost)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("source called %d times, want 1 (HEAD only)", n)
	}
}
