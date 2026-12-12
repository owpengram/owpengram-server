package config

import (
	"strings"
	"testing"

	"telesrv/internal/domain"
)

func TestLoadPremiumLimitsDefaults(t *testing.T) {
	disableDefaultConfigFile(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PremiumLimits != domain.DefaultPremiumLimits() {
		t.Fatalf("PremiumLimits = %+v, want defaults %+v", cfg.PremiumLimits, domain.DefaultPremiumLimits())
	}
	l := cfg.PremiumLimits
	if l.UploadMaxFileBytes.Default != 256<<20 || l.UploadMaxFileBytes.Premium != 1<<30 {
		t.Fatalf("upload = %d/%d, want 256 MB / 1 GB", l.UploadMaxFileBytes.Default, l.UploadMaxFileBytes.Premium)
	}
	for _, tc := range []struct {
		name string
		got  domain.PremiumLimitPair
		want domain.PremiumLimitPair
	}{
		{"channels", l.Channels, domain.PremiumLimitPair{Default: 500, Premium: 1000}},
		{"public channels", l.PublicChannels, domain.PremiumLimitPair{Default: 5, Premium: 20}},
		{"dialog filters", l.DialogFilters, domain.PremiumLimitPair{Default: 10, Premium: 30}},
		{"dialog filter chats", l.DialogFiltersChats, domain.PremiumLimitPair{Default: 100, Premium: 200}},
		{"caption", l.CaptionLength, domain.PremiumLimitPair{Default: 1024, Premium: 4096}},
		{"saved gifs", l.SavedGifs, domain.PremiumLimitPair{Default: 200, Premium: 400}},
		{"faved stickers", l.FavedStickers, domain.PremiumLimitPair{Default: 5, Premium: 10}},
		{"pinned dialogs", l.DialogsPinned, domain.PremiumLimitPair{Default: 5, Premium: 10}},
		{"archive pinned", l.DialogsFolderPinned, domain.PremiumLimitPair{Default: 100, Premium: 200}},
		{"saved pinned", l.SavedDialogsPinned, domain.PremiumLimitPair{Default: 5, Premium: 100}},
		{"about", l.AboutLength, domain.PremiumLimitPair{Default: 70, Premium: 140}},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %+v, want %+v", tc.name, tc.got, tc.want)
		}
	}
	if cfg.PublicChannelsLimitDefault != 5 || cfg.PublicChannelsLimitPremium != 20 {
		t.Fatalf("PublicChannelsLimit* = %d/%d, want 5/20", cfg.PublicChannelsLimitDefault, cfg.PublicChannelsLimitPremium)
	}
}

