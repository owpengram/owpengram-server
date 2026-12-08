package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// noEnv isolates tests from TELESRV_* variables of the machine running them.
func noEnv(string) string { return "" }

func envFrom(kv map[string]string) LookupFunc {
	return func(k string) string { return kv[k] }
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// makeInstall lays out a small installation with every kind of content.
func makeInstall(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		".env":                                               "TELESRV_POSTGRES_MODE=embedded\nTELESRV_ADMIN_UI_PASSWORD=secret\n",
		"data/postgres/data/PG_VERSION":                      "17\n",
		"data/postgres/data/global/pg_control":               "control",
		"data/postgres/data/base/1/1259":                     strings.Repeat("x", 9000),
		"data/postgres/data/pg_wal/000000010000000000000001": "wal",
		"data/postgres/runtime/bin/postgres":                 "binary",
		"data/pgcache/embedded.txz":                          "cache",
		"data/blobs/ab/cdef":                                 "blob-1",
		"data/blobs/12/3456":                                 "blob-2",
		"data/blob-staging/upload.part":                      "partial",
		"data/maptiles/1/2/3.png":                            "tile",
		"data/langpack/en.json":                              `{"a":"b"}`,
		"data/sticker-seed/pack.json":                        `{}`,
		"data/server_rsa.pem":                                "RSA PRIVATE KEY",
		"data/identity/ed25519.key":                          "identity key",
		"data/telegram-login/signing-keys.json":              "signing",
	}
	for rel, content := range files {
		writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), content)
	}
}

type fakeHold struct {
	calls, releases int
	held            bool
	err             error
	during          func()
}

func (f *fakeHold) hold(time.Duration) (func(), bool, error) {
	f.calls++
	if f.err != nil {
		return func() {}, false, f.err
	}
	if f.during != nil {
		f.during()
	}
	return func() { f.releases++ }, f.held, nil
}

func noSchema(context.Context, string) (int64, bool, error) {
	return 0, false, errors.New("not reachable in tests")
}

func fixedSchema(v int64) SchemaFunc {
	return func(context.Context, string) (int64, bool, error) { return v, false, nil }
}

var clock = func() time.Time { return time.Date(2026, 12, 8, 15, 30, 0, 0, time.UTC) }

func runBackup(t *testing.T, root string, mutate func(*Options)) (*Result, *fakeHold) {
	t.Helper()
	h := &fakeHold{held: true}
	opts := Options{Root: root, OutDir: filepath.Join(t.TempDir(), "out"), Env: noEnv, Hold: h.hold, Schema: fixedSchema(20261209030100), Now: clock}
	if mutate != nil {
		mutate(&opts)
	}
	res, err := Backup(context.Background(), opts)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	return res, h
}

