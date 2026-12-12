package config

import (
	"reflect"
	"testing"
)

func TestLoadPublicChannelsLimitDefaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PublicChannelsLimitDefault != 5 || cfg.PublicChannelsLimitPremium != 10 {
		t.Fatalf("public channels limit = %d/%d, want 5/10", cfg.PublicChannelsLimitDefault, cfg.PublicChannelsLimitPremium)
	}
	if len(cfg.EmailAllowedDomains) != 0 {
		t.Fatalf("EmailAllowedDomains default = %v, want empty (off)", cfg.EmailAllowedDomains)
	}
}

func TestLoadPublicChannelsLimitOverrideAndValidation(t *testing.T) {
	t.Setenv("TELESRV_PUBLIC_CHANNELS_LIMIT_DEFAULT", "3")
	t.Setenv("TELESRV_PUBLIC_CHANNELS_LIMIT_PREMIUM", "7")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PublicChannelsLimitDefault != 3 || cfg.PublicChannelsLimitPremium != 7 {
		t.Fatalf("public channels limit = %d/%d, want 3/7", cfg.PublicChannelsLimitDefault, cfg.PublicChannelsLimitPremium)
	}
	for _, tc := range []struct{ def, prem string }{
		{"0", "10"},
		{"6", "5"},
		{"5", "201"},
	} {
		t.Setenv("TELESRV_PUBLIC_CHANNELS_LIMIT_DEFAULT", tc.def)
		t.Setenv("TELESRV_PUBLIC_CHANNELS_LIMIT_PREMIUM", tc.prem)
		if _, err := Load(); err == nil {
			t.Fatalf("Load accepted public channels limit %s/%s", tc.def, tc.prem)
		}
	}
}

func TestLoadEmailAllowedDomains(t *testing.T) {
	t.Setenv("TELESRV_EMAIL_ALLOWED_DOMAINS", " Gmail.com, @proton.me ,gmail.com,outlook.com. ")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{"gmail.com", "proton.me", "outlook.com"}
	if !reflect.DeepEqual(cfg.EmailAllowedDomains, want) {
		t.Fatalf("EmailAllowedDomains = %v, want %v", cfg.EmailAllowedDomains, want)
	}
	t.Setenv("TELESRV_EMAIL_ALLOWED_DOMAINS", "gmail.com,localhost")
	if _, err := Load(); err == nil {
		t.Fatal("Load accepted a dotless email domain")
	}
}
