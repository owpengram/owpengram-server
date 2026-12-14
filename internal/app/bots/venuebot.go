package bots

import (
	"context"
	"hash/fnv"
	"strconv"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/venuesearch"
)

// venueSearcher is the place lookup behind @geo (venuesearch.Searcher).
type venueSearcher interface {
	Find(ctx context.Context, query string, at *venuesearch.Point) ([]venuesearch.Venue, error)
}

// Venue field caps, mirroring what messages.sendMedia accepts for
// inputMediaVenue (rpc maxVenue*Length), so a picked result always sends.
const (
	maxVenueTitleRunes   = 256
	maxVenueAddressRunes = 512
	// venueResultsCacheTime is the cache_time sent with results.
	venueResultsCacheTime = 300
)

// WithVenueSearch wires the @geo venue search. limiter/perMinute bound how
// many lookups one user may make per minute (nil limiter or perMinute<=0
// means unlimited); over the limit the picker simply gets no places.
func WithVenueSearch(searcher venueSearcher, limiter store.RateLimiter, perMinute int) Option {
	return func(s *Service) {
		if searcher == nil {
			return
		}
		s.venues = searcher
		if limiter != nil && perMinute > 0 {
			s.venueLimiter = limiter
			s.venueRatePerMin = perMinute
		}
	}
}

// onVenueInlineQuery answers the location picker's venue lookup: an empty
// query lists places around geo, a text query searches by name/address.
//
// It never fails the RPC: an unconfigured search, a user over the rate
// limit, an upstream error or timeout all answer an empty result set, which
// the picker shows as "no places" while still letting the user send a plain
// pin. An RPC error would instead leave some clients' pickers spinning.
// Paging is not supported: one lookup returns everything (at most 50).
func (s *Service) onVenueInlineQuery(ctx context.Context, userID int64, query, offset string, geo *domain.MessageGeoPoint) (domain.BotInlineResults, bool, error) {
	empty := domain.BotInlineResults{CacheTime: venueResultsCacheTime}
	if s.venues == nil || offset != "" {
		return empty, true, nil
	}
	if s.venueLimiter != nil {
		allowed, _, err := s.venueLimiter.Allow(ctx, "venue_search:"+strconv.FormatInt(userID, 10), s.venueRatePerMin, time.Minute)
		if err == nil && !allowed {
			return empty, true, nil
		}
	}
	var at *venuesearch.Point
	if geo != nil {
		at = &venuesearch.Point{Lat: geo.Lat, Lon: geo.Long}
	}
	venues, err := s.venues.Find(ctx, query, at)
	if err != nil {
		if s.log != nil {
			s.log.Warn("venue search failed", zap.Int64("user_id", userID), zap.Bool("text_query", query != ""), zap.Error(err))
		}
		return empty, true, nil
	}
	results := venueInlineResults(venues)
	return domain.BotInlineResults{CacheTime: venueResultsCacheTime, Results: results}, true, nil
}

// venueInlineResults turns venues into inline results whose send_message is a
// botInlineMessageMediaVenue: iOS reads the picker list straight from those
// (ChatContextResult .mapLocation with a venue), and picking one sends it as
// a venue message.
func venueInlineResults(venues []venuesearch.Venue) []domain.BotInlineResult {
	n := min(len(venues), domain.MaxBotInlineResults)
	out := make([]domain.BotInlineResult, 0, n)
	seen := make(map[string]bool, n)
	for _, v := range venues[:n] {
		if v.ID == "" || v.Title == "" || seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		title := truncateRunes(v.Title, maxVenueTitleRunes)
		address := truncateRunes(v.Address, maxVenueAddressRunes)
		venueType := v.Type
		if venueType == "" {
			venueType = "building/default"
		}
		out = append(out, domain.BotInlineResult{
			ID:          v.ID,
			Type:        "venue",
			Title:       title,
			Description: address,
			Media: &domain.MessageMedia{Kind: domain.MessageMediaKindVenue, Venue: &domain.MessageVenue{
				Geo:       domain.MessageGeoPoint{Lat: v.Lat, Long: v.Lon, AccessHash: venueGeoAccessHash(v.ID)},
				Title:     title,
				Address:   address,
				Provider:  venuesearch.Provider,
				VenueID:   v.ID,
				VenueType: venueType,
			}},
		})
	}
	return out
}

// venueGeoAccessHash is a stable, non-zero geo access_hash per venue (clients
// echo it back in upload.getWebFile map-preview requests).
func venueGeoAccessHash(id string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("venue:" + id))
	v := int64(h.Sum64() & 0x7fffffffffffffff)
	if v == 0 {
		v = 1
	}
	return v
}
