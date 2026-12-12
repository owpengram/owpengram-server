package help

import (
	"context"
	"encoding/json"
	"testing"
)

// TestAppConfigPublicChannelsLimits: channels_public_limit_default/_premium
// advertise the limits the server enforces (TELESRV_PUBLIC_CHANNELS_LIMIT_*):
// 5/10 by default, the configured values otherwise, with a different hash so
// cached clients refetch.
func TestAppConfigPublicChannelsLimits(t *testing.T) {
	read := func(svc *Service) (map[string]any, int) {
		t.Helper()
		cfg, _, err := svc.GetAppConfig(context.Background(), 0, 0)
		if err != nil {
			t.Fatalf("GetAppConfig: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(cfg.JSON, &decoded); err != nil {
			t.Fatalf("app config json invalid: %v", err)
		}
		return decoded, cfg.Hash
	}
	base, baseHash := read(NewService(nil, nil))
	if base["channels_public_limit_default"] != float64(5) || base["channels_public_limit_premium"] != float64(10) {
		t.Fatalf("default limits = %v/%v, want 5/10", base["channels_public_limit_default"], base["channels_public_limit_premium"])
	}
	same, sameHash := read(NewService(nil, nil, WithPublicChannelsLimits(5, 10)))
	if same["channels_public_limit_default"] != float64(5) || sameHash != baseHash {
		t.Fatalf("explicit 5/10: limits %v, hash %d vs %d", same["channels_public_limit_default"], sameHash, baseHash)
	}
	custom, customHash := read(NewService(nil, nil, WithPublicChannelsLimits(3, 7)))
	if custom["channels_public_limit_default"] != float64(3) || custom["channels_public_limit_premium"] != float64(7) {
		t.Fatalf("custom limits = %v/%v, want 3/7", custom["channels_public_limit_default"], custom["channels_public_limit_premium"])
	}
	if customHash == baseHash {
		t.Fatalf("custom limits kept the default hash %d", baseHash)
	}
	if _, ok := custom["premium_bot_username"]; !ok {
		t.Fatal("base keys lost in the overlay")
	}
}