func archiveNames(t *testing.T, file string, gz bool) []string {
	t.Helper()
	var names []string
	if err := walkArchive(file, gz, func(e archiveEntry, _ io.Reader) error {
		if !e.Dir {
			names = append(names, e.Name)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	return names
}

func treeFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		data, _ := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	return out
}

func TestBackupVerifyRestoreRoundTrip(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)
	res, h := runBackup(t, root, nil)

	if h.calls != 1 || h.releases != 1 {
		t.Fatalf("hold calls=%d releases=%d, want 1/1", h.calls, h.releases)
	}
	man := res.Manifest
	if man.Postgres.Mode != "embedded" || man.Postgres.ServerVersion != "17" || !man.Postgres.SupervisorHeld {
		t.Fatalf("postgres info = %+v", man.Postgres)
	}
	if man.Postgres.SchemaVersion == nil || *man.Postgres.SchemaVersion != 20261209030100 {
		t.Fatalf("schema version not recorded: %+v", man.Postgres)
	}
	want := map[string]int64{ComponentPostgres: 4, ComponentMedia: 2, ComponentData: 2, ComponentConfig: 4}
	for name, files := range want {
		c := man.component(name)
		if c == nil {
			t.Fatalf("component %s missing", name)
		}
		if c.Files != files {
			t.Errorf("%s: %d files, want %d", name, c.Files, files)
		}
	}

	// What goes where.
	if got := archiveNames(t, filepath.Join(res.Bundle, artifactPGData), true); strings.Join(got, ",") != "pgdata/PG_VERSION,pgdata/base/1/1259,pgdata/global/pg_control,pgdata/pg_wal/000000010000000000000001" {
		t.Errorf("postgres archive = %v", got)
	}
	if got := archiveNames(t, filepath.Join(res.Bundle, artifactData), true); strings.Join(got, ",") != "data/langpack/en.json,data/sticker-seed/pack.json" {
		t.Errorf("data archive = %v (caches, media, database and keys must stay out)", got)
	}
	if got := archiveNames(t, filepath.Join(res.Bundle, artifactConfig), true); strings.Join(got, ",") != "files/.env,files/data/identity/ed25519.key,files/data/server_rsa.pem,files/data/telegram-login/signing-keys.json" {
		t.Errorf("config archive = %v", got)
	}

	// SHA256SUMS is sha256sum(1) text format and covers everything.
	sums, err := os.ReadFile(filepath.Join(res.Bundle, sumsName))
	if err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`^[0-9a-f]{64}  [A-Za-z0-9._-]+$`)
	lines := strings.Split(strings.TrimSpace(string(sums)), "\n")
	if len(lines) != 5 {
		t.Errorf("SHA256SUMS has %d lines, want 5 (4 artifacts + manifest)", len(lines))
	}
	for _, l := range lines {
		if !line.MatchString(l) {
			t.Errorf("bad SHA256SUMS line %q", l)
		}
	}

	if runtime.GOOS != "windows" {
		entries, _ := os.ReadDir(res.Bundle)
		for _, e := range entries {
			info, _ := e.Info()
			if info.Mode().Perm() != 0o600 {
				t.Errorf("%s has mode %v, want 0600", e.Name(), info.Mode().Perm())
			}
		}
		if info, _ := os.Stat(res.Bundle); info.Mode().Perm() != 0o700 {
			t.Errorf("bundle folder mode %v, want 0700", info.Mode().Perm())
		}
	}

	rep, err := Verify(res.Bundle)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() || len(rep.Checked) != 4 {
		t.Fatalf("verify: problems=%v checked=%v", rep.Problems, rep.Checked)
	}

	// Restore into an empty folder: no --force needed.
	target := t.TempDir()
	rres, err := Restore(context.Background(), RestoreOptions{Root: target, Bundle: res.Bundle, Env: noEnv, SupervisorRunning: func() bool { return false }, Now: clock})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if len(rres.MovedAside) != 0 {
		t.Errorf("moved aside in an empty target: %v", rres.MovedAside)
	}
	got := treeFiles(t, target)
	orig := treeFiles(t, root)
	for rel, content := range orig {
		excluded := strings.HasPrefix(rel, "data/postgres/runtime/") || strings.HasPrefix(rel, "data/pgcache/") ||
			strings.HasPrefix(rel, "data/blob-staging/") || strings.HasPrefix(rel, "data/maptiles/")
		if excluded {
			if _, ok := got[rel]; ok {
				t.Errorf("%s should not be restored", rel)
			}
			continue
		}
		if got[rel] != content {
			t.Errorf("%s: restored %q, want %q", rel, got[rel], content)
		}
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(target, "data", "postgres", "data")); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("restored PGDATA mode: %v %v", info, err)
		}
	}
}

