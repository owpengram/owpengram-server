// Package maptiles serves OpenStreetMap raster tiles through the server, so a
// client's map view loads tiles from its own account server instead of
// contacting a tile provider directly.
//
// It follows the OSM tile usage policy
// (https://operations.osmfoundation.org/policies/tiles/): a real User-Agent,
// tiles cached on disk for at least 7 days and revalidated with the upstream's
// own validators (ETag / Last-Modified) once stale, a small cap on parallel
// upstream fetches, no prefetching, and per-client rate limits so the endpoint
// cannot be used to bulk-scrape the upstream. Clients must show the
// attribution "© OpenStreetMap contributors".
package maptiles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"

	"telesrv/internal/version"
)

const (
	// DefaultUpstream is the OSM Foundation's standard tile layer.
	DefaultUpstream = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"
	// DefaultAttribution is the credit clients must show over the map.
	DefaultAttribution = "© OpenStreetMap contributors"
	// MaxZoom is the deepest zoom the standard OSM layer serves.
	MaxZoom = 19
	// MinCacheAge is the OSM policy's minimum local caching period when the
	// upstream's expiry headers are not used.
	MinCacheAge = 7 * 24 * time.Hour
	// PathPrefix is where the HTTP route lives; PathTemplate is the full route.
	PathPrefix   = "/maptiles/"
	PathTemplate = "/maptiles/{z}/{x}/{y}.png"

	defaultMaxConcurrentFetches = 4
	defaultFetchesPerMinute     = 600
	defaultFetchTimeout         = 8 * time.Second
	// semaphoreWait bounds how long a fetch waits for a free upstream slot. The
	// public Web listener has a 15s write timeout: wait + fetch must stay below.
	semaphoreWait      = 4 * time.Second
	failureTTL         = 30 * time.Second
	maxTileBytes       = 1 << 20
	tmpMaxAge          = time.Hour
	sweepInterval      = 6 * time.Hour
	writeSweepInterval = 10 * time.Minute
	staleKeepFactor    = 4 // stale tiles stay this many MaxAge periods as a fallback
)

var (
	// ErrUpstream is any non-timeout upstream failure (status, body, transport).
	ErrUpstream = errors.New("map tile upstream failed")
	// ErrUpstreamTimeout is an upstream fetch that ran out of time.
	ErrUpstreamTimeout = errors.New("map tile upstream timed out")
	// ErrBusy means the global upstream fetch budget or slots are used up.
	ErrBusy = errors.New("map tile upstream capacity exhausted")
	// ErrInvalidTile is a coordinate outside the tile grid.
	ErrInvalidTile = errors.New("invalid map tile coordinates")
)

// UserAgent is the User-Agent sent upstream, as the OSM policy requires.
func UserAgent() string {
	return "OwpenGram-Server/" + version.Release + " (+https://owpengram.org)"
}

// Config configures a Source.
type Config struct {
	// Upstream is a URL template with {z}, {x} and {y}; empty means DefaultUpstream.
	Upstream string
	// CacheDir is the map cache root (TELESRV_MAPTILE_CACHE_DIR); tiles are
	// stored under <CacheDir>/osm/<z>/<x>/<y>.png.
	CacheDir string
	// MaxAge is how long a cached tile is served without revalidation.
	MaxAge time.Duration
	// MaxCacheBytes caps the tile cache on disk; 0 means unlimited.
	MaxCacheBytes int64
	// Referer is sent upstream when set (the server's public base URL), so the
	// tile operator can tell which installation a request came from.
	Referer string

	MaxConcurrentFetches int
	FetchesPerMinute     int
	FetchTimeout         time.Duration
	Client               *http.Client
	Logger               *zap.Logger
	Now                  func() time.Time
}

// Tile is one cached or fetched tile.
type Tile struct {
	Data    []byte
	ModTime time.Time
	// ETag is a strong validator over Data, for the downstream response.
	ETag string
	// Fresh reports the tile is younger than MaxAge.
	Fresh bool
}

type failure struct {
	at  time.Time
	err error
}

