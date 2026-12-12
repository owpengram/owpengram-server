package maptiles

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type upstream struct {
	srv   *httptest.Server
	calls atomic.Int32
	mu    sync.Mutex
	reqs  []*http.Request
}

func newUpstream(t *testing.T, fn http.HandlerFunc) *upstream {
	t.Helper()
	u := &upstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.calls.Add(1)
		u.mu.Lock()
		u.reqs = append(u.reqs, r.Clone(context.Background()))
		u.mu.Unlock()
		fn(w, r)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *upstream) template() string { return u.srv.URL + "/{z}/{x}/{y}.png" }

func (u *upstream) last() *http.Request {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.reqs[len(u.reqs)-1]
}

func newTestSource(t *testing.T, tmpl string, clock *fakeClock, mutate func(*Config)) *Source {
	t.Helper()
	cfg := Config{
		Upstream: tmpl,
		CacheDir: t.TempDir(),
		MaxAge:   30 * 24 * time.Hour,
		Referer:  "https://me.example.org/",
		Now:      clock.Now,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	src, err := NewSource(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func newClock() *fakeClock { return &fakeClock{now: time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)} }

func get(t *testing.T, h http.Handler, path string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = "203.0.113.7:5555"
	if mutate != nil {
		mutate(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestParsePath(t *testing.T) {
	cases := []struct {
		path      string
		ok, valid bool
		z, x, y   int
	}{
		{"/maptiles/0/0/0.png", true, true, 0, 0, 0},
		{"/maptiles/19/524287/524287.png", true, true, 19, 524287, 524287},
		{"/maptiles/3/7/5.png", true, true, 3, 7, 5},
		{"/maptiles/3/8/5.png", true, false, 3, 8, 5},
		{"/maptiles/3/5/8.png", true, false, 3, 5, 8},
		{"/maptiles/20/0/0.png", true, false, 20, 0, 0},
		{"/maptiles/1/0/0.jpg", false, false, 0, 0, 0},
		{"/maptiles/1/0/0", false, false, 0, 0, 0},
		{"/maptiles/1/0.png", false, false, 0, 0, 0},
		{"/maptiles/1/0/0/0.png", false, false, 0, 0, 0},
		{"/maptiles/-1/0/0.png", false, false, 0, 0, 0},
		{"/maptiles/+1/0/0.png", false, false, 0, 0, 0},
		{"/maptiles/1/../0.png", false, false, 0, 0, 0},
		{"/maptiles/1/0x1/0.png", false, false, 0, 0, 0},
		{"/maptiles/1/00000000/0.png", false, false, 0, 0, 0},
		{"/other/1/0/0.png", false, false, 0, 0, 0},
	}
	for _, tc := range cases {
		z, x, y, ok, valid := ParsePath(tc.path)
		if ok != tc.ok || valid != tc.valid {
			t.Errorf("%s: ok=%v valid=%v, want %v %v", tc.path, ok, valid, tc.ok, tc.valid)
			continue
		}
		if ok && (z != tc.z || x != tc.x || y != tc.y) {
			t.Errorf("%s: got %d/%d/%d", tc.path, z, x, y)
		}
	}
}

func TestHandlerRejectsBadPaths(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { t.Error("upstream must not be called") })
	clock := newClock()
	h := NewHandler(HandlerConfig{Enabled: true, Source: newTestSource(t, up.template(), clock, nil), Now: clock.Now})
	if rec := get(t, h, "/maptiles/2/9/0.png", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("out of range: %d", rec.Code)
	}
	if rec := get(t, h, "/maptiles/2/a/0.png", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("malformed: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/maptiles/1/0/0.png", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", rec.Code)
	}
}

func TestHandlerDisabledReturns404(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { t.Error("upstream must not be called") })
	clock := newClock()
	for _, h := range []http.Handler{
		NewHandler(HandlerConfig{Enabled: false, Source: newTestSource(t, up.template(), clock, nil)}),
		NewHandler(HandlerConfig{Enabled: true}), // no source
		(*Handler)(nil),
	} {
		if rec := get(t, h, "/maptiles/1/0/0.png", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("disabled: %d", rec.Code)
		}
	}
}

func TestHandlerMissThenHit(t *testing.T) {
	tile := testPNG(t, color.RGBA{R: 200, A: 255})
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("ETag", `"up-1"`)
		_, _ = w.Write(tile)
	})
	clock := newClock()
	src := newTestSource(t, up.template(), clock, nil)
	h := NewHandler(HandlerConfig{Enabled: true, Source: src, Now: clock.Now})

	rec := get(t, h, "/maptiles/5/10/12.png", nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), tile) {
		t.Fatalf("miss: code %d, %d bytes", rec.Code, rec.Body.Len())
	}
	if got := up.last().URL.Path; got != "/5/10/12.png" {
		t.Fatalf("upstream path %q", got)
	}
	if ua := up.last().Header.Get("User-Agent"); !strings.HasPrefix(ua, "OwpenGram-Server/") || !strings.Contains(ua, "(+https://owpengram.org)") {
		t.Fatalf("User-Agent %q", ua)
	}
	if ref := up.last().Header.Get("Referer"); ref != "https://me.example.org/" {
		t.Fatalf("Referer %q", ref)
	}
	hdr := rec.Header()
	if hdr.Get("Content-Type") != "image/png" || hdr.Get("Cache-Control") != "public, max-age=604800" ||
		hdr.Get("ETag") == "" || hdr.Get("Last-Modified") == "" || hdr.Get("Content-Length") == "" {
		t.Fatalf("headers %v", hdr)
	}
	stored := filepath.Join(src.dir, "5", "10", "12.png")
	if data, err := os.ReadFile(stored); err != nil || !bytes.Equal(data, tile) {
		t.Fatalf("cache file %s: %v", stored, err)
	}

	hit := get(t, h, "/maptiles/5/10/12.png", nil)
	if hit.Code != http.StatusOK || !bytes.Equal(hit.Body.Bytes(), tile) {
		t.Fatalf("hit: code %d", hit.Code)
	}
	if hit.Header().Get("ETag") != hdr.Get("ETag") {
		t.Fatal("ETag changed between miss and hit")
	}
	if n := up.calls.Load(); n != 1 {
		t.Fatalf("upstream calls %d, want 1", n)
	}

	cond := get(t, h, "/maptiles/5/10/12.png", func(r *http.Request) { r.Header.Set("If-None-Match", hdr.Get("ETag")) })
	if cond.Code != http.StatusNotModified {
		t.Fatalf("conditional request: %d", cond.Code)
	}
}

func TestHandlerRevalidatesStaleTile(t *testing.T) {
	tile := testPNG(t, color.RGBA{G: 200, A: 255})
	var notModified atomic.Bool
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if notModified.Load() {
			if r.Header.Get("If-None-Match") != `"up-1"` || r.Header.Get("If-Modified-Since") == "" {
				t.Errorf("revalidation lacks validators: %v", r.Header)
			}
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"up-1"`)
		w.Header().Set("Last-Modified", "Wed, 09 Dec 2026 10:00:00 GMT")
		_, _ = w.Write(tile)
	})
	clock := newClock()
	src := newTestSource(t, up.template(), clock, nil)
	h := NewHandler(HandlerConfig{Enabled: true, Source: src, Now: clock.Now})
	if rec := get(t, h, "/maptiles/4/3/2.png", nil); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	clock.Advance(31 * 24 * time.Hour)
	notModified.Store(true)
	rec := get(t, h, "/maptiles/4/3/2.png", nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), tile) {
		t.Fatalf("revalidated: %d", rec.Code)
	}
	if n := up.calls.Load(); n != 2 {
		t.Fatalf("upstream calls %d, want 2", n)
	}
	if cached, ok := src.Cached(4, 3, 2); !ok || !cached.Fresh {
		t.Fatal("304 must refresh the cached tile's age")
	}
	if rec := get(t, h, "/maptiles/4/3/2.png", nil); rec.Code != http.StatusOK || up.calls.Load() != 2 {
		t.Fatal("refreshed tile must be served from cache")
	}
}

func TestHandlerUpstreamFailure(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	tile := testPNG(t, color.RGBA{B: 200, A: 255})
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(tile)
	})
	clock := newClock()
	src := newTestSource(t, up.template(), clock, nil)
	h := NewHandler(HandlerConfig{Enabled: true, Source: src, Now: clock.Now})

	if rec := get(t, h, "/maptiles/6/1/1.png", nil); rec.Code != http.StatusBadGateway {
		t.Fatalf("failure: %d", rec.Code)
	}
	if rec := get(t, h, "/maptiles/6/1/1.png", nil); rec.Code != http.StatusBadGateway {
		t.Fatalf("negative cache: %d", rec.Code)
	}
	if n := up.calls.Load(); n != 1 {
		t.Fatalf("negative cache must hold back the upstream: %d calls", n)
	}
	clock.Advance(failureTTL + time.Second)
	fail.Store(false)
	if rec := get(t, h, "/maptiles/6/1/1.png", nil); rec.Code != http.StatusOK {
		t.Fatalf("recovery: %d", rec.Code)
	}

	// A stale tile is served when revalidation fails.
	clock.Advance(31 * 24 * time.Hour)
	fail.Store(true)
	rec := get(t, h, "/maptiles/6/1/1.png", nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), tile) {
		t.Fatalf("stale fallback: %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
		t.Fatalf("stale Cache-Control %q", cc)
	}
}

func TestHandlerUpstreamTimeout(t *testing.T) {
	release := make(chan struct{})
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	clock := newClock()
	src := newTestSource(t, up.template(), clock, func(c *Config) { c.FetchTimeout = 100 * time.Millisecond })
	h := NewHandler(HandlerConfig{Enabled: true, Source: src, Now: clock.Now})
	if rec := get(t, h, "/maptiles/6/2/2.png", nil); rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("timeout: %d", rec.Code)
	}
}

func TestHandlerRejectsNonImage(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>nope</html>")) })
	clock := newClock()
	h := NewHandler(HandlerConfig{Enabled: true, Source: newTestSource(t, up.template(), clock, nil), Now: clock.Now})
	if rec := get(t, h, "/maptiles/1/1/1.png", nil); rec.Code != http.StatusBadGateway {
		t.Fatalf("non-image: %d", rec.Code)
	}
}

func TestSourceSingleflight(t *testing.T) {
	tile := testPNG(t, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	started := make(chan struct{}, 16)
	release := make(chan struct{})
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
		_, _ = w.Write(tile)
	})
	clock := newClock()
	src := newTestSource(t, up.template(), clock, nil)

	const n = 12
	var wg sync.WaitGroup
	results := make([][]byte, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tile, err := src.Fetch(context.Background(), 8, 100, 90)
			results[i], errs[i] = tile.Data, err
		}(i)
	}
	<-started
	time.Sleep(100 * time.Millisecond) // let the others join the flight
	close(release)
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil || !bytes.Equal(results[i], tile) {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
	}
	if c := up.calls.Load(); c != 1 {
		t.Fatalf("upstream calls %d, want 1", c)
	}
}

func TestSourceCapsConcurrentFetches(t *testing.T) {
	tile := testPNG(t, color.RGBA{A: 255})
	var inFlight, peak atomic.Int32
	release := make(chan struct{})
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			p := peak.Load()
			if cur <= p || peak.CompareAndSwap(p, cur) {
				break
			}
		}
		<-release
		inFlight.Add(-1)
		_, _ = w.Write(tile)
	})
	clock := newClock()
	src := newTestSource(t, up.template(), clock, func(c *Config) { c.MaxConcurrentFetches = 2 })
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = src.Fetch(context.Background(), 10, i, 0)
		}(i)
	}
	time.Sleep(200 * time.Millisecond)
	close(release)
	wg.Wait()
	if p := peak.Load(); p > 2 {
		t.Fatalf("peak upstream concurrency %d, want <= 2", p)
	}
}

func TestSourceGlobalFetchBudget(t *testing.T) {
	tile := testPNG(t, color.RGBA{A: 255})
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(tile) })
	clock := newClock()
	src := newTestSource(t, up.template(), clock, func(c *Config) { c.FetchesPerMinute = 2 })
	for i := 0; i < 2; i++ {
		if _, err := src.Fetch(context.Background(), 3, i, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := src.Fetch(context.Background(), 3, 2, 0); !errors.Is(err, ErrBusy) {
		t.Fatalf("over budget: %v", err)
	}
	h := NewHandler(HandlerConfig{Enabled: true, Source: src, Now: clock.Now})
	if rec := get(t, h, "/maptiles/3/3/0.png", nil); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("busy: %d", rec.Code)
	}
	clock.Advance(time.Minute + time.Second)
	if _, err := src.Fetch(context.Background(), 3, 2, 0); err != nil {
		t.Fatalf("after window: %v", err)
	}
}

func TestHandlerPerIPRateLimit(t *testing.T) {
	tile := testPNG(t, color.RGBA{A: 255})
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(tile) })
	clock := newClock()
	src := newTestSource(t, up.template(), clock, nil)
	h := NewHandler(HandlerConfig{
		Enabled: true, Source: src, Now: clock.Now,
		RequestsPerSecond: 1, RequestBurst: 5,
		MissesPerSecond: 0.5, MissBurst: 2,
	})
	from := func(ip string) func(*http.Request) { return func(r *http.Request) { r.RemoteAddr = ip + ":1000" } }

	// Two misses allowed, the third distinct tile is refused.
	for i := 0; i < 2; i++ {
		if rec := get(t, h, "/maptiles/7/"+string(rune('0'+i))+"/0.png", from("198.51.100.1")); rec.Code != http.StatusOK {
			t.Fatalf("miss %d: %d", i, rec.Code)
		}
	}
	if rec := get(t, h, "/maptiles/7/5/0.png", from("198.51.100.1")); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("miss over budget: %d", rec.Code)
	}
	// Cached tiles still come through until the request budget runs out.
	if rec := get(t, h, "/maptiles/7/0/0.png", from("198.51.100.1")); rec.Code != http.StatusOK {
		t.Fatalf("cached tile: %d", rec.Code)
	}
	if rec := get(t, h, "/maptiles/7/0/0.png", from("198.51.100.1")); rec.Code != http.StatusOK {
		t.Fatalf("cached tile 2: %d", rec.Code)
	}
	if rec := get(t, h, "/maptiles/7/0/0.png", from("198.51.100.1")); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("request over budget: %d", rec.Code)
	}
	// Another client is unaffected.
	if rec := get(t, h, "/maptiles/7/5/0.png", from("198.51.100.2")); rec.Code != http.StatusOK {
		t.Fatalf("other client: %d", rec.Code)
	}
	// Budgets refill over time.
	clock.Advance(10 * time.Second)
	if rec := get(t, h, "/maptiles/7/6/0.png", from("198.51.100.1")); rec.Code != http.StatusOK {
		t.Fatalf("after refill: %d", rec.Code)
	}
}

func TestClientIP(t *testing.T) {
	cases := []struct {
		remote, xff, realIP, want string
	}{
		{"203.0.113.9:1", "198.51.100.1", "", "203.0.113.9"},          // public peer: headers ignored
		{"172.17.0.1:1", "198.51.100.1", "", "198.51.100.1"},          // proxy on a private address
		{"172.17.0.1:1", "6.6.6.6, 198.51.100.1", "", "198.51.100.1"}, // rightmost entry is the proxy's view
		{"127.0.0.1:1", "198.51.100.1, 10.0.0.2", "", "198.51.100.1"}, // skips internal hops
		{"127.0.0.1:1", "", "198.51.100.3", "198.51.100.3"},           // X-Real-IP fallback
		{"127.0.0.1:1", "", "", "127.0.0.1"},                          // nothing forwarded
		{"[::ffff:172.17.0.1]:1", "2001:db8::1", "", "2001:db8::1"},   // IPv6 forwarded
	}
	for _, tc := range cases {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tc.remote
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if tc.realIP != "" {
			r.Header.Set("X-Real-IP", tc.realIP)
		}
		if got := ClientIP(r); got != tc.want {
			t.Errorf("%+v: got %s", tc, got)
		}
	}
}

func TestSweepEnforcesCapAndDropsTemps(t *testing.T) {
	tile := testPNG(t, color.RGBA{A: 255})
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(tile) })
	clock := newClock()
	src := newTestSource(t, up.template(), clock, nil)
	for i := 0; i < 10; i++ {
		if _, err := src.Fetch(context.Background(), 9, i, 0); err != nil {
			t.Fatal(err)
		}
		clock.Advance(time.Second)
	}
	tmp := filepath.Join(src.dir, "9", "tile-1.tmp")
	if err := os.WriteFile(tmp, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := clock.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(tmp, old, old)
	src.maxCacheBytes = int64(len(tile)) * 5
	src.Sweep()
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("stale temp file kept")
	}
	kept := 0
	for i := 0; i < 10; i++ {
		if _, ok := src.Cached(9, i, 0); ok {
			kept++
		}
	}
	if kept > 4 {
		t.Fatalf("kept %d tiles over the cap", kept)
	}
	if _, ok := src.Cached(9, 9, 0); !ok {
		t.Fatal("newest tile evicted")
	}
}

func TestValidateURLTemplate(t *testing.T) {
	for _, ok := range []string{DefaultUpstream, "http://127.0.0.1:8080/t/{z}/{x}/{y}.png?k=1"} {
		if err := ValidateURLTemplate(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "https://t.example/{z}/{x}.png", "ftp://t.example/{z}/{x}/{y}.png", "/maptiles/{z}/{x}/{y}.png"} {
		if err := ValidateURLTemplate(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPublicURLTemplate(t *testing.T) {
	const def = "https://owpengram.org"
	cases := []struct {
		name string
		in   PublicURLInput
		want string
	}{
		{"prod", PublicURLInput{Enabled: true, PublicBaseURL: "https://me.owpengram.org", PublicWebServed: true, DefaultPublicBaseURL: def}, "https://me.owpengram.org/maptiles/{z}/{x}/{y}.png"},
		{"trailing slash", PublicURLInput{Enabled: true, PublicBaseURL: "https://me.example.org/", PublicWebServed: true, DefaultPublicBaseURL: def}, "https://me.example.org/maptiles/{z}/{x}/{y}.png"},
		{"disabled", PublicURLInput{Enabled: false, PublicBaseURL: "https://me.owpengram.org", PublicWebServed: true, DefaultPublicBaseURL: def}, ""},
		{"no public web", PublicURLInput{Enabled: true, PublicBaseURL: "https://me.owpengram.org", DefaultPublicBaseURL: def}, ""},
		{"default base", PublicURLInput{Enabled: true, PublicBaseURL: def, PublicWebServed: true, DefaultPublicBaseURL: def}, ""},
		{"override", PublicURLInput{Enabled: true, Override: "https://tiles.example.org/{z}/{x}/{y}.png", DefaultPublicBaseURL: def}, "https://tiles.example.org/{z}/{x}/{y}.png"},
		{"override but disabled", PublicURLInput{Enabled: false, Override: "https://tiles.example.org/{z}/{x}/{y}.png"}, ""},
	}
	for _, tc := range cases {
		if got := PublicURLTemplate(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
