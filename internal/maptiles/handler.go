package maptiles

import (
	"bytes"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

const (
	// ClientMaxAge is the downstream Cache-Control max-age (7 days).
	ClientMaxAge = 7 * 24 * 60 * 60

	// Per client IP, every tile request: a map screen loads a few dozen tiles
	// at once, panning keeps adding some.
	defaultRequestsPerSecond = 10
	defaultRequestBurst      = 300
	// Per client IP, requests that reach the upstream (cache misses and
	// revalidations): the part a scraper would drive.
	defaultMissesPerSecond = 1
	defaultMissBurst       = 60

	limiterMaxEntries = 100000
	limiterPurgeEvery = time.Minute
)

// HandlerConfig configures Handler.
type HandlerConfig struct {
	// Enabled false answers every tile path with 404.
	Enabled bool
	Source  *Source
	Logger  *zap.Logger
	Now     func() time.Time

	RequestsPerSecond float64
	RequestBurst      int
	MissesPerSecond   float64
	MissBurst         int
}

// Handler serves GET PathTemplate.
type Handler struct {
	enabled  bool
	source   *Source
	log      *zap.Logger
	requests *ipLimiter
	misses   *ipLimiter
}

// NewHandler returns the tile route handler.
func NewHandler(cfg HandlerConfig) *Handler {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	log := cfg.Logger
	if log == nil {
		log = zap.NewNop()
	}
	rps, burst := cfg.RequestsPerSecond, cfg.RequestBurst
	if rps <= 0 {
		rps = defaultRequestsPerSecond
	}
	if burst <= 0 {
		burst = defaultRequestBurst
	}
	mps, mburst := cfg.MissesPerSecond, cfg.MissBurst
	if mps <= 0 {
		mps = defaultMissesPerSecond
	}
	if mburst <= 0 {
		mburst = defaultMissBurst
	}
	return &Handler{
		enabled:  cfg.Enabled && cfg.Source != nil,
		source:   cfg.Source,
		log:      log,
		requests: newIPLimiter(rps, float64(burst), now),
		misses:   newIPLimiter(mps, float64(mburst), now),
	}
}

// ParsePath parses "/maptiles/{z}/{x}/{y}.png". ok is false when the path does
// not have that shape; valid is false when it does but z/x/y is off the grid.
func ParsePath(path string) (z, x, y int, ok, valid bool) {
	rest, found := strings.CutPrefix(path, PathPrefix)
	if !found {
		return 0, 0, 0, false, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 {
		return 0, 0, 0, false, false
	}
	last, found := strings.CutSuffix(parts[2], ".png")
	if !found {
		return 0, 0, 0, false, false
	}
	var nums [3]int
	for i, raw := range [3]string{parts[0], parts[1], last} {
		n, good := parseDigits(raw)
		if !good {
			return 0, 0, 0, false, false
		}
		nums[i] = n
	}
	z, x, y = nums[0], nums[1], nums[2]
	return z, x, y, true, ValidTile(z, x, y)
}

// parseDigits accepts 1..7 ASCII digits (no sign, no spaces): 2^19 has 6.
func parseDigits(raw string) (int, bool) {
	if raw == "" || len(raw) > 7 {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	return n, err == nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil || !h.enabled {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	z, x, y, ok, valid := ParsePath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !valid {
		http.Error(w, "tile coordinates out of range", http.StatusBadRequest)
		return
	}
	ip := ClientIP(r)
	if !h.requests.allow(ip) {
		tooMany(w)
		return
	}
	cached, haveCached := h.source.Cached(z, x, y)
	if haveCached && cached.Fresh {
		serveTile(w, r, cached, ClientMaxAge)
		return
	}
	if !h.misses.allow(ip) {
		if haveCached {
			serveTile(w, r, cached, 3600)
			return
		}
		tooMany(w)
		return
	}
	tile, err := h.source.Fetch(r.Context(), z, x, y)
	if err != nil {
		if haveCached {
			// The upstream is down or busy: a stale tile beats a hole in the map.
			serveTile(w, r, cached, 3600)
			return
		}
		switch {
		case errors.Is(err, ErrBusy):
			w.Header().Set("Retry-After", "5")
			http.Error(w, "map tiles busy", http.StatusServiceUnavailable)
		case errors.Is(err, ErrUpstreamTimeout):
			http.Error(w, "map tile upstream timed out", http.StatusGatewayTimeout)
		default:
			http.Error(w, "map tile upstream failed", http.StatusBadGateway)
		}
		return
	}
	serveTile(w, r, tile, ClientMaxAge)
}

func tooMany(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "2")
	http.Error(w, "too many map tile requests", http.StatusTooManyRequests)
}

func serveTile(w http.ResponseWriter, r *http.Request, tile Tile, maxAge int) {
	mime := Mime(tile.Data)
	if mime == "" {
		mime = "application/octet-stream"
	}
	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("Cache-Control", "public, max-age="+strconv.Itoa(maxAge))
	h.Set("ETag", tile.ETag)
	// Tiles are public data; lets the web client draw them too.
	h.Set("Access-Control-Allow-Origin", "*")
	// ServeContent answers If-None-Match / If-Modified-Since with 304, sets
	// Last-Modified and an explicit Content-Length, and handles HEAD.
	http.ServeContent(w, r, "", tile.ModTime, bytes.NewReader(tile.Data))
}

// ClientIP is the requesting client's address. A request arriving from a
// loopback or private address (a reverse proxy on the same host or network,
// e.g. Nginx Proxy Manager in Docker) is attributed to the address the proxy
// forwarded: the rightmost public X-Forwarded-For entry, else X-Real-IP. A
// request from a public address is taken at face value, so a client cannot
// spoof its way around the per-IP limits with headers.
func ClientIP(r *http.Request) string {
	remote, ok := parseIP(r.RemoteAddr)
	if !ok {
		return r.RemoteAddr
	}
	if !internalAddr(remote) {
		return remote.String()
	}
	forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(forwarded) - 1; i >= 0; i-- {
		candidate, ok := parseIP(strings.TrimSpace(forwarded[i]))
		if ok && !internalAddr(candidate) {
			return candidate.String()
		}
	}
	if candidate, ok := parseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); ok {
		return candidate.String()
	}
	return remote.String()
}

func internalAddr(a netip.Addr) bool {
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsUnspecified()
}

func parseIP(raw string) (netip.Addr, bool) {
	if raw == "" {
		return netip.Addr{}, false
	}
	if ap, err := netip.ParseAddrPort(raw); err == nil {
		return ap.Addr().Unmap(), true
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	a, err := netip.ParseAddr(strings.Trim(raw, "[]"))
	return a.Unmap(), err == nil
}

type bucket struct {
	tokens float64
	last   time.Time
}

// ipLimiter is a token bucket per client IP.
type ipLimiter struct {
	mu        sync.Mutex
	rate      float64
	burst     float64
	now       func() time.Time
	buckets   map[string]*bucket
	lastPurge time.Time
}

func newIPLimiter(rate, burst float64, now func() time.Time) *ipLimiter {
	return &ipLimiter{rate: rate, burst: burst, now: now, buckets: make(map[string]*bucket)}
}

func (l *ipLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastPurge) >= limiterPurgeEvery || len(l.buckets) >= limiterMaxEntries {
		l.purge(now)
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens += elapsed * l.rate
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// purge drops buckets that have refilled completely (idle clients); if the
// table is still full, it starts over rather than grow without bound.
func (l *ipLimiter) purge(now time.Time) {
	l.lastPurge = now
	full := time.Duration(l.burst / l.rate * float64(time.Second))
	for k, b := range l.buckets {
		if now.Sub(b.last) >= full {
			delete(l.buckets, k)
		}
	}
	if len(l.buckets) >= limiterMaxEntries {
		l.buckets = make(map[string]*bucket)
	}
}
