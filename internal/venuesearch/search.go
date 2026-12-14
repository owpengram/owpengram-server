// Package venuesearch finds places (venues) for the clients' location picker
// in OpenStreetMap data, backing the built-in @geo inline bot (see
// domain.VenueBotUserID and internal/app/bots/venuebot.go).
//
// Both kinds of lookup go to Photon (komoot's OSM geocoder), reached over
// plain HTTP so an operator can point it at a self-hosted instance:
//
//   - nearby (empty query): Photon /reverse with tag filters returns the
//     named points of interest (amenity/shop/tourism/leisure/historic/...)
//     nearest to the client's location;
//   - text search: Photon /api, biased towards the client's location.
//
// An operator running their own Overpass API can have nearby lists built
// from an Overpass query instead (Photon /reverse stays the fallback). The
// public overpass-api.de instance is not a default: it is often slow under
// load and permanently bans addresses it considers heavy users.
//
// Public instances are shared, donated resources, so every request goes out
// with a descriptive User-Agent, results are cached in memory keyed by the
// rounded location and query, concurrent identical lookups share one upstream
// request, and a global per-minute budget plus a small concurrency cap bound
// the load this server can put on them. Data is © OpenStreetMap contributors
// (ODbL); the bot's profile carries the credit.
package venuesearch

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/singleflight"

	"telesrv/internal/version"
)

const (
	// DefaultPhotonURL is komoot's public Photon geocoder (base URL; the
	// /api and /reverse endpoints are appended).
	DefaultPhotonURL = "https://photon.komoot.io"

	// DefaultTimeout bounds one upstream request.
	DefaultTimeout = 8 * time.Second
	// DefaultRadiusMeters is the nearby search radius.
	DefaultRadiusMeters = 1000
	// DefaultCacheTTL is how long a successful lookup is reused.
	DefaultCacheTTL = 30 * time.Minute
	// DefaultUpstreamRatePerMin is the global upstream request budget.
	DefaultUpstreamRatePerMin = 60

	// MinRadiusMeters / MaxRadiusMeters bound the configurable radius.
	MinRadiusMeters = 100
	MaxRadiusMeters = 5000

	// MaxResults is the most venues one lookup returns (Telegram's inline
	// result cap is 50).
	MaxResults = 50
	// MaxQueryRunes caps the text query forwarded upstream.
	MaxQueryRunes = 128

	// Provider is the venue provider string put on every result. Clients only
	// special-case "foursquare"/"gplaces" (attribution links, "open in"
	// actions); anything else is shown as a plain venue.
	Provider = "osm"

	// firstPassRadiusMeters is the radius of the first, cheap Overpass query
	// (when an Overpass endpoint is configured):
	// in a city it already holds plenty of places, and Overpass cannot return
	// "the nearest N", so a full-radius query there would ship thousands of
	// elements only to drop most of them. A sparse area widens to the full
	// radius on a second query.
	firstPassRadiusMeters = 250
	// widenBelow is how few first-pass results trigger the widening query.
	widenBelow = 20
	// overpassElementLimit caps elements per Overpass response.
	overpassElementLimit = 600
	// maxResponseBytes caps one upstream response body.
	maxResponseBytes = 8 << 20
	// maxConcurrentUpstream caps parallel upstream requests.
	maxConcurrentUpstream = 4
	// failureCacheTTL is how long a failed lookup answers "nothing" without
	// asking upstream again.
	failureCacheTTL = 30 * time.Second
	// maxCacheEntries caps the in-memory cache.
	maxCacheEntries = 4096
)

var (
	// ErrBusy means the upstream request budget or slots are used up.
	ErrBusy = errors.New("venue search upstream capacity exhausted")
	// ErrDisabled means the source needed for this lookup is not configured.
	ErrDisabled = errors.New("venue search source not configured")
)

// UserAgent is sent with every upstream request, as the Overpass, Photon and
// OSMF usage policies ask: it names the software, not any person.
func UserAgent() string {
	return "OwpenGram-Server/" + version.Release + " venue search (+https://owpengram.org)"
}

// Point is a WGS84 coordinate.
type Point struct {
	Lat float64
	Lon float64
}

