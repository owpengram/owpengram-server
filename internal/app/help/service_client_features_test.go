package help

import (
	"context"
	"encoding/json"
	"testing"
)

// TestAppConfigClientFeatures checks TELESRV_NEWS_ENABLED and
// TELESRV_WALLET_ENABLED: news_feed and wallet_available are always sent
// (layer 235+ clients treat a missing news_feed as enabled), and every
// combination has its own hash so a toggle is never answered notModified.
func TestAppConfigClientFeatures(t *testing.T) {
	cases := []struct {
		news, wallet bool
		wantNews     string
	}{
		{false, false, "disabled"},
		{true, false, "enabled"},
		{false, true, "disabled"},
		{true, true, "enabled"},
	}
	hashes := map[int]bool{}
	for _, tc := range cases {
		svc := NewService(nil, nil, WithClientFeatures(tc.news, tc.wallet))
		cfg, notModified, err := svc.GetAppConfig(context.Background(), 0, 0)
		if err != nil || notModified {
			t.Fatalf("news=%v wallet=%v: GetAppConfig notModified=%v err=%v", tc.news, tc.wallet, notModified, err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(cfg.JSON, &decoded); err != nil {
			t.Fatalf("news=%v wallet=%v: app config json invalid: %v", tc.news, tc.wallet, err)
		}
		if got := decoded["news_feed"]; got != tc.wantNews {
			t.Fatalf("news=%v wallet=%v: news_feed = %v, want %q", tc.news, tc.wallet, got, tc.wantNews)
		}
		if got, ok := decoded["wallet_available"].(bool); !ok || got != tc.wallet {
			t.Fatalf("news=%v wallet=%v: wallet_available = %v, want %v", tc.news, tc.wallet, decoded["wallet_available"], tc.wallet)
		}
		if _, ok := decoded["premium_bot_username"]; !ok {
			t.Fatalf("news=%v wallet=%v: base keys lost in the overlay", tc.news, tc.wallet)
		}
		if hashes[cfg.Hash] {
			t.Fatalf("news=%v wallet=%v: hash %d shared with another feature state", tc.news, tc.wallet, cfg.Hash)
		}
		hashes[cfg.Hash] = true
		if !tc.news && !tc.wallet && cfg.Hash != defaultAppConfigHash {
			t.Fatalf("all features off: hash = %d, want defaultAppConfigHash %d", cfg.Hash, defaultAppConfigHash)
		}
	}
}
