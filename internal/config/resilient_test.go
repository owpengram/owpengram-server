package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"telesrv/internal/links"
)

// loadStrict is the validation ValidateEnvFile (the admin panel's save check)
// applies: every invalid value is refused, optional ones included. Tests of a
// validator use it, because Load now falls back on optional settings.
func loadStrict() (Config, error) {
	env, err := loadConfigEnv()
	if err != nil {
		return Config{}, err
	}
	return loadFromEnv(env)
}

func hasIssue(issues []Issue, key string, blocking bool) bool {
	for _, i := range issues {
		if i.Key == key && i.Blocking == blocking {
			return true
		}
	}
	return false
}

func TestLoadFallsBackOnInvalidOptionalSetting(t *testing.T) {
	disableDefaultConfigFile(t)
	t.Setenv("TELESRV_PUBLIC_DOWNLOAD_URL", "ftp://downloads.example.test")
	t.Setenv("TELESRV_ACTIVE_CHANNEL_IDS_BATCH_MAX", "999999")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed on optional settings: %v", err)
	}
	if cfg.PublicDownloadURL != links.DefaultDownloadURL {
		t.Fatalf("PublicDownloadURL = %q, want default %q", cfg.PublicDownloadURL, links.DefaultDownloadURL)
	}
	if cfg.ActiveChannelIDsBatchMax <= 0 || cfg.ActiveChannelIDsBatchMax > 4096 {
		t.Fatalf("ActiveChannelIDsBatchMax = %d, want the default", cfg.ActiveChannelIDsBatchMax)
	}
	for _, key := range []string{"TELESRV_PUBLIC_DOWNLOAD_URL", "TELESRV_ACTIVE_CHANNEL_IDS_BATCH_MAX"} {
		if !hasIssue(cfg.Fallbacks, key, false) {
			t.Fatalf("Fallbacks = %+v, want a non-blocking issue for %s", cfg.Fallbacks, key)
		}
	}
	if _, err := loadStrict(); err == nil {
		t.Fatal("strict validation accepted the invalid optional values")
	}
}

// The report that started this: a download link pointing at a page anchor.
func TestLoadAcceptsDownloadURLWithFragment(t *testing.T) {
	disableDefaultConfigFile(t)
	t.Setenv("TELESRV_PUBLIC_DOWNLOAD_URL", "https://owpengram.org/#download")
	cfg, err := loadStrict()
	if err != nil {
		t.Fatalf("download URL with a fragment refused: %v", err)
	}
	if cfg.PublicDownloadURL != "https://owpengram.org/#download" {
		t.Fatalf("PublicDownloadURL = %q", cfg.PublicDownloadURL)
	}
}

func TestLoadStaysFatalOnEssentialSetting(t *testing.T) {
	for key, value := range map[string]string{
		"TELESRV_ADVERTISE_IP":    "not-an-ip",
		"TELESRV_PUBLIC_BASE_URL": "ftp://example.test",
		"TELESRV_POSTGRES_MODE":   "sqlite",
	} {
		t.Run(key, func(t *testing.T) {
			disableDefaultConfigFile(t)
			t.Setenv(key, value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("Load err = %v, want a fatal error naming %s", err, key)
			}
		})
	}
}

func TestValidateEnvFileStillRefusesOptionalValue(t *testing.T) {
	disableDefaultConfigFile(t)
	path := filepath.Join(t.TempDir(), "candidate.env")
	if err := os.WriteFile(path, []byte("TELESRV_PUBLIC_APP_SCHEME=tg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := ValidateEnvFile(path)
	if err == nil || IssueKey(err.Error()) != "TELESRV_PUBLIC_APP_SCHEME" {
		t.Fatalf("ValidateEnvFile err = %v, want one naming TELESRV_PUBLIC_APP_SCHEME", err)
	}
}

func TestLoadForPanelKeepsGoingPastServerFatalSettings(t *testing.T) {
	disableDefaultConfigFile(t)
	t.Setenv("TELESRV_ADVERTISE_IP", "not-an-ip")
	t.Setenv("TELESRV_PUBLIC_APP_NAME", "  ")
	t.Setenv("TELESRV_ADMIN_UI_ADDR", "127.0.0.1:2588")

	essential := func(key string) bool { return key == "TELESRV_ADMIN_UI_ADDR" }
	got, err := LoadForPanel(essential)
	if err != nil {
		t.Fatalf("LoadForPanel: %v", err)
	}
	if !hasIssue(got.Issues, "TELESRV_ADVERTISE_IP", true) {
		t.Fatalf("Issues = %+v, want TELESRV_ADVERTISE_IP blocking", got.Issues)
	}
	if !hasIssue(got.Issues, "TELESRV_PUBLIC_APP_NAME", false) {
		t.Fatalf("Issues = %+v, want TELESRV_PUBLIC_APP_NAME as a fallback", got.Issues)
	}
	if got.Config.AdminUIAddr != "127.0.0.1:2588" {
		t.Fatalf("AdminUIAddr = %q, want the configured value kept", got.Config.AdminUIAddr)
	}

	// The same broken value stops the panel when the panel itself needs it.
	if _, err := LoadForPanel(func(key string) bool { return key == "TELESRV_ADVERTISE_IP" }); err == nil {
		t.Fatal("LoadForPanel accepted an invalid essential setting")
	}
}

func TestIssueKey(t *testing.T) {
	for msg, want := range map[string]string{
		"TELESRV_PUBLIC_DOWNLOAD_URL: fragment is not allowed":                           "TELESRV_PUBLIC_DOWNLOAD_URL",
		"settings not saved: TELESRV_DC must be a positive TL int32":                     "TELESRV_DC",
		"MTProto rpc execution entry limits must be positive":                            "",
		"TELESRV_RATING_WEIGHT_ must be between 0 and 1":                                 "TELESRV_RATING_WEIGHT",
		"TELESRV_ACTIVE_CHANNEL_IDS_BATCH_QUEUE must be in [TELESRV_ACTIVE_CHANNEL_IDS_": "TELESRV_ACTIVE_CHANNEL_IDS_BATCH_QUEUE",
	} {
		if got := IssueKey(msg); got != want {
			t.Errorf("IssueKey(%q) = %q, want %q", msg, got, want)
		}
	}
}
