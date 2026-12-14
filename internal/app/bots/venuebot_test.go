package bots

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
	"telesrv/internal/venuesearch"
)

type fakeVenueSearcher struct {
	venues []venuesearch.Venue
	err    error
	calls  int
	query  string
	at     *venuesearch.Point
}

func (f *fakeVenueSearcher) Find(_ context.Context, query string, at *venuesearch.Point) ([]venuesearch.Venue, error) {
	f.calls++
	f.query, f.at = query, at
	return f.venues, f.err
}

func TestVenueBotAnswersNearbyVenues(t *testing.T) {
	search := &fakeVenueSearcher{venues: []venuesearch.Venue{
		{ID: "node/1", Title: "Coffee Lab", Address: "Khreshchatyk 1", Type: "food/coffeeshop", Lat: 50.45, Lon: 30.52},
		{ID: "node/1", Title: "Duplicate id", Lat: 50.45, Lon: 30.52},
		{ID: "way/2", Title: "Park", Lat: 50.46, Lon: 30.53},
	}}
	svc := NewService(nil, nil, nil, WithVenueSearch(search, nil, 0))
	if !svc.HandlesInlineBot(domain.VenueBotUserID) || !svc.HandlesInlineBot(domain.GifBotUserID) {
		t.Fatal("@geo and @gif must both be in-process inline bots")
	}
	got, handled, err := svc.OnInlineQuery(context.Background(), domain.VenueBotUserID, 42, "", "", &domain.MessageGeoPoint{Lat: 50.4501, Long: 30.5234})
	if err != nil || !handled {
		t.Fatalf("OnInlineQuery handled=%v err=%v", handled, err)
	}
	if search.at == nil || search.at.Lat != 50.4501 || search.at.Lon != 30.5234 || search.query != "" {
		t.Fatalf("searcher got query=%q at=%+v", search.query, search.at)
	}
	if len(got.Results) != 2 {
		t.Fatalf("results = %+v", got.Results)
	}
	r := got.Results[0]
	if r.ID != "node/1" || r.Type != "venue" || r.Title != "Coffee Lab" || r.Description != "Khreshchatyk 1" {
		t.Fatalf("result = %+v", r)
	}
	v := r.Media.Venue
	if r.Media.Kind != domain.MessageMediaKindVenue || v == nil || v.Provider != venuesearch.Provider || v.VenueID != "node/1" ||
		v.VenueType != "food/coffeeshop" || v.Geo.Lat != 50.45 || v.Geo.AccessHash == 0 {
		t.Fatalf("venue = %+v", v)
	}
	if got.Results[1].Media.Venue.VenueType != "building/default" {
		t.Fatalf("missing type must fall back: %+v", got.Results[1].Media.Venue)
	}
}

func TestVenueBotNeverFailsThePicker(t *testing.T) {
	ctx := context.Background()
	geo := &domain.MessageGeoPoint{Lat: 1, Long: 1}
	// No searcher configured.
	if got, handled, err := NewService(nil, nil, nil).OnInlineQuery(ctx, domain.VenueBotUserID, 42, "", "", geo); err != nil || !handled || len(got.Results) != 0 {
		t.Fatalf("unconfigured: %+v %v %v", got, handled, err)
	}
	// Upstream failure.
	failing := &fakeVenueSearcher{err: errors.New("overpass down")}
	svc := NewService(nil, nil, nil, WithVenueSearch(failing, nil, 0))
	if got, handled, err := svc.OnInlineQuery(ctx, domain.VenueBotUserID, 42, "cafe", "", geo); err != nil || !handled || len(got.Results) != 0 {
		t.Fatalf("failure: %+v %v %v", got, handled, err)
	}
	// Paging is not supported: a next-page request gets nothing, without a lookup.
	if got, _, err := svc.OnInlineQuery(ctx, domain.VenueBotUserID, 42, "cafe", "50", geo); err != nil || len(got.Results) != 0 || failing.calls != 1 {
		t.Fatalf("offset: %+v %v calls=%d", got, err, failing.calls)
	}
	// Per-user rate limit.
	limited := &fakeVenueSearcher{venues: []venuesearch.Venue{{ID: "node/1", Title: "A"}}}
	svc = NewService(nil, nil, nil, WithVenueSearch(limited, memory.NewRateLimiter(), 1))
	if got, _, _ := svc.OnInlineQuery(ctx, domain.VenueBotUserID, 42, "", "", geo); len(got.Results) != 1 {
		t.Fatalf("first lookup: %+v", got)
	}
	if got, handled, err := svc.OnInlineQuery(ctx, domain.VenueBotUserID, 42, "", "", geo); err != nil || !handled || len(got.Results) != 0 || limited.calls != 1 {
		t.Fatalf("over limit: %+v %v %v calls=%d", got, handled, err, limited.calls)
	}
	if got, _, _ := svc.OnInlineQuery(ctx, domain.VenueBotUserID, 43, "", "", geo); len(got.Results) != 1 {
		t.Fatalf("other user: %+v", got)
	}
}
