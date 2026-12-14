package venuesearch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const overpassFixture = `{"elements":[
 {"type":"node","id":11,"lat":50.4505,"lon":30.5235,"tags":{"name":"Far Cafe","amenity":"cafe","addr:street":"Khreshchatyk","addr:housenumber":"22","addr:city":"Kyiv"}},
 {"type":"node","id":12,"lat":50.4501,"lon":30.5234,"tags":{"name":"Pizza Place","amenity":"restaurant","cuisine":"pizza;italian"}},
 {"type":"way","id":13,"center":{"lat":50.4502,"lon":30.5236},"tags":{"name":"Silpo","shop":"supermarket","addr:street":"Main St","addr:housenumber":"5","addr:country":"US"}},
 {"type":"way","id":14,"center":{"lat":50.45011,"lon":30.52341},"tags":{"name":"Pizza Place","building":"yes","amenity":"restaurant"}},
 {"type":"node","id":15,"lat":50.4503,"lon":30.5233,"tags":{"amenity":"bench"}},
 {"type":"relation","id":16,"center":{"lat":50.4504,"lon":30.5232},"tags":{"name":"St. Sophia","amenity":"place_of_worship","religion":"christian","tourism":"attraction"}}
]}`

const photonFixture = `{"type":"FeatureCollection","features":[
 {"type":"Feature","geometry":{"type":"Point","coordinates":[30.5234,50.4501]},"properties":{"osm_id":21,"osm_type":"N","osm_key":"amenity","osm_value":"cafe","name":"Coffee Lab","street":"Khreshchatyk","housenumber":"1","city":"Kyiv","countrycode":"UA","country":"Ukraine"}},
 {"type":"Feature","geometry":{"type":"Point","coordinates":[30.52,50.45]},"properties":{"osm_id":22,"osm_type":"W","osm_key":"building","osm_value":"house","street":"Lva Tolstoho","housenumber":"7","city":"Kyiv","countrycode":"UA","country":"Ukraine"}},
 {"type":"Feature","geometry":{"type":"Point","coordinates":[30.52,50.45]},"properties":{"osm_id":23,"osm_type":"R","osm_key":"place","osm_value":"city","name":"Kyiv","state":"Kyiv","country":"Ukraine"}},
 {"type":"Feature","geometry":{"type":"Point","coordinates":[30.52]},"properties":{"osm_id":24,"osm_type":"N","name":"Broken"}}
]}`

func TestParseOverpassRanksDedupesAndMaps(t *testing.T) {
	venues, err := parseOverpass([]byte(overpassFixture))
	if err != nil {
		t.Fatal(err)
	}
	ranked := rankByDistance(venues, Point{50.4501, 30.5234})
	got := map[string]Venue{}
	var order []string
	for _, v := range ranked {
		got[v.ID] = v
		order = append(order, v.ID)
	}
	if order[0] != "node/12" {
		t.Fatalf("nearest first: order = %v", order)
	}
	if _, dup := got["way/14"]; dup {
		t.Fatalf("same-name place a few metres away must be deduped: %v", order)
	}
	if _, bench := got["node/15"]; bench {
		t.Fatal("unnamed objects must be dropped")
	}
	if v := got["node/12"]; v.Type != "food/pizza" || v.Address != "Restaurant" {
		t.Fatalf("pizza = %+v", v)
	}
	if v := got["node/11"]; v.Type != "food/cafe" || v.Address != "Khreshchatyk 22, Kyiv" {
		t.Fatalf("cafe = %+v", v)
	}
	if v := got["way/13"]; v.Type != "shops/food_grocery" || v.Address != "5 Main St" || v.Lat != 50.4502 {
		t.Fatalf("supermarket = %+v", v)
	}
	if v := got["relation/16"]; v.Type != "building/religious_church" {
		t.Fatalf("church = %+v", v)
	}
}