// Venue is one place found.
type Venue struct {
	// ID is the OSM object, e.g. "node/123", "way/45".
	ID string
	// Title is the place's name (or, for a bare address hit, the address).
	Title string
	// Address is a one-line street address, or a short category label when
	// the object carries no address.
	Address string
	// Type is a Foursquare-style category path ("food/coffeeshop"): clients
	// build the venue icon URL from it.
	Type string
	Lat  float64
	Lon  float64
}

// Config configures a Searcher.
type Config struct {
	// PhotonURL is the Photon base URL (".../api" is accepted too); empty
	// disables text search, and nearby search unless OverpassURL is set.
	PhotonURL string
	// OverpassURL is an Overpass API interpreter endpoint for nearby lists;
	// empty (the default) uses Photon /reverse.
	OverpassURL string
	// Timeout bounds one upstream request; <=0 means DefaultTimeout.
	Timeout time.Duration
	// RadiusMeters is the nearby search radius; <=0 means DefaultRadiusMeters.
	RadiusMeters int
	// CacheTTL is how long successful lookups are cached; <=0 means
	// DefaultCacheTTL.
	CacheTTL time.Duration
	// UpstreamRatePerMin is the global upstream request budget per minute;
	// <=0 means DefaultUpstreamRatePerMin.
	UpstreamRatePerMin int
	// HTTPClient overrides the HTTP client (tests).
	HTTPClient *http.Client
	// Now overrides the clock (tests).
	Now func() time.Time
}

// ValidateEndpoint checks an operator-supplied endpoint URL; empty is allowed
// (it disables that source).
func ValidateEndpoint(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("endpoint %q: %w", raw, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("endpoint %q must be an absolute http(s) URL", raw)
	}
	return nil
}

// Searcher answers venue lookups. It is safe for concurrent use.
type Searcher struct {
	overpassURL string
	photonURL   string
	radius      int
	cacheTTL    time.Duration
	ratePerMin  int
	client      *http.Client
	now         func() time.Time

	slots  chan struct{}
	flight singleflight.Group

	mu       sync.Mutex
	cache    map[string]cacheEntry
	requests []time.Time // upstream request times within the last minute
}

type cacheEntry struct {
	venues  []Venue
	expires time.Time
}

// New returns a Searcher for cfg.
func New(cfg Config) (*Searcher, error) {
	if err := ValidateEndpoint(cfg.OverpassURL); err != nil {
		return nil, fmt.Errorf("overpass: %w", err)
	}
	if err := ValidateEndpoint(cfg.PhotonURL); err != nil {
		return nil, fmt.Errorf("photon: %w", err)
	}
	s := &Searcher{
		overpassURL: strings.TrimSpace(cfg.OverpassURL),
		photonURL:   strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(cfg.PhotonURL), "/"), "/api"),
		radius:      cfg.RadiusMeters,
		cacheTTL:    cfg.CacheTTL,
		ratePerMin:  cfg.UpstreamRatePerMin,
		client:      cfg.HTTPClient,
		now:         cfg.Now,
		slots:       make(chan struct{}, maxConcurrentUpstream),
		cache:       make(map[string]cacheEntry),
	}
	if s.radius <= 0 {
		s.radius = DefaultRadiusMeters
	}
	s.radius = max(MinRadiusMeters, min(MaxRadiusMeters, s.radius))
	if s.cacheTTL <= 0 {
		s.cacheTTL = DefaultCacheTTL
	}
	if s.ratePerMin <= 0 {
		s.ratePerMin = DefaultUpstreamRatePerMin
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if s.client == nil {
		s.client = &http.Client{Timeout: timeout}
	}
	if s.now == nil {
		s.now = time.Now
	}
	return s, nil
}

