package config

import (
	"strings"
	"testing"

	"telesrv/internal/maptiles"
)

func TestLoadMapTileDefaults(t *testing.T) {
	disableDefaultConfigFile(t)
	// Prod's .env has the key with an empty value: that must mean the default,
	// not the working directory.
	t.Setenv("TELESRV_MAPTILE_CACHE_DIR", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MapTileCacheDir != "data/maptiles" {
		t.Fatalf("MapTileCacheDir = %q", cfg.MapTileCacheDir)
	}
	if !cfg.MapTilesEnabled || cfg.MapTileUpstream != maptiles.DefaultUpstream || cfg.MapTileCacheDays != 30 ||
		cfg.MapTileCacheMaxMB != 2048 || cfg.MapTilePublicURL != "" || cfg.MapTileAttribution != maptiles.DefaultAttribution {
		t.Fatalf("map tile defaults: %+v", []any{cfg.MapTilesEnabled, cfg.MapTileUpstream, cfg.MapTileCacheDays, cfg.MapTileCacheMaxMB, cfg.MapTilePublicURL, cfg.MapTileAttribution})
	}
	t.Setenv("TELESRV_MAPTILE_CACHE_DIR", "   ")
	if cfg, err = Load(); err != nil || cfg.MapTileCacheDir != "data/maptiles" {
		t.Fatalf("blank cache dir: %q, %v", cfg.MapTileCacheDir, err)
	}
}

func TestLoadRejectsInvalidMapTileConfig(t *testing.T) {
	cases := []struct{ key, value, want string }{
		{"TELESRV_MAP_TILE_UPSTREAM", "https://tile.example/{z}/{x}.png", "TELESRV_MAP_TILE_UPSTREAM"},
		{"TELESRV_MAP_TILE_CACHE_DAYS", "3", "TELESRV_MAP_TILE_CACHE_DAYS"},
		{"TELESRV_MAP_TILE_CACHE_MAX_MB", "1", "TELESRV_MAP_TILE_CACHE_MAX_MB"},
		{"TELESRV_MAP_TILE_PUBLIC_URL", "me.example/maptiles", "TELESRV_MAP_TILE_PUBLIC_URL"},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			disableDefaultConfigFile(t)
			t.Setenv(tc.key, tc.value)
			if _, err := loadStrict(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want %s", err, tc.want)
			}
			// Disabled tiles do not validate their settings.
			t.Setenv("TELESRV_MAP_TILES_ENABLED", "false")
			if _, err := loadStrict(); err != nil {
				t.Fatalf("disabled: %v", err)
			}
		})
	}
}