func TestRestoreNeedsForceAndNeverDeletes(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)
	res, _ := runBackup(t, root, nil)

	// The install changes after the backup.
	writeFile(t, filepath.Join(root, "data", "postgres", "data", "base", "1", "1259"), "newer rows")
	writeFile(t, filepath.Join(root, "data", "blobs", "new", "blob"), "new media")
	writeFile(t, filepath.Join(root, ".env"), "TELESRV_POSTGRES_MODE=embedded\nTELESRV_ADMIN_UI_PASSWORD=changed\n")
	before := treeFiles(t, root)

	opts := RestoreOptions{Root: root, Bundle: res.Bundle, Env: noEnv, SupervisorRunning: func() bool { return false }, Now: clock}
	_, err := Restore(context.Background(), opts)
	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("restore over existing data without --force: err=%v, want ConflictError", err)
	}
	joined := strings.Join(conflict.Paths, "\n")
	for _, want := range []string{".env", filepath.Join("data", "postgres", "data"), filepath.Join("data", "blobs")} {
		if !strings.Contains(joined, want) {
			t.Errorf("conflicts %v do not mention %s", conflict.Paths, want)
		}
	}
	if strings.Contains(joined, "en.json") {
		t.Errorf("identical file reported as a conflict: %v", conflict.Paths)
	}
	if after := treeFiles(t, root); len(after) != len(before) {
		t.Fatalf("a refused restore changed the install")
	}

	opts.Force = true
	rres, err := Restore(context.Background(), opts)
	if err != nil {
		t.Fatalf("Restore --force: %v", err)
	}
	ts := "20261208-153000"
	moved := map[string]bool{}
	for _, p := range rres.MovedAside {
		moved[p] = true
	}
	for _, p := range []string{
		filepath.Join(root, ".env.pre-restore-"+ts),
		filepath.Join(root, "data", "postgres", "data.pre-restore-"+ts),
		filepath.Join(root, "data", "blobs.pre-restore-"+ts),
	} {
		if !moved[p] {
			t.Errorf("%s not reported as moved aside (got %v)", p, rres.MovedAside)
		}
		if _, err := os.Stat(p); err != nil {
			t.Errorf("moved-aside %s missing: %v", p, err)
		}
	}
	after := treeFiles(t, root)
	if after[".env"] != "TELESRV_POSTGRES_MODE=embedded\nTELESRV_ADMIN_UI_PASSWORD=secret\n" {
		t.Errorf(".env not restored: %q", after[".env"])
	}
	if after[".env.pre-restore-"+ts] != "TELESRV_POSTGRES_MODE=embedded\nTELESRV_ADMIN_UI_PASSWORD=changed\n" {
		t.Errorf("old .env not kept")
	}
	if after["data/postgres/data/base/1/1259"] != strings.Repeat("x", 9000) {
		t.Errorf("database not restored")
	}
	if after["data/postgres/data.pre-restore-"+ts+"/base/1/1259"] != "newer rows" {
		t.Errorf("old database not kept")
	}
	if after["data/blobs.pre-restore-"+ts+"/new/blob"] != "new media" {
		t.Errorf("old media not kept")
	}
	if _, ok := after["data/blobs/new/blob"]; ok {
		t.Errorf("media folder is not the backed-up one")
	}
	if after["data/postgres/runtime/bin/postgres"] != "binary" {
		t.Errorf("PostgreSQL binaries next to PGDATA were touched")
	}
	for rel := range after {
		if strings.Contains(rel, ".restoring-") {
			t.Errorf("leftover staging file %s", rel)
		}
	}
}

func TestRestoreRefusesWhileRunning(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)
	res, _ := runBackup(t, root, nil)
	_, err := Restore(context.Background(), RestoreOptions{Root: t.TempDir(), Bundle: res.Bundle, Env: noEnv, SupervisorRunning: func() bool { return true }})
	if err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("err = %v, want refusal while running", err)
	}

	// A postmaster.pid in the target means PostgreSQL is (or was) running:
	// refused even with --force.
	target := t.TempDir()
	writeFile(t, filepath.Join(target, "data", "postgres", "data", "postmaster.pid"), "123")
	_, err = Restore(context.Background(), RestoreOptions{Root: target, Bundle: res.Bundle, Env: noEnv, Force: true, Now: clock})
	if err == nil || !strings.Contains(err.Error(), "postmaster.pid") {
		t.Fatalf("err = %v, want postmaster.pid refusal", err)
	}
}

func TestRestoreRefusesCorruptBundle(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)
	res, _ := runBackup(t, root, nil)
	corrupt(t, filepath.Join(res.Bundle, artifactMedia))
	target := t.TempDir()
	_, err := Restore(context.Background(), RestoreOptions{Root: target, Bundle: res.Bundle, Env: noEnv})
	if err == nil || !strings.Contains(err.Error(), "verification") {
		t.Fatalf("err = %v, want verification failure", err)
	}
	if empty, _ := dirEmpty(target); !empty {
		t.Fatal("a refused restore wrote files")
	}
}