// Find returns venues for query near at. An empty query lists places around
// at (at is required then); a text query searches by name/address, biased
// towards at when given. The returned slice is shared with the cache: callers
// must not modify it.
func (s *Searcher) Find(ctx context.Context, query string, at *Point) ([]Venue, error) {
	if s == nil {
		return nil, ErrDisabled
	}
	query = normalizeQuery(query)
	var center *Point
	if at != nil && validPoint(*at) {
		c := *at
		center = &c
	}
	var key string
	switch {
	case query == "":
		if center == nil {
			return nil, nil
		}
		if s.overpassURL == "" && s.photonURL == "" {
			return nil, ErrDisabled
		}
		// ~110 m cells: the client re-asks whenever it moves 250 m, and
		// every user in the same cell shares one upstream lookup.
		center.Lat, center.Lon = round(center.Lat, 3), round(center.Lon, 3)
		key = fmt.Sprintf("n|%.3f|%.3f", center.Lat, center.Lon)
	default:
		if s.photonURL == "" {
			return nil, ErrDisabled
		}
		if center != nil {
			// ~1 km cells: only a ranking bias for text search.
			center.Lat, center.Lon = round(center.Lat, 2), round(center.Lon, 2)
			key = fmt.Sprintf("q|%.2f|%.2f|%s", center.Lat, center.Lon, strings.ToLower(query))
		} else {
			key = "q|-|-|" + strings.ToLower(query)
		}
	}
	if venues, ok := s.cached(key); ok {
		return venues, nil
	}
	v, err, _ := s.flight.Do(key, func() (any, error) {
		if venues, ok := s.cached(key); ok {
			return venues, nil
		}
		// Detached from the caller: a client giving up must not waste a
		// lookup other callers are sharing, and its result is cached.
		lookupCtx := context.WithoutCancel(ctx)
		var venues []Venue
		var err error
		if query == "" {
			venues, err = s.nearby(lookupCtx, *center)
		} else {
			venues, err = s.search(lookupCtx, query, center)
		}
		if err != nil {
			if !errors.Is(err, ErrBusy) {
				s.store(key, nil, failureCacheTTL)
			}
			return nil, err
		}
		s.store(key, venues, s.cacheTTL)
		return venues, nil
	})
	if err != nil {
		return nil, err
	}
	venues, _ := v.([]Venue)
	return venues, nil
}

func (s *Searcher) nearby(ctx context.Context, center Point) ([]Venue, error) {
	if s.overpassURL == "" {
		return s.photonReverse(ctx, center)
	}
	venues, err := s.overpassNearby(ctx, center)
	if err != nil && s.photonURL != "" && !errors.Is(err, ErrBusy) {
		return s.photonReverse(ctx, center)
	}
	return venues, err
}

func (s *Searcher) overpassNearby(ctx context.Context, center Point) ([]Venue, error) {
	radius := min(firstPassRadiusMeters, s.radius)
	venues, err := s.overpassAround(ctx, center, radius)
	if err != nil {
		return nil, err
	}
	if len(venues) < widenBelow && radius < s.radius {
		wider, err := s.overpassAround(ctx, center, s.radius)
		if err == nil {
			venues = wider
		} else if len(venues) == 0 {
			return nil, err
		}
	}
	return venues, nil
}

func (s *Searcher) photonReverse(ctx context.Context, center Point) ([]Venue, error) {
	body, err := s.get(ctx, s.photonURL+"/reverse", photonReverseParams(center, s.radius))
	if err != nil {
		return nil, fmt.Errorf("photon reverse: %w", err)
	}
	venues, err := parsePhoton(body, true)
	if err != nil {
		return nil, fmt.Errorf("photon reverse: %w", err)
	}
	return rankByDistance(venues, center), nil
}

func (s *Searcher) overpassAround(ctx context.Context, center Point, radius int) ([]Venue, error) {
	body, err := s.post(ctx, s.overpassURL, url.Values{"data": {overpassQuery(center, radius, s.timeoutSeconds())}})
	if err != nil {
		return nil, fmt.Errorf("overpass: %w", err)
	}
	venues, err := parseOverpass(body)
	if err != nil {
		return nil, fmt.Errorf("overpass: %w", err)
	}
	return rankByDistance(venues, center), nil
}

func (s *Searcher) search(ctx context.Context, query string, center *Point) ([]Venue, error) {
	params := url.Values{"q": {query}, "limit": {strconv.Itoa(MaxResults)}}
	if center != nil {
		params.Set("lat", strconv.FormatFloat(center.Lat, 'f', 2, 64))
		params.Set("lon", strconv.FormatFloat(center.Lon, 'f', 2, 64))
	}
	body, err := s.get(ctx, s.photonURL+"/api", params)
	if err != nil {
		return nil, fmt.Errorf("photon: %w", err)
	}
	venues, err := parsePhoton(body, false)
	if err != nil {
		return nil, fmt.Errorf("photon: %w", err)
	}
	return dedupe(venues), nil
}

