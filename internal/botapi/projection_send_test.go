package botapi

import (
	"testing"

	"telesrv/internal/domain"
)

// Message fields set by the send options: venue also carries location,
// has_media_spoiler, show_caption_above_media and link_preview_options.
func TestProjectionOfSendFeatures(t *testing.T) {
	geo := domain.MessageGeoPoint{Lat: 1, Long: 2}
	venue := apiMessage(domain.Message{ID: 1, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2}, Media: &domain.MessageMedia{
		Kind: domain.MessageMediaKindVenue, Venue: &domain.MessageVenue{Geo: geo, Title: "T", Address: "A"},
	}}, nil)
	if _, ok := venue["location"]; !ok {
		t.Fatalf("venue projection = %+v, want location too", venue)
	}
	photo := apiMessage(domain.Message{ID: 1, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2}, Body: "cap", Media: &domain.MessageMedia{
		Kind: domain.MessageMediaKindPhoto, Spoiler: true, InvertMedia: true,
		Photo: &domain.Photo{ID: 5, Sizes: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "x", W: 10, H: 10, Size: 3}}},
	}}, nil)
	if photo["has_media_spoiler"] != true || photo["show_caption_above_media"] != true {
		t.Fatalf("photo projection = %+v", photo)
	}
	preview := apiMessage(domain.Message{ID: 1, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2}, Body: "https://example.com", Media: &domain.MessageMedia{
		Kind: domain.MessageMediaKindWebPage, InvertMedia: true,
		WebPage: &domain.MessageWebPage{URL: "https://example.com", ForceLargeMedia: true},
	}}, nil)
	options, _ := preview["link_preview_options"].(map[string]any)
	if options["url"] != "https://example.com" || options["prefer_large_media"] != true || options["show_above_text"] != true {
		t.Fatalf("link_preview_options = %+v", preview["link_preview_options"])
	}
	if _, ok := preview["show_caption_above_media"]; ok {
		t.Fatalf("a link preview message got show_caption_above_media: %+v", preview)
	}
}
