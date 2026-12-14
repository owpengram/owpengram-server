package help

import (
	"context"
	"encoding/json"
	"testing"

	"telesrv/internal/domain"
)

// TestAppConfigAdvertisesVenueSearchBot: the iOS story location sticker asks
// the bot named by stories_venue_search_username (default "foursquare"), so
// the key must name the built-in @geo, the same bot help.getConfig sends as
// venue_search_username.
func TestAppConfigAdvertisesVenueSearchBot(t *testing.T) {
	cfg, _, err := NewService(nil, nil).GetAppConfig(context.Background(), 0, 0)
	if err != nil {
		t.Fatalf("GetAppConfig: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(cfg.JSON, &decoded); err != nil {
		t.Fatalf("app config json invalid: %v", err)
	}
	if got := decoded["stories_venue_search_username"]; got != domain.VenueBotUsername {
		t.Fatalf("stories_venue_search_username = %v, want %q", got, domain.VenueBotUsername)
	}
}