// Source fetches tiles from the upstream and caches them on disk.
type Source struct {
	upstream      string
	dir           string
	maxAge        time.Duration
	maxCacheBytes int64
	referer       string
	timeout       time.Duration
	perMinute     int
	client        *http.Client
	log           *zap.Logger
	now           func() time.Time

	sem     chan struct{}
	group   singleflight.Group
	sweepMu sync.Mutex

	mu          sync.Mutex
	failures    map[string]failure
	fetchTimes  []time.Time
	lastSweepAt time.Time
}

// ValidateURLTemplate checks an http(s) URL template carrying {z}, {x} and {y}.
func ValidateURLTemplate(raw string) error {
	raw = strings.TrimSpace(raw)
	for _, p := range []string{"{z}", "{x}", "{y}"} {
		if !strings.Contains(raw, p) {
			return fmt.Errorf("URL template %q lacks %s", raw, p)
		}
	}
	probe := strings.NewReplacer("{z}", "0", "{x}", "0", "{y}", "0").Replace(raw)
	u, err := url.Parse(probe)
	if err != nil {
		return fmt.Errorf("URL template %q: %w", raw, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("URL template %q must be an absolute http(s) URL", raw)
	}
	return nil
}

// NewSource validates cfg and returns a Source.
func NewSource(cfg Config) (*Source, error) {
	upstream := strings.TrimSpace(cfg.Upstream)
	if upstream == "" {
		upstream = DefaultUpstream
	}
	if err := ValidateURLTemplate(upstream); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.CacheDir) == "" {
		return nil, errors.New("map tile cache dir is empty")
	}
	s := &Source{
		upstream:      upstream,
		dir:           filepath.Join(cfg.CacheDir, "osm"),
		maxAge:        cfg.MaxAge,
		maxCacheBytes: cfg.MaxCacheBytes,
		referer:       strings.TrimSpace(cfg.Referer),
		timeout:       cfg.FetchTimeout,
		perMinute:     cfg.FetchesPerMinute,
		client:        cfg.Client,
		log:           cfg.Logger,
		now:           cfg.Now,
		failures:      make(map[string]failure),
	}
	if s.maxAge < MinCacheAge {
		s.maxAge = MinCacheAge
	}
	if s.timeout <= 0 {
		s.timeout = defaultFetchTimeout
	}
	if s.perMinute <= 0 {
		s.perMinute = defaultFetchesPerMinute
	}
	if s.client == nil {
		s.client = &http.Client{Timeout: s.timeout}
	}
	if s.log == nil {
		s.log = zap.NewNop()
	}
	if s.now == nil {
		s.now = time.Now
	}
	slots := cfg.MaxConcurrentFetches
	if slots <= 0 {
		slots = defaultMaxConcurrentFetches
	}
	s.sem = make(chan struct{}, slots)
	return s, nil
}

// ValidTile reports whether z/x/y lies on the standard tile grid.
func ValidTile(z, x, y int) bool {
	if z < 0 || z > MaxZoom {
		return false
	}
	n := 1 << z
	return x >= 0 && x < n && y >= 0 && y < n
}

func tileKey(z, x, y int) string {
	return strconv.Itoa(z) + "/" + strconv.Itoa(x) + "/" + strconv.Itoa(y)
}

func (s *Source) tilePath(z, x, y int) string {
	return filepath.Join(s.dir, strconv.Itoa(z), strconv.Itoa(x), strconv.Itoa(y)+".png")
}

func contentETag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// Cached returns the tile from disk, fresh or stale.
func (s *Source) Cached(z, x, y int) (Tile, bool) {
	if !ValidTile(z, x, y) {
		return Tile{}, false
	}
	path := s.tilePath(z, x, y)
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return Tile{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return Tile{}, false
	}
	mod := info.ModTime()
	return Tile{Data: data, ModTime: mod, ETag: contentETag(data), Fresh: s.now().Sub(mod) < s.maxAge}, true
}

// Get returns a tile's bytes: a fresh cached copy, else a fetched one, else a
// stale cached copy when the fetch fails.
func (s *Source) Get(ctx context.Context, z, x, y int) ([]byte, error) {
	cached, ok := s.Cached(z, x, y)
	if ok && cached.Fresh {
		return cached.Data, nil
	}
	tile, err := s.Fetch(ctx, z, x, y)
	if err != nil {
		if ok {
			return cached.Data, nil
		}
		return nil, err
	}
	return tile.Data, nil
}

