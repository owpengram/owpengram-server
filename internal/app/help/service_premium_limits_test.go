package help

import (
	"context"
	"encoding/json"
	"testing"

	"telesrv/internal/domain"
)

func readAppConfig(t *testing.T, svc *Service) (map[string]any, int) {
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

// TestAppConfigAdvertisesDefaultPremiumLimits: with no configured limits the
// app config carries the code defaults of every enforced two-tier limit,
// and the base JSON literal already matches them (so the default hash is
// stable and no overlay is needed).
func TestAppConfigAdvertisesDefaultPremiumLimits(t *testing.T) {
	want := map[string]float64{
		"upload_max_fileparts_default":        512,  // 256 MB / 512 KB
		"upload_max_fileparts_premium":        2048, // 1 GB / 512 KB
		"channels_limit_default":              500,
		"channels_limit_premium":              1000,
		"channels_public_limit_default":       5,
		"channels_public_limit_premium":       20,
		"dialog_filters_limit_default":        10,
		"dialog_filters_limit_premium":        30,
		"dialog_filters_chats_limit_default":  100,
		"dialog_filters_chats_limit_premium":  200,
		"caption_length_limit_default":        1024,
		"caption_length_limit_premium":        4096,
		"saved_gifs_limit_default":            200,
		"saved_gifs_limit_premium":            400,
		"stickers_faved_limit_default":        5,
		"stickers_faved_limit_premium":        10,
		"dialogs_pinned_limit_default":        5,
		"dialogs_pinned_limit_premium":        10,
		"dialogs_folder_pinned_limit_default": 100,
		"dialogs_folder_pinned_limit_premium": 200,
		"saved_dialogs_pinned_limit_default":  5,
		"saved_dialogs_pinned_limit_premium":  100,
		"about_length_limit_default":          70,
		"about_length_limit_premium":          140,
	}
	decoded, hash := readAppConfig(t, NewService(nil, nil))
	for key, value := range want {
		if decoded[key] != value {
			t.Errorf("appConfig[%q] = %v, want %v", key, decoded[key], value)
		}
	}
	if hash != defaultAppConfigHash {
		t.Fatalf("hash = %d, want defaultAppConfigHash %d (base literal must match the default limits)", hash, defaultAppConfigHash)
	}
	explicit, explicitHash := readAppConfig(t, NewService(nil, nil, WithPremiumLimits(domain.DefaultPremiumLimits())))
	if explicitHash != hash || explicit["channels_limit_premium"] != float64(1000) {
		t.Fatalf("explicit default limits changed the config: hash %d vs %d", explicitHash, hash)
	}
	for _, item := range domain.DefaultPremiumLimits().AppConfigValues() {
		if decoded[item.Key] != float64(item.Value) {
			t.Errorf("appConfig[%q] = %v, want AppConfigValues %d", item.Key, decoded[item.Key], item.Value)
		}
	}
}

// TestAppConfigAdvertisesConfiguredPremiumLimits: configured limits replace
// the advertised values (upload parts rounded up from bytes) and move the
// hash so cached clients refetch.
func TestAppConfigAdvertisesConfiguredPremiumLimits(t *testing.T) {
	limits := domain.DefaultPremiumLimits()
	limits.UploadMaxFileBytes.Default = 500*1024*1024 + 1 // 1000 parts + 1 byte -> 1001
	limits.UploadMaxFileBytes.Premium = 2 << 30
	limits.Channels = domain.PremiumLimitPair{Default: 50, Premium: 60}
	limits.PublicChannels = domain.PremiumLimitPair{Default: 3, Premium: 7}
	limits.DialogFilters = domain.PremiumLimitPair{Default: 4, Premium: 8}
	limits.CaptionLength = domain.PremiumLimitPair{Default: 200, Premium: 2000}
	limits.SavedGifs = domain.PremiumLimitPair{Default: 20, Premium: 40}
	limits.FavedStickers = domain.PremiumLimitPair{Default: 2, Premium: 3}
	limits.AboutLength = domain.PremiumLimitPair{Default: 50, Premium: 100}
	decoded, hash := readAppConfig(t, NewService(nil, nil, WithPremiumLimits(limits)))
	want := map[string]float64{
		"upload_max_fileparts_default":  1001,
		"upload_max_fileparts_premium":  4096,
		"channels_limit_default":        50,
		"channels_limit_premium":        60,
		"channels_public_limit_default": 3,
		"channels_public_limit_premium": 7,
		"dialog_filters_limit_default":  4,
		"dialog_filters_limit_premium":  8,
		"caption_length_limit_default":  200,
		"caption_length_limit_premium":  2000,
		"saved_gifs_limit_default":      20,
		"saved_gifs_limit_premium":      40,
		"stickers_faved_limit_default":  2,
		"stickers_faved_limit_premium":  3,
		"about_length_limit_default":    50,
		"about_length_limit_premium":    100,
	}
	for key, value := range want {
		if decoded[key] != value {
			t.Errorf("appConfig[%q] = %v, want %v", key, decoded[key], value)
		}
	}
	if hash == defaultAppConfigHash {
		t.Fatalf("configured limits kept the default hash %d", hash)
	}
	if _, ok := decoded["premium_bot_username"]; !ok {
		t.Fatal("base keys lost in the overlay")
	}
	svc := NewService(nil, nil, WithPremiumLimits(limits))
	if _, notModified, err := svc.GetAppConfig(context.Background(), 0, hash); err != nil || !notModified {
		t.Fatalf("GetAppConfig(hash) = notModified %v err %v, want notModified", notModified, err)
	}
	other := limits
	other.Channels.Default = 51
	if _, otherHash := readAppConfig(t, NewService(nil, nil, WithPremiumLimits(other))); otherHash == hash {
		t.Fatalf("different limits produced the same hash %d", hash)
	}
}

// TestAppConfigReadsCurrentPremiumLimits: without WithPremiumLimits the app
// config advertises domain.CurrentPremiumLimits, the values installed at
// startup that every enforcement point reads.
func TestAppConfigReadsCurrentPremiumLimits(t *testing.T) {
	limits := domain.DefaultPremiumLimits()
	limits.DialogFilters = domain.PremiumLimitPair{Default: 7, Premium: 9}
	domain.SetPremiumLimits(limits)
	t.Cleanup(domain.ResetPremiumLimits)
	decoded, _ := readAppConfig(t, NewService(nil, nil))
	if decoded["dialog_filters_limit_default"] != float64(7) || decoded["dialog_filters_limit_premium"] != float64(9) {
		t.Fatalf("dialog_filters_limit = %v/%v, want 7/9", decoded["dialog_filters_limit_default"], decoded["dialog_filters_limit_premium"])
	}
}

// TestAppConfigPremiumLimitsOverrideOperatorRow: an operator DB row with
// stale limit values still advertises the enforced limits.
func TestAppConfigPremiumLimitsOverrideOperatorRow(t *testing.T) {
	stale := defaultAppConfig("", false, nil)
	var values map[string]json.RawMessage
	if err := json.Unmarshal(stale.JSON, &values); err != nil {
		t.Fatal(err)
	}
	values["saved_gifs_limit_premium"] = json.RawMessage("200")
	values["upload_max_fileparts_default"] = json.RawMessage("4000")
	body, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	cfg := withPremiumLimits(domain.AppConfig{Client: stale.Client, Hash: stale.Hash, JSON: body}, domain.DefaultPremiumLimits())
	var decoded map[string]any
	if err := json.Unmarshal(cfg.JSON, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["saved_gifs_limit_premium"] != float64(400) || decoded["upload_max_fileparts_default"] != float64(512) {
		t.Fatalf("overlay kept stale values: %v / %v", decoded["saved_gifs_limit_premium"], decoded["upload_max_fileparts_default"])
	}
	if cfg.Hash == stale.Hash {
		t.Fatal("overlay of a stale row kept its hash")
	}
}