func TestParsePhoton(t *testing.T) {
	named, err := parsePhoton([]byte(photonFixture), true)
	if err != nil || len(named) != 2 || named[0].ID != "node/21" || named[1].ID != "relation/23" {
		t.Fatalf("named only = %+v, %v", named, err)
	}
	venues, err := parsePhoton([]byte(photonFixture), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(venues) != 3 {
		t.Fatalf("venues = %+v", venues)
	}
	if v := venues[0]; v.ID != "node/21" || v.Title != "Coffee Lab" || v.Address != "Khreshchatyk 1, Kyiv" || v.Type != "food/cafe" || v.Lat != 50.4501 || v.Lon != 30.5234 {
		t.Fatalf("cafe = %+v", v)
	}
	if v := venues[1]; v.ID != "way/22" || v.Title != "Lva Tolstoho 7" || v.Address != "Kyiv, Ukraine" || v.Type != "building/home" {
		t.Fatalf("address hit = %+v", v)
	}
	if v := venues[2]; v.Title != "Kyiv" || v.Address != "Kyiv, Ukraine" {
		t.Fatalf("city = %+v", v)
	}
}

func TestVenueTypeFallbacks(t *testing.T) {
	for _, tc := range []struct {
		tags map[string]string
		want string
	}{
		{map[string]string{"shop": "something_new"}, "shops/default"},
		{map[string]string{"amenity": "something_new"}, "building/default"},
		{map[string]string{"tourism": "hotel", "amenity": "restaurant"}, "travel/hotel"},
		{map[string]string{"tourism": "museum", "museum": "art"}, "arts_entertainment/museum_art"},
		{map[string]string{"railway": "station", "station": "subway"}, "travel/subway"},
		{map[string]string{"leisure": "park"}, "parks_outdoors/park"},
		{map[string]string{"historic": "castle"}, "arts_entertainment/historicsite"},
		{map[string]string{}, "building/default"},
	} {
		if got := VenueType(tc.tags); got != tc.want {
			t.Errorf("VenueType(%v) = %q, want %q", tc.tags, got, tc.want)
		}
	}
}

func newTestSearcher(t *testing.T, handler http.HandlerFunc, cfg Config) (*Searcher, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "OwpenGram-Server/") {
			t.Errorf("User-Agent = %q", ua)
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	if cfg.OverpassURL == "test" {
		cfg.OverpassURL = srv.URL + "/api/interpreter"
	}
	if cfg.PhotonURL == "" {
		cfg.PhotonURL = srv.URL
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s, &calls
}

func TestFindNearbyQueriesOverpassAndCaches(t *testing.T) {
	var lastQuery string
	s, calls := newTestSearcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/interpreter" {
			t.Errorf("nearby request = %s %s", r.Method, r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		lastQuery = string(body)
		_, _ = io.WriteString(w, overpassFixture)
	}, Config{OverpassURL: "test", RadiusMeters: 1000})
	at := &Point{50.45012, 30.52344}
	venues, err := s.Find(context.Background(), "", at)
	if err != nil {
		t.Fatal(err)
	}
	// Fewer than widenBelow results on the 250 m pass: widened to 1000 m.
	if calls.Load() != 2 || len(venues) != 4 {
		t.Fatalf("calls = %d, venues = %d", calls.Load(), len(venues))
	}
	if !strings.Contains(lastQuery, "around%3A1000%2C50.450000%2C30.523000") {
		t.Fatalf("overpass query = %s", lastQuery)
	}
	// Same ~110 m cell: served from cache.
	if _, err := s.Find(context.Background(), "", &Point{50.45009, 30.52301}); err != nil || calls.Load() != 2 {
		t.Fatalf("cached lookup: calls = %d err = %v", calls.Load(), err)
	}
	if venues, err := s.Find(context.Background(), "", nil); err != nil || venues != nil {
		t.Fatalf("nearby without a location = %v, %v", venues, err)
	}
}

func TestFindNearbyUsesPhotonReverse(t *testing.T) {
	s, calls := newTestSearcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/reverse" {
			t.Errorf("nearby request = %s %s", r.Method, r.URL.Path)
		}
		q := r.URL.Query()
		tags := strings.Join(q["osm_tag"], ",")
		if q.Get("lat") != "50.450000" || q.Get("lon") != "30.523000" || q.Get("radius") != "1" || q.Get("limit") != "50" ||
			!strings.Contains(tags, "amenity,") || !strings.Contains(tags, "!amenity:atm") || !strings.Contains(tags, "railway:station") {
			t.Errorf("photon reverse params = %v", q)
		}
		_, _ = io.WriteString(w, photonFixture)
	}, Config{})
	venues, err := s.Find(context.Background(), "", &Point{50.45012, 30.52344})
	if err != nil || calls.Load() != 1 {
		t.Fatalf("err = %v calls = %d", err, calls.Load())
	}
	// Bare address hits are dropped from a nearby list; nearest first.
	if len(venues) != 2 || venues[0].ID != "node/21" || venues[1].ID != "relation/23" {
		t.Fatalf("venues = %+v", venues)
	}
}