func corrupt(t *testing.T, p string) {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 0xff
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyFindsProblems(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)

	t.Run("corrupt artifact", func(t *testing.T) {
		res, _ := runBackup(t, root, nil)
		corrupt(t, filepath.Join(res.Bundle, artifactData))
		rep, err := Verify(res.Bundle)
		if err != nil {
			t.Fatal(err)
		}
		if rep.OK() || !strings.Contains(strings.Join(rep.Problems, "\n"), "data.tar.gz: checksum mismatch") {
			t.Fatalf("problems = %v", rep.Problems)
		}
	})
	t.Run("missing artifact", func(t *testing.T) {
		res, _ := runBackup(t, root, nil)
		os.Remove(filepath.Join(res.Bundle, artifactConfig))
		rep, _ := Verify(res.Bundle)
		if rep.OK() || !strings.Contains(strings.Join(rep.Problems, "\n"), "config.tar.gz: missing") {
			t.Fatalf("problems = %v", rep.Problems)
		}
	})
	t.Run("count mismatch", func(t *testing.T) {
		res, _ := runBackup(t, root, nil)
		man, err := ReadManifest(res.Bundle)
		if err != nil {
			t.Fatal(err)
		}
		man.component(ComponentMedia).Files = 3
		rewriteManifest(t, res.Bundle, man)
		rep, _ := Verify(res.Bundle)
		if rep.OK() || !strings.Contains(strings.Join(rep.Problems, "\n"), "media.tar: 2 files, manifest says 3") {
			t.Fatalf("problems = %v", rep.Problems)
		}
	})
	t.Run("truncated archive with matching checksum", func(t *testing.T) {
		res, _ := runBackup(t, root, nil)
		p := filepath.Join(res.Bundle, artifactMedia)
		data, _ := os.ReadFile(p)
		os.WriteFile(p, data[:600], 0o600)
		man, _ := ReadManifest(res.Bundle)
		c := man.component(ComponentMedia)
		c.SHA256, _ = fileSHA256(p)
		c.Size = 600
		rewriteManifest(t, res.Bundle, man)
		rep, _ := Verify(res.Bundle)
		if rep.OK() || !strings.Contains(strings.Join(rep.Problems, "\n"), "media.tar: unreadable") {
			t.Fatalf("problems = %v", rep.Problems)
		}
	})
	t.Run("not a postgres data folder", func(t *testing.T) {
		res, _ := runBackup(t, root, nil)
		p := filepath.Join(res.Bundle, artifactPGData)
		os.Remove(p)
		st, err := writeArchive(context.Background(), p, true, []treeSource{{root: filepath.Join(root, "data", "langpack"), prefix: prefixPGData}})
		if err != nil {
			t.Fatal(err)
		}
		man, _ := ReadManifest(res.Bundle)
		c := man.component(ComponentPostgres)
		c.SHA256, c.Files, c.Bytes = st.SHA256, st.Files, st.Bytes
		fi, _ := os.Stat(p)
		c.Size = fi.Size()
		rewriteManifest(t, res.Bundle, man)
		rep, _ := Verify(res.Bundle)
		if rep.OK() || !strings.Contains(strings.Join(rep.Problems, "\n"), "PG_VERSION is missing") {
			t.Fatalf("problems = %v", rep.Problems)
		}
	})
}

// rewriteManifest replaces MANIFEST.json and regenerates SHA256SUMS from it.
func rewriteManifest(t *testing.T, bundle string, man *Manifest) {
	t.Helper()
	os.Remove(filepath.Join(bundle, manifestName))
	os.Remove(filepath.Join(bundle, sumsName))
	if err := writeJSONFile(filepath.Join(bundle, manifestName), man); err != nil {
		t.Fatal(err)
	}
	sums := map[string]string{}
	for _, c := range man.Components {
		sums[c.Artifact] = c.SHA256
	}
	sums[manifestName], _ = fileSHA256(filepath.Join(bundle, manifestName))
	if err := writeSums(bundle, sums); err != nil {
		t.Fatal(err)
	}
}

