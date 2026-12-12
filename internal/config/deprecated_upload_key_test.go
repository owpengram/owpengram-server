package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

const (
	oldUploadKey = DeprecatedUploadMaxFileBytesKey
	gib          = int64(1 << 30)
)

func loadUploadLimits(t *testing.T, file envSource) Config {
	t.Helper()
	disableDefaultConfigFile(t)
	cfg, err := loadFromEnv(file)
	if err != nil {
		t.Fatalf("loadFromEnv: %v", err)
	}
	return cfg
}

func onlyWarning(t *testing.T, cfg Config, wantParts ...string) {
	t.Helper()
	if len(cfg.DeprecatedEnvWarnings) != 1 {
		t.Fatalf("DeprecatedEnvWarnings = %q, want exactly one", cfg.DeprecatedEnvWarnings)
	}
	for _, part := range append([]string{oldUploadKey}, wantParts...) {
		if !strings.Contains(cfg.DeprecatedEnvWarnings[0], part) {
			t.Fatalf("warning %q does not mention %q", cfg.DeprecatedEnvWarnings[0], part)
		}
	}
	for _, key := range cfg.UnknownEnvKeys {
		if strings.HasPrefix(key, oldUploadKey) {
			t.Fatalf("deprecated key also reported as unknown: %q", cfg.UnknownEnvKeys)
		}
	}
}

// The old key alone (the migration did not run): one warning naming the new
// keys, and the old value applied with the old fallback semantics.
func TestLoadDeprecatedUploadKeyOnlyIsAppliedWithWarning(t *testing.T) {
	for _, tc := range []struct {
		old                   int64
		wantDefault, wantPrem int64
	}{
		{256 << 20, 256 << 20, gib},
		{2 * gib, 2 * gib, 2 * gib},
		{domain.MaxUploadFileBytesCap, domain.MaxUploadFileBytesCap, domain.MaxUploadFileBytesCap},
	} {
		t.Run(fmt.Sprint(tc.old), func(t *testing.T) {
			cfg := loadUploadLimits(t, envSource{oldUploadKey: fmt.Sprint(tc.old)})
			if got := cfg.PremiumLimits.UploadMaxFileBytes; got.Default != tc.wantDefault || got.Premium != tc.wantPrem {
				t.Fatalf("upload = %d/%d, want %d/%d", got.Default, got.Premium, tc.wantDefault, tc.wantPrem)
			}
			onlyWarning(t, cfg, UploadMaxFileBytesDefaultKey, UploadMaxFileBytesPremiumKey, fmt.Sprint(tc.old), "applying")
		})
	}
}

// The process environment is read too (a systemd/docker install the .env
// migration cannot rewrite).
func TestLoadDeprecatedUploadKeyFromProcessEnvironment(t *testing.T) {
	disableDefaultConfigFile(t)
	t.Setenv(oldUploadKey, "268435456")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.PremiumLimits.UploadMaxFileBytes; got.Default != 268435456 || got.Premium != gib {
		t.Fatalf("upload = %d/%d, want 268435456/1 GB", got.Default, got.Premium)
	}
	onlyWarning(t, cfg, UploadMaxFileBytesDefaultKey)
}

func TestLoadDeprecatedUploadKeyLosesToNewKeys(t *testing.T) {
	cfg := loadUploadLimits(t, envSource{
		oldUploadKey:                 "2147483648",
		UploadMaxFileBytesDefaultKey: "1048576",
		UploadMaxFileBytesPremiumKey: "3145728",
	})
	if got := cfg.PremiumLimits.UploadMaxFileBytes; got.Default != 1048576 || got.Premium != 3145728 {
		t.Fatalf("upload = %d/%d, want the new keys 1048576/3145728", got.Default, got.Premium)
	}
	onlyWarning(t, cfg, "ignored", UploadMaxFileBytesDefaultKey)
}

// Only the free tier set explicitly: the old value still lifts the Premium
// default, exactly as before.
func TestLoadDeprecatedUploadKeyWithOnlyDefaultSet(t *testing.T) {
	cfg := loadUploadLimits(t, envSource{
		oldUploadKey:                 "2147483648",
		UploadMaxFileBytesDefaultKey: "1048576",
	})
	if got := cfg.PremiumLimits.UploadMaxFileBytes; got.Default != 1048576 || got.Premium != 2*gib {
		t.Fatalf("upload = %d/%d, want 1048576/2 GB", got.Default, got.Premium)
	}
	onlyWarning(t, cfg)
}

