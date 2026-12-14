package help

import (
	"context"
	"encoding/json"
	"testing"
)

// TestAppConfigTermsURLs: tos_url / stars_tos_url / premium_tos_url carry the
// server's own terms pages when it serves them, and change the hash so cached
// clients refetch.
func TestAppConfigTermsURLs(t *testing.T) {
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
	keys := []string{TOSURLKey, StarsTOSURLKey, PremiumTOSURLKey}

	base, baseHash := read(NewService(nil, nil), 0)
	off, offHash := read(NewService(nil, nil, WithTermsURLs(TermsURLs{})), 0)
	for _, key := range keys {
		if _, ok := base[key]; ok {
			t.Fatalf("%s sent without configuration", key)
		}
		if _, ok := off[key]; ok {
			t.Fatalf("%s sent with empty URLs", key)
		}
	}
	if offHash != baseHash {
		t.Fatal("empty terms URLs must leave the config untouched")
	}

	urls := TermsURLs{
		TOS:     "https://me.example.org/tos",
		Stars:   "https://me.example.org/tos/stars",
		Premium: "https://me.example.org/tos/premium",
	}
	on, onHash := read(NewService(nil, nil, WithTermsURLs(urls)), 0)
	want := map[string]string{TOSURLKey: urls.TOS, StarsTOSURLKey: urls.Stars, PremiumTOSURLKey: urls.Premium}
	for key, value := range want {
		if on[key] != value {
			t.Fatalf("%s = %v, want %s", key, on[key], value)
		}
	}
	if onHash == baseHash {
		t.Fatal("terms keys must change the app config hash")
	}
	if _, ok := on["premium_bot_username"]; !ok {
		t.Fatal("base keys lost in the overlay")
	}
	other, otherHash := read(NewService(nil, nil, WithTermsURLs(TermsURLs{
		TOS:     "https://other.example/tos",
		Stars:   "https://other.example/tos/stars",
		Premium: "https://other.example/tos/premium",
	})), 0)
	if other[TOSURLKey] == urls.TOS || otherHash == onHash {
		t.Fatal("different terms URLs must give a different hash")
	}
	// The per-account overlay keeps the keys.
	acct, _ := read(NewService(nil, nil, WithTermsURLs(urls), WithAccountUsers(nil)), 42)
	for key, value := range want {
		if acct[key] != value {
			t.Fatalf("%s lost for a signed-in account: %v", key, acct[key])
		}
	}
}