func TestBackupRefusesUnsupervisedRunningPostgres(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)
	writeFile(t, filepath.Join(root, "data", "postgres", "data", "postmaster.pid"), "4242")
	out := filepath.Join(t.TempDir(), "out")
	h := &fakeHold{held: false} // no supervisor running
	_, err := Backup(context.Background(), Options{Root: root, OutDir: out, Env: noEnv, Hold: h.hold, Schema: noSchema, Now: clock})
	if err == nil || !strings.Contains(err.Error(), "postmaster.pid") {
		t.Fatalf("err = %v, want refusal", err)
	}
	if h.releases != 1 {
		t.Errorf("hold released %d times, want 1", h.releases)
	}
	if empty, _ := dirEmpty(out); !empty {
		t.Errorf("failed backup left files in %s", out)
	}
}

func TestBackupHoldFailure(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)
	out := filepath.Join(t.TempDir(), "out")
	h := &fakeHold{err: errors.New("owpengram-ctl did not stop the server")}
	_, err := Backup(context.Background(), Options{Root: root, OutDir: out, Env: noEnv, Hold: h.hold, Schema: noSchema, Now: clock})
	if err == nil || !strings.Contains(err.Error(), "did not stop") {
		t.Fatalf("err = %v", err)
	}
	if empty, _ := dirEmpty(out); !empty {
		t.Errorf("failed backup left files in %s", out)
	}
}

func TestBackupWaitsForPostgresToStop(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)
	pid := filepath.Join(root, "data", "postgres", "data", "postmaster.pid")
	writeFile(t, pid, "4242")
	h := &fakeHold{held: true, during: func() {
		// The supervisor stops PostgreSQL shortly after acknowledging.
		go func() { time.Sleep(300 * time.Millisecond); os.Remove(pid) }()
	}}
	res, err := Backup(context.Background(), Options{Root: root, OutDir: filepath.Join(t.TempDir(), "out"), Env: noEnv, Hold: h.hold, Schema: noSchema, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range archiveNames(t, filepath.Join(res.Bundle, artifactPGData), true) {
		if strings.HasSuffix(n, "postmaster.pid") {
			t.Fatal("postmaster.pid archived")
		}
	}
	if !strings.Contains(strings.Join(res.Manifest.Notes, "\n"), "schema version not recorded") {
		t.Errorf("notes = %v", res.Manifest.Notes)
	}
}

func TestBackupMediaOptions(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)

	res, _ := runBackup(t, root, func(o *Options) { o.NoMedia = true })
	if res.Manifest.component(ComponentMedia) != nil {
		t.Error("--no-media still wrote media")
	}

	res, _ = runBackup(t, root, func(o *Options) {
		o.Env = envFrom(map[string]string{"TELESRV_BLOB_BACKEND": "s3"})
	})
	if res.Manifest.component(ComponentMedia) != nil || res.Manifest.BlobBackend != "s3" {
		t.Error("S3 media should be skipped")
	}
	if !strings.Contains(strings.Join(res.Manifest.Notes, "\n"), "NOT in this bundle") {
		t.Errorf("no S3 note: %v", res.Manifest.Notes)
	}
	// A restore of an S3 bundle leaves the media folder alone.
	rep, _ := Verify(res.Bundle)
	if !rep.OK() {
		t.Fatal(rep.Problems)
	}
}

func TestBackupExternalNeedsPGDump(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)
	out := filepath.Join(t.TempDir(), "out")
	_, err := Backup(context.Background(), Options{
		Root: root, OutDir: out, Now: clock, Schema: noSchema,
		Env:      envFrom(map[string]string{"TELESRV_POSTGRES_MODE": "external", "TELESRV_POSTGRES_DSN": "postgres://u:p@db:5432/x"}),
		LookPath: func(string) (string, error) { return "", errors.New("not found") },
	})
	if err == nil || !strings.Contains(err.Error(), "pg_dump") {
		t.Fatalf("err = %v, want a pg_dump message", err)
	}
	if empty, _ := dirEmpty(out); !empty {
		t.Errorf("failed backup left files in %s", out)
	}
}