func (s *Searcher) timeoutSeconds() int {
	if s.client != nil && s.client.Timeout > 0 {
		return max(1, int(s.client.Timeout/time.Second))
	}
	return int(DefaultTimeout / time.Second)
}

func (s *Searcher) cached(key string) ([]Venue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.cache[key]
	if !ok {
		return nil, false
	}
	if !s.now().Before(e.expires) {
		delete(s.cache, key)
		return nil, false
	}
	return e.venues, true
}

func (s *Searcher) store(key string, venues []Venue, ttl time.Duration) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.cache) >= maxCacheEntries {
		for k, e := range s.cache {
			if !now.Before(e.expires) {
				delete(s.cache, k)
			}
		}
		// Still full of live entries: drop arbitrary ones (map order).
		for k := range s.cache {
			if len(s.cache) < maxCacheEntries {
				break
			}
			delete(s.cache, k)
		}
	}
	s.cache[key] = cacheEntry{venues: venues, expires: now.Add(ttl)}
}

// acquire takes an upstream slot and one unit of the per-minute budget, or
// fails with ErrBusy without waiting: a picker answered "nothing" now is
// better than one left spinning.
func (s *Searcher) acquire() (release func(), err error) {
	select {
	case s.slots <- struct{}{}:
	default:
		return nil, ErrBusy
	}
	now := s.now()
	s.mu.Lock()
	cutoff := now.Add(-time.Minute)
	kept := s.requests[:0]
	for _, t := range s.requests {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	s.requests = kept
	if len(s.requests) >= s.ratePerMin {
		s.mu.Unlock()
		<-s.slots
		return nil, ErrBusy
	}
	s.requests = append(s.requests, now)
	s.mu.Unlock()
	return func() { <-s.slots }, nil
}

func normalizeQuery(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	if utf8.RuneCountInString(q) > MaxQueryRunes {
		r := []rune(q)
		q = strings.TrimSpace(string(r[:MaxQueryRunes]))
	}
	return q
}

func validPoint(p Point) bool {
	return !math.IsNaN(p.Lat) && !math.IsNaN(p.Lon) &&
		p.Lat >= -90 && p.Lat <= 90 && p.Lon >= -180 && p.Lon <= 180 &&
		!(p.Lat == 0 && p.Lon == 0)
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// distanceMeters is the haversine great-circle distance.
func distanceMeters(a, b Point) float64 {
	const earthRadius = 6371008.8
	lat1, lat2 := a.Lat*math.Pi/180, b.Lat*math.Pi/180
	dLat := lat2 - lat1
	dLon := (b.Lon - a.Lon) * math.Pi / 180
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1)*math.Cos(lat2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earthRadius * math.Asin(math.Min(1, math.Sqrt(h)))
}

// rankByDistance sorts venues nearest first, drops near-duplicates (the same
// place mapped as both a node and a building outline) and caps the list.
func rankByDistance(venues []Venue, center Point) []Venue {
	sort.SliceStable(venues, func(i, j int) bool {
		return distanceMeters(center, Point{venues[i].Lat, venues[i].Lon}) <
			distanceMeters(center, Point{venues[j].Lat, venues[j].Lon})
	})
	return dedupe(venues)
}

func dedupe(venues []Venue) []Venue {
	const sameSpotMeters = 60
	out := make([]Venue, 0, min(len(venues), MaxResults))
	seenID := make(map[string]bool, len(venues))
	for _, v := range venues {
		if seenID[v.ID] {
			continue
		}
		dup := false
		for _, kept := range out {
			if strings.EqualFold(kept.Title, v.Title) &&
				distanceMeters(Point{kept.Lat, kept.Lon}, Point{v.Lat, v.Lon}) < sameSpotMeters {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		seenID[v.ID] = true
		out = append(out, v)
		if len(out) == MaxResults {
			break
		}
	}
	return out
}
