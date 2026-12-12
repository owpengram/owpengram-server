package procctl

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"telesrv/internal/config"
)

// legacyUploadEnv is an existing install's .env from before the two-tier
// upload keys (prod looks like this): the old key set, the new ones absent.
const legacyUploadEnv = "TELESRV_ADMIN_UI_PASSWORD=pw\n" +
	"TELESRV_ADMIN_API_TOKEN=tok\n" +
	"TELESRV_ADMIN_SESSION_KEY=key\n" +
	"TELESRV_ADMIN_API_ADDR=127.0.0.1:2599\n" +
	"TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES=2147483648\n"

func writeTestEnv(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readTestEnv(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func envBackups(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, envBackupPrefix+"*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

// assertUploadMigrated checks .env on disk carries wantDefault/wantPremium
// under the new keys and no line with the old key.
func assertUploadMigrated(t *testing.T, dir, wantDefault, wantPremium string) {
	t.Helper()
	text := readTestEnv(t, dir)
	if strings.Contains(text, config.DeprecatedUploadMaxFileBytesKey) {
		t.Fatalf(".env still has the old key:\n%s", text)
	}
	m := NewManager(dir)
	if got := m.EnvValue(config.UploadMaxFileBytesDefaultKey); got != wantDefault {
		t.Fatalf("%s = %q, want %q\n%s", config.UploadMaxFileBytesDefaultKey, got, wantDefault, text)
	}
	if got := m.EnvValue(config.UploadMaxFileBytesPremiumKey); got != wantPremium {
		t.Fatalf("%s = %q, want %q\n%s", config.UploadMaxFileBytesPremiumKey, got, wantPremium, text)
	}
}

func TestMigrateEnvMovesOldUploadKeyAndKeepsBackup(t *testing.T) {
	dir := t.TempDir()
	writeTestEnv(t, dir, legacyUploadEnv)
	m := NewManager(dir)
	var logged []string
	m.Logf = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }

	notes, err := m.MigrateEnv()
	if err != nil {
		t.Fatalf("MigrateEnv: %v", err)
	}
	if len(notes) == 0 || len(logged) != len(notes) {
		t.Fatalf("notes = %q, logged = %q", notes, logged)
	}
	assertUploadMigrated(t, dir, "2147483648", "2147483648")
	if text := readTestEnv(t, dir); !strings.Contains(text, "TELESRV_ADMIN_UI_PASSWORD=pw\n") || !strings.Contains(text, "TELESRV_ADMIN_API_ADDR=127.0.0.1:2599\n") {
		t.Fatalf("other lines changed:\n%s", text)
	}

	backups := envBackups(t, dir)
	if len(backups) != 1 {
		t.Fatalf("backups = %q, want one", backups)
	}
	saved, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != legacyUploadEnv {
		t.Fatalf("backup = %q, want the original .env", saved)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(backups[0]); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("backup mode = %v (%v), want 0600", info.Mode().Perm(), err)
		}
	}
	if !strings.Contains(notes[len(notes)-1], filepath.Base(backups[0])) {
		t.Fatalf("last note %q does not name the backup", notes[len(notes)-1])
	}

	// One-time: a second run changes nothing and makes no second backup.
	before := readTestEnv(t, dir)
	notes, err = m.MigrateEnv()
	if err != nil || notes != nil {
		t.Fatalf("second MigrateEnv = %q, %v; want nothing to do", notes, err)
	}
	if readTestEnv(t, dir) != before {
		t.Fatal("second MigrateEnv rewrote .env")
	}
	if got := envBackups(t, dir); len(got) != 1 {
		t.Fatalf("backups after re-run = %q, want still one", got)
	}
}

func TestMigrateEnvBothKeysPresentOnlyDropsOldKey(t *testing.T) {
	dir := t.TempDir()
	writeTestEnv(t, dir, "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT=1048576\n"+
		"TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM=3145728\n"+
		"TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES=2147483648\n")
	m := NewManager(dir)
	m.Logf = func(string, ...any) {}
	notes, err := m.MigrateEnv()
	if err != nil {
		t.Fatalf("MigrateEnv: %v", err)
	}
	if len(notes) != 2 || !strings.Contains(notes[0], "win") {
		t.Fatalf("notes = %q, want the new keys winning plus the backup", notes)
	}
	assertUploadMigrated(t, dir, "1048576", "3145728")
	if len(envBackups(t, dir)) != 1 {
		t.Fatal("no backup")
	}
}

func TestMigrateEnvNewKeysOnlyOrNoEnvIsNoOp(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	if notes, err := m.MigrateEnv(); err != nil || notes != nil {
		t.Fatalf("MigrateEnv without .env = %q, %v", notes, err)
	}
	const migrated = "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT=268435456\nTELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM=1073741824\n"
	writeTestEnv(t, dir, migrated)
	if notes, err := m.MigrateEnv(); err != nil || notes != nil {
		t.Fatalf("MigrateEnv on migrated .env = %q, %v", notes, err)
	}
	if readTestEnv(t, dir) != migrated || len(envBackups(t, dir)) != 0 {
		t.Fatal("a migrated .env was touched")
	}
}

// owpengram-ctl's startup hook migrates before the server reads .env, even
// when no secret needs generating (BootstrapEnv's no-write path).
func TestBootstrapEnvMigratesOldUploadKey(t *testing.T) {
	m := newBootstrapTestManager(t)
	writeTestEnv(t, m.Root, legacyUploadEnv)
	m.Logf = func(string, ...any) {}
	if _, err := m.BootstrapEnv(); err != nil {
		t.Fatalf("BootstrapEnv: %v", err)
	}
	assertUploadMigrated(t, m.Root, "2147483648", "2147483648")
	if len(envBackups(t, m.Root)) != 1 {
		t.Fatal("no backup")
	}
}

func copyRealTemplate(t *testing.T) string {
	t.Helper()
	tmpl, err := os.ReadFile(filepath.Join(findRepoRoot(t), ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(tmpl), config.DeprecatedUploadMaxFileBytesKey+"=") {
		t.Fatalf(".env.example still has %s", config.DeprecatedUploadMaxFileBytesKey)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env.example"), tmpl, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The panel reads what the server would use: before any rewrite the Storage &
// Media group already shows the old value under the new keys, and reading
// does not touch the file.
func TestReadEnvGroupsShowsMigratedUploadLimits(t *testing.T) {
	dir := copyRealTemplate(t)
	writeTestEnv(t, dir, legacyUploadEnv)
	groups, err := NewManager(dir).ReadEnvGroups()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, g := range groups {
		if !strings.HasPrefix(g.Title, "Storage") {
			continue
		}
		for _, f := range g.Fields {
			got[f.Key] = f.Value
		}
	}
	if got[config.UploadMaxFileBytesDefaultKey] != "2147483648" || got[config.UploadMaxFileBytesPremiumKey] != "2147483648" {
		t.Fatalf("Storage group upload fields = %q/%q, want 2147483648 for both", got[config.UploadMaxFileBytesDefaultKey], got[config.UploadMaxFileBytesPremiumKey])
	}
	if _, ok := got[config.DeprecatedUploadMaxFileBytesKey]; ok {
		t.Fatal("the old key is still a panel field")
	}
	if readTestEnv(t, dir) != legacyUploadEnv || len(envBackups(t, dir)) != 0 {
		t.Fatal("ReadEnvGroups rewrote .env")
	}
}

// Any save (here one that does not even touch the upload keys) must keep the
// old value under the new keys: the save rebuilds .env from .env.example,
// which no longer has the old key.
func TestWriteEnvValuesKeepsOldUploadValueUnderNewKeys(t *testing.T) {
	dir := copyRealTemplate(t)
	writeTestEnv(t, dir, legacyUploadEnv)
	m := NewManager(dir)
	m.Logf = func(string, ...any) {}
	if err := m.WriteEnvValues(map[string]string{"TELESRV_STORAGE_MAX_TOTAL_BYTES": "0"}); err != nil {
		t.Fatalf("WriteEnvValues: %v", err)
	}
	assertUploadMigrated(t, dir, "2147483648", "2147483648")
	if len(envBackups(t, dir)) != 1 {
		t.Fatal("no backup of the pre-migration .env")
	}

	// A Storage tab save writes the two keys it was given.
	if err := m.WriteEnvValues(map[string]string{
		config.UploadMaxFileBytesDefaultKey: "536870912",
		config.UploadMaxFileBytesPremiumKey: "4194304000",
	}); err != nil {
		t.Fatalf("WriteEnvValues: %v", err)
	}
	assertUploadMigrated(t, dir, "536870912", "4194304000")
	if len(envBackups(t, dir)) != 1 {
		t.Fatal("an already migrated save made another backup")
	}
}