func TestRestoreExternalDumpRules(t *testing.T) {
	// Build a bundle by hand with a fake pg_dump artifact.
	bundle := t.TempDir()
	dump := "-- Dumped from database version 17.2\nSELECT 1;\n" + pgDumpCompleteMarker + "\n"
	p := filepath.Join(bundle, artifactPGDump)
	f, _ := os.Create(p)
	gz := gzip.NewWriter(f)
	gz.Write([]byte(dump))
	gz.Close()
	f.Close()
	sum, _ := fileSHA256(p)
	fi, _ := os.Stat(p)
	man := &Manifest{Format: FormatVersion, Postgres: PostgresInfo{Mode: "external"}, BlobBackend: "localfs",
		Components: []Component{{Name: ComponentPostgres, Artifact: artifactPGDump, Format: "sql.gz", Bytes: int64(len(dump)), Size: fi.Size(), SHA256: sum}}}
	rewriteManifest(t, bundle, man)
	if rep, _ := Verify(bundle); !rep.OK() {
		t.Fatalf("verify: %v", rep.Problems)
	}

	// Embedded target: refused.
	_, err := Restore(context.Background(), RestoreOptions{Root: t.TempDir(), Bundle: bundle, Env: noEnv})
	if err == nil || !strings.Contains(err.Error(), "embedded") {
		t.Fatalf("err = %v", err)
	}
	ext := envFrom(map[string]string{"TELESRV_POSTGRES_MODE": "external", "TELESRV_POSTGRES_DSN": "postgres://u:p@db/x"})
	// No psql: refused.
	_, err = Restore(context.Background(), RestoreOptions{Root: t.TempDir(), Bundle: bundle, Env: ext,
		LookPath: func(string) (string, error) { return "", errors.New("nope") }})
	if err == nil || !strings.Contains(err.Error(), "psql") {
		t.Fatalf("err = %v", err)
	}
	// Database with tables: refused without --force.
	_, err = Restore(context.Background(), RestoreOptions{Root: t.TempDir(), Bundle: bundle, Env: ext,
		LookPath:          func(string) (string, error) { return "psql", nil },
		DatabaseHasTables: func(context.Context, string) (bool, error) { return true, nil }})
	var conflict *ConflictError
	if !errors.As(err, &conflict) || strings.Contains(err.Error(), ":p@") {
		t.Fatalf("err = %v (want a conflict, without the password)", err)
	}

	// A truncated dump fails verification.
	f, _ = os.Create(p)
	gz = gzip.NewWriter(f)
	gz.Write([]byte("SELECT 1;\n"))
	gz.Close()
	f.Close()
	sum, _ = fileSHA256(p)
	fi, _ = os.Stat(p)
	man.Components[0].SHA256, man.Components[0].Size, man.Components[0].Bytes = sum, fi.Size(), 10
	rewriteManifest(t, bundle, man)
	if rep, _ := Verify(bundle); rep.OK() || !strings.Contains(strings.Join(rep.Problems, "\n"), "truncated") {
		t.Fatalf("problems = %v", rep.Problems)
	}
}

func TestSafeEntryName(t *testing.T) {
	good := map[string]string{"a": "a", "a/b/": "a/b", "data/x.json": "data/x.json", "./a": "a"}
	for in, want := range good {
		got, err := safeEntryName(in)
		if err != nil || got != want {
			t.Errorf("safeEntryName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "/etc/passwd", "../x", "a/../../x", "..", `a\b`, "C:/x", "c:x", "a/\x00"} {
		if _, err := safeEntryName(bad); err == nil {
			t.Errorf("safeEntryName(%q) accepted", bad)
		}
	}
}

func TestExtractRejectsPathTraversal(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "evil.tar")
	f, _ := os.Create(p)
	tw := tar.NewWriter(f)
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "blobs/../../escaped", Size: 1, Mode: 0o644})
	tw.Write([]byte("x"))
	tw.Close()
	f.Close()
	target := filepath.Join(dir, "t")
	if _, err := extractArchive(p, false, target, "blobs", nil); err == nil {
		t.Fatal("path traversal accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "escaped")); err == nil {
		t.Fatal("file written outside the target")
	}

	// Symlinks are never produced and never accepted.
	p2 := filepath.Join(dir, "link.tar")
	f, _ = os.Create(p2)
	tw = tar.NewWriter(f)
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: "blobs/l", Linkname: "/etc"})
	tw.Close()
	f.Close()
	if err := walkArchive(p2, false, func(archiveEntry, io.Reader) error { return nil }); err == nil {
		t.Fatal("symlink member accepted")
	}
}

