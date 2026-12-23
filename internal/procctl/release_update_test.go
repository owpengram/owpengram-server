package procctl

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"telesrv/internal/version"
)

func buildReleaseArchive(t *testing.T, top string, files map[string]string, windows bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	if windows {
		zw := zip.NewWriter(&buf)
		for name, body := range files {
			w, err := zw.Create(top + "/" + name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: top + "/" + name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func serveRelease(t *testing.T, tag string, archive []byte, digest string) *httptest.Server {
	t.Helper()
	name := releaseArchiveName(tag, runtime.GOOS, runtime.GOARCH)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": tag,
				"assets": []map[string]any{{
					"name": name, "size": len(archive), "digest": digest,
					"browser_download_url": srv.URL + "/asset",
				}},
			})
		case "/asset":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func nextRelease(t *testing.T) string {
	t.Helper()
	major, _, ok := version.Parse(version.Release)
	if !ok {
		t.Skipf("build has no release number (%q)", version.Release)
	}
	return "O" + strconv.Itoa(major+1)
}

func TestUpdateFromReleaseInstallsOnlyReleaseFiles(t *testing.T) {
	tag := nextRelease(t)
	top := strings.TrimSuffix(strings.TrimSuffix(releaseArchiveName(tag, runtime.GOOS, runtime.GOARCH), ".zip"), ".tar.gz")
	archive := buildReleaseArchive(t, top, map[string]string{
		"bin/owpengram-server":                  "new server",
		"bin/owpengram-admin-panel":             "new admin",
		"owpengram-ctl":                         "new ctl",
		".env.example":                          "TELESRV_DC=2\n",
		"data/langpack/en.json":                 "new langpack",
		"data/premium-promo/premium_promo.json": "new promo",
		"data/should-not-copy.txt":              "unmanaged",
	}, runtime.GOOS == "windows")
	sum := sha256.Sum256(archive)
	srv := serveRelease(t, tag, archive, "sha256:"+hex.EncodeToString(sum[:]))

	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("bin/owpengram-server", "old server")
	write(".env", "TELESRV_DC=4\n")
	write("data/db/keep.bin", "database")
	write("data/langpack/custom.json", "operator file")

	m := NewManager(root)
	m.ReleaseURL = srv.URL + "/latest"
	log, err := m.Update(context.Background())
	if err != nil {
		t.Fatalf("Update: %v\n%s", err, log)
	}
	read := func(rel string) string {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return "<missing>"
		}
		return string(data)
	}
	for rel, want := range map[string]string{
		"bin/owpengram-server":                  "new server",
		"bin/owpengram-admin-panel":             "new admin",
		"owpengram-ctl":                         "new ctl",
		".env.example":                          "TELESRV_DC=2\n",
		"data/langpack/en.json":                 "new langpack",
		".env":                                  "TELESRV_DC=4\n",
		"data/db/keep.bin":                      "database",
		"data/langpack/custom.json":             "operator file",
		"data/premium-promo/premium_promo.json": "new promo",
		"data/should-not-copy.txt":              "<missing>",
	} {
		if got := read(rel); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "data", releaseUpdateDirName)); !os.IsNotExist(err) {
		t.Errorf("update work dir left behind: %v", err)
	}
}

func TestUpdateFromReleaseRejectsDigestMismatch(t *testing.T) {
	tag := nextRelease(t)
	top := strings.TrimSuffix(strings.TrimSuffix(releaseArchiveName(tag, runtime.GOOS, runtime.GOARCH), ".zip"), ".tar.gz")
	archive := buildReleaseArchive(t, top, map[string]string{"bin/owpengram-server": "tampered"}, runtime.GOOS == "windows")
	srv := serveRelease(t, tag, archive, "sha256:"+strings.Repeat("0", 64))

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin", "owpengram-server"), []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewManager(root)
	m.ReleaseURL = srv.URL + "/latest"
	if _, err := m.Update(context.Background()); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("Update err = %v, want sha256 mismatch", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "bin", "owpengram-server")); string(data) != "old" {
		t.Fatalf("binary replaced despite bad digest: %q", data)
	}
}

func TestUpdateFromReleaseAlreadyUpToDate(t *testing.T) {
	if _, _, ok := version.Parse(version.Release); !ok {
		t.Skip("build has no release number")
	}
	srv := serveRelease(t, version.Release, []byte("unused"), "")
	m := NewManager(t.TempDir())
	m.ReleaseURL = srv.URL + "/latest"
	if _, err := m.Update(context.Background()); !errors.Is(err, ErrAlreadyUpToDate) {
		t.Fatalf("Update err = %v, want ErrAlreadyUpToDate", err)
	}
}

func TestSafeJoinRejectsEscapes(t *testing.T) {
	for _, name := range []string{"../evil", "a/../../evil", "/etc/passwd", ".."} {
		if _, err := safeJoin(t.TempDir(), name); err == nil {
			t.Errorf("safeJoin(%q) accepted an escaping path", name)
		}
	}
	if _, err := safeJoin(t.TempDir(), "top/bin/server"); err != nil {
		t.Errorf("safeJoin(normal) = %v", err)
	}
}