func TestLoadDeprecatedUploadKeyNotSetValuesOnlyWarn(t *testing.T) {
	for _, raw := range []string{"0", "abc"} {
		t.Run(raw, func(t *testing.T) {
			cfg := loadUploadLimits(t, envSource{oldUploadKey: raw})
			if got, want := cfg.PremiumLimits.UploadMaxFileBytes, domain.DefaultPremiumLimits().UploadMaxFileBytes; got != want {
				t.Fatalf("upload = %+v, want the defaults %+v", got, want)
			}
			onlyWarning(t, cfg, UploadMaxFileBytesDefaultKey)
		})
	}
}

func TestLoadNoDeprecatedUploadKeyNoWarning(t *testing.T) {
	cfg := loadUploadLimits(t, envSource{})
	if len(cfg.DeprecatedEnvWarnings) != 0 {
		t.Fatalf("DeprecatedEnvWarnings = %q, want none", cfg.DeprecatedEnvWarnings)
	}
}

func TestLoadRejectsInvalidDeprecatedUploadKey(t *testing.T) {
	for _, raw := range []string{"-1", fmt.Sprint(domain.MaxUploadFileBytesCap + 1)} {
		t.Run(raw, func(t *testing.T) {
			disableDefaultConfigFile(t)
			_, err := loadFromEnv(envSource{oldUploadKey: raw})
			if err == nil || !strings.Contains(err.Error(), oldUploadKey) || !strings.Contains(err.Error(), UploadMaxFileBytesDefaultKey) {
				t.Fatalf("loadFromEnv(%s=%s) err = %v, want an error naming the old and the new keys", oldUploadKey, raw, err)
			}
		})
	}
}

func TestDeprecatedUploadKeyIsNotKnownNorUnknown(t *testing.T) {
	if _, ok := knownEnvKeys[oldUploadKey]; ok {
		t.Fatalf("%s is in knownEnvKeys; deprecated keys must stay out of it", oldUploadKey)
	}
	if hint := closestKnownEnvKey(oldUploadKey); hint == oldUploadKey {
		t.Fatalf("closestKnownEnvKey suggests the deprecated key")
	}
	for _, key := range unknownEnvKeys(envSource{oldUploadKey: "1"}) {
		if strings.HasPrefix(key, oldUploadKey) {
			t.Fatalf("unknownEnvKeys reports the deprecated key: %q", key)
		}
	}
}

// --- MigrateEnvText ------------------------------------------------------

func mustMigrate(t *testing.T, in string) EnvMigration {
	t.Helper()
	res := MigrateEnvText(in)
	if !res.Changed {
		t.Fatalf("MigrateEnvText(%q) changed nothing", in)
	}
	if strings.Contains(res.Text, oldUploadKey) {
		t.Fatalf("migrated text still has the old key:\n%s", res.Text)
	}
	again := MigrateEnvText(res.Text)
	if again.Changed || again.Text != res.Text || len(again.Notes) != 0 {
		t.Fatalf("second run is not a no-op: %+v", again)
	}
	return res
}

func parsedEnv(t *testing.T, text string) envSource {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	values, err := readEnvFile(path)
	if err != nil {
		t.Fatalf("migrated .env does not parse: %v\n%s", err, text)
	}
	return values
}

func TestMigrateEnvTextOldKeyOnly(t *testing.T) {
	in := "TELESRV_DC=2\n" +
		"# optional soft cap on localfs too. <=0 disables.\n" +
		"TELESRV_STORAGE_MAX_TOTAL_BYTES=0\n" +
		"# Old single limit for every account, kept as a fallback: when set (> 0) and\n" +
		"# TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT is not, it becomes the free-tier\n" +
		"# upload limit. Prefer TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT/_PREMIUM.\n" +
		"# 0 = not set. Must not exceed the protocol ceiling (~4GB).\n" +
		"TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES=268435456\n" +
		"TELESRV_STORAGE_OPAQUE_UPLOAD_POLICY=block\n"
	res := mustMigrate(t, in)
	env := parsedEnv(t, res.Text)
	if env[UploadMaxFileBytesDefaultKey] != "268435456" || env[UploadMaxFileBytesPremiumKey] != "1073741824" {
		t.Fatalf("new keys = %q/%q, want 268435456/1073741824\n%s", env[UploadMaxFileBytesDefaultKey], env[UploadMaxFileBytesPremiumKey], res.Text)
	}
	if env["TELESRV_DC"] != "2" || env["TELESRV_STORAGE_OPAQUE_UPLOAD_POLICY"] != "block" || env["TELESRV_STORAGE_MAX_TOTAL_BYTES"] != "0" {
		t.Fatalf("other keys changed:\n%s", res.Text)
	}
	if strings.Contains(res.Text, "Old single limit") {
		t.Fatalf("legacy comment kept:\n%s", res.Text)
	}
	if !strings.Contains(res.Text, "# optional soft cap on localfs too.") {
		t.Fatalf("unrelated comment dropped:\n%s", res.Text)
	}
	// The new keys take the old line's place.
	if strings.Index(res.Text, UploadMaxFileBytesDefaultKey) > strings.Index(res.Text, "TELESRV_STORAGE_OPAQUE_UPLOAD_POLICY") {
		t.Fatalf("new keys not where the old key was:\n%s", res.Text)
	}
	if len(res.Notes) == 0 {
		t.Fatal("no notes")
	}
}

