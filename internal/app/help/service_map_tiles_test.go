package help

import (
	"context"
	"encoding/json"
	"testing"
)

// TestAppConfigMapTiles: owpengram_map_tile_url / owpengram_map_attribution are
// sent only when the server advertises a tile URL, and change the hash so
// cached clients refetch.
func TestAppConfigMapTiles(t *testing.T) {
	read := func(svc *Service, userID int64) (map[string]any, int) {
		t.Helper()
		cfg, _, err := svc.GetAppConfig(context.Background(), userID, 0)
		if err != nil {
			t.Fatalf("GetAppConfig: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(cfg.JSON, &decoded); err != nil {
			t.Fatalf("app config json invalid: %v", err)
		}
		return decoded, cfg.Hash
	}
	base, baseHash := read(NewService(nil, nil), 0)
	if _, ok := base[MapTileURLKey]; ok {
		t.Fatal("tile URL sent without configuration")
	}
	if _, ok := base[MapAttributionKey]; ok {
		t.Fatal("attribution sent without a tile URL")
	}
	off, offHash := read(NewService(nil, nil, WithMapTiles("", "© OpenStreetMap contributors")), 0)
	if _, ok := off[MapTileURLKey]; ok || offHash != baseHash {
		t.Fatal("empty tile URL must leave the config untouched")
	}
	if _, ok := off[MapAttributionKey]; ok {
		t.Fatal("attribution sent without a tile URL")
	}

	const tileURL = "https://me.owpengram.org/maptiles/{z}/{x}/{y}.png"
	on, onHash := read(NewService(nil, nil, WithMapTiles(tileURL, "© OpenStreetMap contributors")), 0)
	if on[MapTileURLKey] != tileURL {
		t.Fatalf("%s = %v", MapTileURLKey, on[MapTileURLKey])
	}
	if on[MapAttributionKey] != "© OpenStreetMap contributors" {
		t.Fatalf("%s = %v", MapAttributionKey, on[MapAttributionKey])
	}
	if onHash == baseHash {
		t.Fatal("tile keys must change the app config hash")
	}
	if _, ok := on["premium_bot_username"]; !ok {
		t.Fatal("base keys lost in the overlay")
	}
	other, otherHash := read(NewService(nil, nil, WithMapTiles("https://other.example/maptiles/{z}/{x}/{y}.png", "© OpenStreetMap contributors")), 0)
	if other[MapTileURLKey] == tileURL || otherHash == onHash {
		t.Fatal("a different tile URL must give a different hash")
	}
	// The per-account overlay keeps the keys.
	acct, _ := read(NewService(nil, nil, WithMapTiles(tileURL, "© OpenStreetMap contributors"), WithAccountUsers(nil)), 42)
	if acct[MapTileURLKey] != tileURL {
		t.Fatal("tile URL lost for a signed-in account")
	}
}