func TestLoadPremiumLimitsOverrides(t *testing.T) {
	disableDefaultConfigFile(t)
	env := map[string]string{
		"TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT":       "1000",
		"TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM":       "2000",
		"TELESRV_CHANNELS_LIMIT_DEFAULT":              "50",
		"TELESRV_CHANNELS_LIMIT_PREMIUM":              "60",
		"TELESRV_PUBLIC_CHANNELS_LIMIT_DEFAULT":       "2",
		"TELESRV_PUBLIC_CHANNELS_LIMIT_PREMIUM":       "4",
		"TELESRV_DIALOG_FILTERS_LIMIT_DEFAULT":        "3",
		"TELESRV_DIALOG_FILTERS_LIMIT_PREMIUM":        "6",
		"TELESRV_DIALOG_FILTERS_CHATS_LIMIT_DEFAULT":  "20",
		"TELESRV_DIALOG_FILTERS_CHATS_LIMIT_PREMIUM":  "40",
		"TELESRV_CAPTION_LENGTH_LIMIT_DEFAULT":        "500",
		"TELESRV_CAPTION_LENGTH_LIMIT_PREMIUM":        "500",
		"TELESRV_SAVED_GIFS_LIMIT_DEFAULT":            "10",
		"TELESRV_SAVED_GIFS_LIMIT_PREMIUM":            "20",
		"TELESRV_STICKERS_FAVED_LIMIT_DEFAULT":        "3",
		"TELESRV_STICKERS_FAVED_LIMIT_PREMIUM":        "4",
		"TELESRV_DIALOGS_PINNED_LIMIT_DEFAULT":        "6",
		"TELESRV_DIALOGS_PINNED_LIMIT_PREMIUM":        "12",
		"TELESRV_DIALOGS_FOLDER_PINNED_LIMIT_DEFAULT": "50",
		"TELESRV_DIALOGS_FOLDER_PINNED_LIMIT_PREMIUM": "150",
		"TELESRV_SAVED_DIALOGS_PINNED_LIMIT_DEFAULT":  "4",
		"TELESRV_SAVED_DIALOGS_PINNED_LIMIT_PREMIUM":  "8",
		"TELESRV_ABOUT_LENGTH_LIMIT_DEFAULT":          "60",
		"TELESRV_ABOUT_LENGTH_LIMIT_PREMIUM":          "120",
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	l := cfg.PremiumLimits
	want := domain.PremiumLimits{
		Channels:            domain.PremiumLimitPair{Default: 50, Premium: 60},
		PublicChannels:      domain.PremiumLimitPair{Default: 2, Premium: 4},
		DialogFilters:       domain.PremiumLimitPair{Default: 3, Premium: 6},
		DialogFiltersChats:  domain.PremiumLimitPair{Default: 20, Premium: 40},
		CaptionLength:       domain.PremiumLimitPair{Default: 500, Premium: 500},
		SavedGifs:           domain.PremiumLimitPair{Default: 10, Premium: 20},
		FavedStickers:       domain.PremiumLimitPair{Default: 3, Premium: 4},
		DialogsPinned:       domain.PremiumLimitPair{Default: 6, Premium: 12},
		DialogsFolderPinned: domain.PremiumLimitPair{Default: 50, Premium: 150},
		SavedDialogsPinned:  domain.PremiumLimitPair{Default: 4, Premium: 8},
		AboutLength:         domain.PremiumLimitPair{Default: 60, Premium: 120},
	}
	want.UploadMaxFileBytes.Default = 1000
	want.UploadMaxFileBytes.Premium = 2000
	if l != want {
		t.Fatalf("PremiumLimits = %+v, want %+v", l, want)
	}
	if cfg.PublicChannelsLimitDefault != 2 || cfg.PublicChannelsLimitPremium != 4 {
		t.Fatalf("PublicChannelsLimit* = %d/%d, want the premium-limits values 2/4", cfg.PublicChannelsLimitDefault, cfg.PublicChannelsLimitPremium)
	}
}

// TestLoadPremiumLimitsLegacyUploadKey: TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES
// still works as the free-tier upload limit when the new key is unset; the
// premium tier never drops below it; the new keys win when set.
func TestLoadPremiumLimitsLegacyUploadKey(t *testing.T) {
	disableDefaultConfigFile(t)
	t.Setenv("TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES", "268435456")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.PremiumLimits.UploadMaxFileBytes; got.Default != 268435456 || got.Premium != 1<<30 {
		t.Fatalf("legacy 256 MB -> upload %d/%d, want 268435456/1 GB", got.Default, got.Premium)
	}

	t.Setenv("TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES", "2147483648")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.PremiumLimits.UploadMaxFileBytes; got.Default != 2147483648 || got.Premium != 2147483648 {
		t.Fatalf("legacy 2 GB -> upload %d/%d, want 2 GB for both tiers", got.Default, got.Premium)
	}

	t.Setenv("TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT", "1048576")
	t.Setenv("TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM", "3145728")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.PremiumLimits.UploadMaxFileBytes; got.Default != 1048576 || got.Premium != 3145728 {
		t.Fatalf("new keys -> upload %d/%d, want 1048576/3145728", got.Default, got.Premium)
	}
}

func TestLoadRejectsInvalidPremiumLimits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"zero default", map[string]string{"TELESRV_CHANNELS_LIMIT_DEFAULT": "0"}, "TELESRV_CHANNELS_LIMIT_DEFAULT"},
		{"premium below default", map[string]string{"TELESRV_SAVED_GIFS_LIMIT_DEFAULT": "300", "TELESRV_SAVED_GIFS_LIMIT_PREMIUM": "250"}, "TELESRV_SAVED_GIFS_LIMIT_PREMIUM"},
		{"above hard cap", map[string]string{"TELESRV_CAPTION_LENGTH_LIMIT_PREMIUM": "4097"}, "TELESRV_CAPTION_LENGTH_LIMIT_PREMIUM"},
		{"faved above hard cap", map[string]string{"TELESRV_STICKERS_FAVED_LIMIT_PREMIUM": "201"}, "TELESRV_STICKERS_FAVED_LIMIT_PREMIUM"},
		{"not an integer", map[string]string{"TELESRV_DIALOG_FILTERS_LIMIT_DEFAULT": "ten"}, "TELESRV_DIALOG_FILTERS_LIMIT_DEFAULT"},
		{"upload zero", map[string]string{"TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT": "0"}, "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT"},
		{"upload above protocol", map[string]string{"TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM": "4194304001"}, "TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM"},
		{"upload premium below default", map[string]string{"TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT": "2000", "TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM": "1000"}, "TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM"},
		{"upload not an integer", map[string]string{"TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT": "1GB"}, "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disableDefaultConfigFile(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Load err = %v, want an error naming %s", err, tc.wantErr)
			}
		})
	}
}