func TestMigrateEnvTextOldKeyAboveOneGiBRaisesPremium(t *testing.T) {
	env := parsedEnv(t, mustMigrate(t, "TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES=2147483648\n").Text)
	if env[UploadMaxFileBytesDefaultKey] != "2147483648" || env[UploadMaxFileBytesPremiumKey] != "2147483648" {
		t.Fatalf("new keys = %q/%q, want 2 GB for both", env[UploadMaxFileBytesDefaultKey], env[UploadMaxFileBytesPremiumKey])
	}
}

func TestMigrateEnvTextBothPresentNewKeysWin(t *testing.T) {
	in := "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT=1048576\n" +
		"TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM=3145728\n" +
		"TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES=2147483648\n"
	res := mustMigrate(t, in)
	want := "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT=1048576\nTELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM=3145728\n"
	if res.Text != want {
		t.Fatalf("text = %q, want %q", res.Text, want)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "win") || !strings.Contains(res.Notes[0], "2147483648") {
		t.Fatalf("notes = %q, want one saying the new keys win over 2147483648", res.Notes)
	}
}

func TestMigrateEnvTextOnlyDefaultPresent(t *testing.T) {
	res := mustMigrate(t, "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT=1048576\nTELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES=2147483648\n")
	env := parsedEnv(t, res.Text)
	if env[UploadMaxFileBytesDefaultKey] != "1048576" || env[UploadMaxFileBytesPremiumKey] != "2147483648" {
		t.Fatalf("new keys = %q/%q, want 1048576 kept and Premium 2147483648", env[UploadMaxFileBytesDefaultKey], env[UploadMaxFileBytesPremiumKey])
	}
}

func TestMigrateEnvTextNewKeysOnlyIsNoOp(t *testing.T) {
	in := "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT=268435456\nTELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM=1073741824\n"
	if res := MigrateEnvText(in); res.Changed || res.Text != in || len(res.Notes) != 0 {
		t.Fatalf("MigrateEnvText changed a migrated file: %+v", res)
	}
	if res := MigrateEnvText(""); res.Changed || res.Text != "" {
		t.Fatalf("MigrateEnvText changed an empty file: %+v", res)
	}
	commented := "# TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES=5\n"
	if res := MigrateEnvText(commented); res.Changed {
		t.Fatalf("MigrateEnvText touched a commented-out line: %+v", res)
	}
}

func TestMigrateEnvTextNotSetValuesAreOnlyRemoved(t *testing.T) {
	for _, raw := range []string{"0", "", "abc", "-5"} {
		res := mustMigrate(t, "TELESRV_DC=2\nTELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES="+raw+"\n")
		if res.Text != "TELESRV_DC=2\n" {
			t.Fatalf("%q: text = %q, want only the old line gone", raw, res.Text)
		}
	}
}

func TestMigrateEnvTextFillsEmptyNewKeyLinesInPlace(t *testing.T) {
	in := "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT=\n" +
		"TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM=\n" +
		"TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES=536870912\n"
	res := mustMigrate(t, in)
	want := "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT=536870912\nTELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM=1073741824\n"
	if res.Text != want {
		t.Fatalf("text = %q, want %q", res.Text, want)
	}
}

func TestMigrateEnvTextKeepsCRLFAndParsesExportAndQuotes(t *testing.T) {
	in := "TELESRV_DC=2\r\nexport TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES=\"268435456\"\r\nTELESRV_X=1\r\n"
	res := mustMigrate(t, in)
	for _, line := range strings.Split(strings.TrimSuffix(res.Text, "\r\n"), "\r\n") {
		if strings.ContainsAny(line, "\r\n") {
			t.Fatalf("mixed line endings in %q", res.Text)
		}
	}
	if !strings.Contains(res.Text, "\r\nTELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT=268435456\r\nTELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM=1073741824\r\nTELESRV_X=1\r\n") {
		t.Fatalf("text = %q", res.Text)
	}
}