func TestFindNearbyFallsBackFromOverpassToPhoton(t *testing.T) {
	s, calls := newTestSearcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/interpreter" {
			http.Error(w, "gateway timeout", http.StatusGatewayTimeout)
			return
		}
		_, _ = io.WriteString(w, photonFixture)
	}, Config{OverpassURL: "test"})
	venues, err := s.Find(context.Background(), "", &Point{50.45, 30.52})
	if err != nil || len(venues) != 2 || calls.Load() != 2 {
		t.Fatalf("venues = %d err = %v calls = %d", len(venues), err, calls.Load())
	}
}

func TestFindTextQueriesPhoton(t *testing.T) {
	s, calls := newTestSearcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api" {
			t.Errorf("search request = %s %s", r.Method, r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("q") != "coffee lab" || q.Get("lat") != "50.45" || q.Get("lon") != "30.52" {
			t.Errorf("photon params = %v", q)
		}
		_, _ = io.WriteString(w, photonFixture)
	}, Config{})
	venues, err := s.Find(context.Background(), "  coffee   lab ", &Point{50.4501, 30.5234})
	if err != nil || len(venues) != 3 || calls.Load() != 1 {
		t.Fatalf("venues = %d err = %v calls = %d", len(venues), err, calls.Load())
	}
	if _, err := s.Find(context.Background(), "Coffee Lab", &Point{50.4502, 30.5231}); err != nil || calls.Load() != 1 {
		t.Fatalf("case-insensitive cache: calls = %d err = %v", calls.Load(), err)
	}
}

func TestFindUpstreamFailureIsErrorAndBrieflyCached(t *testing.T) {
	s, calls := newTestSearcher(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "busy", http.StatusTooManyRequests)
	}, Config{})
	if _, err := s.Find(context.Background(), "x", &Point{1, 1}); err == nil {
		t.Fatal("upstream 429 must be an error")
	}
	if venues, err := s.Find(context.Background(), "x", &Point{1, 1}); err != nil || venues != nil || calls.Load() != 1 {
		t.Fatalf("failure cache: venues=%v err=%v calls=%d", venues, err, calls.Load())
	}
}

func TestFindRespectsUpstreamBudget(t *testing.T) {
	now := time.Unix(1000, 0)
	s, calls := newTestSearcher(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, photonFixture)
	}, Config{UpstreamRatePerMin: 2, Now: func() time.Time { return now }})
	for _, q := range []string{"a", "b"} {
		if _, err := s.Find(context.Background(), q, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Find(context.Background(), "c", nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("over budget: err = %v", err)
	}
	now = now.Add(61 * time.Second)
	if _, err := s.Find(context.Background(), "c", nil); err != nil || calls.Load() != 3 {
		t.Fatalf("after a minute: err = %v calls = %d", err, calls.Load())
	}
}

func TestFindDisabledSources(t *testing.T) {
	s, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Find(context.Background(), "", &Point{1, 1}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("nearby err = %v", err)
	}
	if _, err := s.Find(context.Background(), "x", nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("search err = %v", err)
	}
	if _, err := New(Config{OverpassURL: "ftp://x"}); err == nil {
		t.Fatal("non-http endpoint accepted")
	}
}

// TestLiveOpenStreetMap hits the public Photon instance. It is
// skipped unless VENUESEARCH_LIVE=1, so the default test run never touches
// the network.
func TestLiveOpenStreetMap(t *testing.T) {
	if os.Getenv("VENUESEARCH_LIVE") != "1" {
		t.Skip("set VENUESEARCH_LIVE=1 to query the public Photon instance")
	}
	// VENUESEARCH_LIVE_OVERPASS optionally points nearby lists at an
	// Overpass instance instead of Photon /reverse.
	s, err := New(Config{PhotonURL: DefaultPhotonURL, OverpassURL: os.Getenv("VENUESEARCH_LIVE_OVERPASS"), Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	at := &Point{50.4501, 30.5234} // Kyiv, Maidan Nezalezhnosti
	nearby, err := s.Find(context.Background(), "", at)
	if err != nil {
		t.Fatalf("nearby: %v", err)
	}
	t.Logf("nearby: %d venues", len(nearby))
	for i, v := range nearby {
		if i < 10 {
			t.Logf("  %s %q %q %s %.5f,%.5f", v.ID, v.Title, v.Address, v.Type, v.Lat, v.Lon)
		}
	}
	if len(nearby) == 0 {
		t.Fatal("no nearby venues in central Kyiv")
	}
	found, err := s.Find(context.Background(), "coffee", at)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	t.Logf("search: %d venues", len(found))
	for i, v := range found {
		if i < 10 {
			t.Logf("  %s %q %q %s", v.ID, v.Title, v.Address, v.Type)
		}
	}
	if len(found) == 0 {
		t.Fatal("no search results")
	}
}