func TestSplitPassword(t *testing.T) {
	cases := []struct{ in, dsn, pw string }{
		{"postgres://u:s3cr%40t@h:5432/db?sslmode=disable", "postgres://u@h:5432/db?sslmode=disable", "s3cr@t"},
		{"postgres://u@h/db", "postgres://u@h/db", ""},
		{"host=h user=u password=abc dbname=d", "host=h user=u dbname=d", "abc"},
		{"host=h password='a b\\'c' dbname=d", "host=h dbname=d", "a b'c"},
	}
	for _, c := range cases {
		dsn, pw := splitPassword(c.in)
		if dsn != c.dsn || pw != c.pw {
			t.Errorf("splitPassword(%q) = %q, %q; want %q, %q", c.in, dsn, pw, c.dsn, c.pw)
		}
	}
}

func TestLayoutEnvOverridesDotEnv(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".env"), "TELESRV_BLOB_DIR=media\nTELESRV_EMBEDDED_POSTGRES_DIR=pg\nTELESRV_EMBEDDED_POSTGRES_PORT=17000\n")
	l, err := ResolveLayout(root, envFrom(map[string]string{"TELESRV_BLOB_DIR": filepath.Join(root, "elsewhere")}))
	if err != nil {
		t.Fatal(err)
	}
	if l.BlobDir != filepath.Join(root, "elsewhere") {
		t.Errorf("BlobDir = %s", l.BlobDir)
	}
	if l.PGData != filepath.Join(root, "pg", "data") || l.PGCache != filepath.Join(root, "pgcache") || l.PGPort != 17000 {
		t.Errorf("pg layout = %s %s %d", l.PGData, l.PGCache, l.PGPort)
	}
	if !strings.Contains(l.DSN, ":17000/") {
		t.Errorf("DSN = %s", l.DSN)
	}
}

func TestConfigOutsideRoot(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)
	keyDir := t.TempDir()
	key := filepath.Join(keyDir, "rsa.pem")
	writeFile(t, key, "external key")
	res, _ := runBackup(t, root, func(o *Options) {
		o.Env = envFrom(map[string]string{"TELESRV_RSA_KEY": key})
	})
	var found bool
	for _, cp := range res.Manifest.ConfigPaths {
		if cp.Path == key && strings.HasPrefix(cp.Name, "external/") {
			found = true
		}
	}
	if !found {
		t.Fatalf("external key not recorded: %+v", res.Manifest.ConfigPaths)
	}
	// data/server_rsa.pem is no longer a configured key, so it rides in data.
	if names := archiveNames(t, filepath.Join(res.Bundle, artifactData), true); !contains(names, "data/server_rsa.pem") {
		t.Errorf("data archive = %v", names)
	}
	// Restoring elsewhere puts the key back at its absolute path (identical
	// content: nothing to move aside).
	rres, err := Restore(context.Background(), RestoreOptions{Root: t.TempDir(), Bundle: res.Bundle, Env: noEnv, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	if len(rres.MovedAside) != 0 {
		t.Errorf("moved = %v", rres.MovedAside)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestManifestJSONShape(t *testing.T) {
	root := t.TempDir()
	makeInstall(t, root)
	res, _ := runBackup(t, root, nil)
	data, err := os.ReadFile(filepath.Join(res.Bundle, manifestName))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"format", "created_at", "tool", "os", "postgres", "components", "config_paths"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("manifest has no %q", k)
		}
	}
	if strings.Contains(string(data), "secret") {
		t.Error("manifest leaks .env content")
	}
}