// Fetch gets the tile from the upstream (revalidating a stale cached copy) and
// stores it. Parallel calls for one tile share a single upstream request.
func (s *Source) Fetch(ctx context.Context, z, x, y int) (Tile, error) {
	if !ValidTile(z, x, y) {
		return Tile{}, ErrInvalidTile
	}
	key := tileKey(z, x, y)
	ch := s.group.DoChan(key, func() (any, error) {
		return s.fetchOnce(z, x, y, key)
	})
	select {
	case res := <-ch:
		if res.Err != nil {
			return Tile{}, res.Err
		}
		return res.Val.(Tile), nil
	case <-ctx.Done():
		return Tile{}, ErrUpstreamTimeout
	}
}

func (s *Source) fetchOnce(z, x, y int, key string) (Tile, error) {
	if err := s.recentFailure(key); err != nil {
		return Tile{}, err
	}
	// Another flight may have just stored it.
	cached, haveCached := s.Cached(z, x, y)
	if haveCached && cached.Fresh {
		return cached, nil
	}
	if !s.allowFetch() {
		return Tile{}, ErrBusy
	}
	timer := time.NewTimer(semaphoreWait)
	select {
	case s.sem <- struct{}{}:
		timer.Stop()
	case <-timer.C:
		return Tile{}, ErrBusy
	}
	defer func() { <-s.sem }()

	tile, err := s.request(z, x, y, haveCached)
	if err != nil {
		s.markFailed(key, err)
		s.log.Warn("map tile upstream fetch failed", zap.String("tile", key), zap.Error(err))
		return Tile{}, err
	}
	return tile, nil
}

func (s *Source) request(z, x, y int, haveCached bool) (Tile, error) {
	target := strings.NewReplacer(
		"{z}", strconv.Itoa(z), "{x}", strconv.Itoa(x), "{y}", strconv.Itoa(y),
	).Replace(s.upstream)
	// Detached from any one caller: the result is shared through singleflight.
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Tile{}, fmt.Errorf("%w: build request: %v", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", UserAgent())
	if s.referer != "" {
		req.Header.Set("Referer", s.referer)
	}
	path := s.tilePath(z, x, y)
	if haveCached {
		etag, lastMod := readMeta(path)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		if lastMod != "" {
			req.Header.Set("If-Modified-Since", lastMod)
		}
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			return Tile{}, fmt.Errorf("%w: %v", ErrUpstreamTimeout, err)
		}
		return Tile{}, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		if !haveCached {
			return Tile{}, fmt.Errorf("%w: 304 without a cached tile", ErrUpstream)
		}
		now := s.now()
		_ = os.Chtimes(path, now, now)
		tile, ok := s.Cached(z, x, y)
		if !ok {
			return Tile{}, fmt.Errorf("%w: cached tile vanished", ErrUpstream)
		}
		return tile, nil
	case http.StatusOK:
	default:
		return Tile{}, fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxTileBytes+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			return Tile{}, fmt.Errorf("%w: %v", ErrUpstreamTimeout, err)
		}
		return Tile{}, fmt.Errorf("%w: read body: %v", ErrUpstream, err)
	}
	if len(data) == 0 || len(data) > maxTileBytes || Mime(data) == "" {
		return Tile{}, fmt.Errorf("%w: body is not an image (%d bytes)", ErrUpstream, len(data))
	}
	now := s.now()
	if err := s.store(path, data, resp.Header.Get("ETag"), resp.Header.Get("Last-Modified"), now); err != nil {
		// Serve this response anyway; the next request fetches again.
		s.log.Warn("map tile cache write failed", zap.String("path", path), zap.Error(err))
	} else {
		s.maybeSweep()
	}
	return Tile{Data: data, ModTime: now, ETag: contentETag(data), Fresh: true}, nil
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}

// store writes the tile and its upstream validators atomically (temp+rename).
func (s *Source) store(path string, data []byte, etag, lastMod string, now time.Time) error {
	if err := writeAtomic(path, data); err != nil {
		return err
	}
	_ = os.Chtimes(path, now, now)
	meta := strings.ReplaceAll(etag, "\n", "") + "\n" + strings.ReplaceAll(lastMod, "\n", "") + "\n"
	if etag == "" && lastMod == "" {
		_ = os.Remove(path + ".meta")
		return nil
	}
	return writeAtomic(path+".meta", []byte(meta))
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "tile-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

func readMeta(path string) (etag, lastMod string) {
	raw, err := os.ReadFile(path + ".meta")
	if err != nil {
		return "", ""
	}
	lines := strings.SplitN(string(raw), "\n", 3)
	if len(lines) > 0 {
		etag = strings.TrimSpace(lines[0])
	}
	if len(lines) > 1 {
		lastMod = strings.TrimSpace(lines[1])
	}
	return etag, lastMod
}

func (s *Source) recentFailure(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.failures[key]
	if !ok {
		return nil
	}
	if s.now().Sub(f.at) > failureTTL {
		delete(s.failures, key)
		return nil
	}
	return f.err
}

func (s *Source) markFailed(key string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, f := range s.failures {
		if now.Sub(f.at) > failureTTL {
			delete(s.failures, k)
		}
	}
	s.failures[key] = failure{at: now, err: err}
}

// allowFetch is the global upstream budget (sliding one-minute window).
func (s *Source) allowFetch() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	kept := s.fetchTimes[:0]
	for _, at := range s.fetchTimes {
		if now.Sub(at) <= time.Minute {
			kept = append(kept, at)
		}
	}
	s.fetchTimes = kept
	if len(s.fetchTimes) >= s.perMinute {
		return false
	}
	s.fetchTimes = append(s.fetchTimes, now)
	return true
}

// maybeSweep enforces the disk cap after a write, at most every few minutes
// (a sweep walks the whole cache).
func (s *Source) maybeSweep() {
	if s.maxCacheBytes <= 0 {
		return
	}
	s.mu.Lock()
	due := s.now().Sub(s.lastSweepAt) >= writeSweepInterval
	s.mu.Unlock()
	if !due || !s.sweepMu.TryLock() {
		return
	}
	defer s.sweepMu.Unlock()
	s.sweepLocked()
}

// Run sweeps the cache now and every few hours until ctx ends: it drops
// leftover temp files, tiles stale for far longer than MaxAge, and the oldest
// tiles when the cache exceeds MaxCacheBytes.
func (s *Source) Run(ctx context.Context) {
	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()
	for {
		s.Sweep()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Sweep runs one cache cleanup pass.
func (s *Source) Sweep() {
	s.sweepMu.Lock()
	defer s.sweepMu.Unlock()
	s.sweepLocked()
}

func (s *Source) sweepLocked() {
	now := s.now()
	s.mu.Lock()
	s.lastSweepAt = now
	s.mu.Unlock()
	type tileFile struct {
		path string
		size int64
		mod  time.Time
	}
	var files []tileFile
	var total int64
	removed := 0
	_ = filepath.WalkDir(s.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		name := d.Name()
		switch {
		case strings.HasSuffix(name, ".tmp"):
			if now.Sub(info.ModTime()) > tmpMaxAge {
				_ = os.Remove(path)
			}
		case strings.HasSuffix(name, ".png"):
			if now.Sub(info.ModTime()) > s.maxAge*staleKeepFactor {
				if os.Remove(path) == nil {
					_ = os.Remove(path + ".meta")
					removed++
				}
				return nil
			}
			files = append(files, tileFile{path: path, size: info.Size(), mod: info.ModTime()})
			total += info.Size()
		}
		return nil
	})
	if s.maxCacheBytes > 0 && total > s.maxCacheBytes {
		sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
		target := s.maxCacheBytes * 9 / 10
		for _, f := range files {
			if total <= target {
				break
			}
			if os.Remove(f.path) == nil {
				_ = os.Remove(f.path + ".meta")
				total -= f.size
				removed++
			}
		}
	}
	if removed > 0 {
		s.log.Info("map tile cache swept", zap.Int("removed", removed), zap.Int64("remaining_bytes", total))
	}
}

// Mime identifies a tile image by its magic bytes; "" when not an image.
func Mime(data []byte) string {
	switch {
	case len(data) > 8 && bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G'}):
		return "image/png"
	case len(data) > 3 && data[0] == 0xFF && data[1] == 0xD8:
		return "image/jpeg"
	case len(data) > 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	default:
		return ""
	}
}
