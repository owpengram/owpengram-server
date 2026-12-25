package embeddedpg

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestStartStopReal downloads and runs a real embedded PostgreSQL server --
// slow (first run fetches ~30MB) and needs outbound network access, so it's
// gated behind an env var rather than running in the default `go test
// ./...`, the same convention internal/loadtest uses for its own
// real-Postgres cases.
//
//	TELESRV_TEST_EMBEDDED_POSTGRES=1 go test ./internal/embeddedpg/ -run TestStartStopReal -v -count=1
//
// Manually verified beyond what this covers, on the actual target platform
// (Windows): a fresh start (schema migration + full app seed against it)
// and a simulated crash (hard-killed mid-run) followed by a clean restart
// on the same data directory, recovering without data loss or re-seeding.
func TestStartStopReal(t *testing.T) {
	if os.Getenv("TELESRV_TEST_EMBEDDED_POSTGRES") == "" {
		t.Skip("set TELESRV_TEST_EMBEDDED_POSTGRES=1 to run (downloads a real Postgres binary)")
	}

	dataDir := realDataDir(t)
	const port = 25599

	srv, err := Start(dataDir, port, io.Discard)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		if err := srv.Stop(); err != nil {
			t.Errorf("Stop: %v", err)
		}
		assertNothingLeft(t, dataDir)
	}()

	if got, want := srv.DSN(), DSN(port); got != want {
		t.Fatalf("DSN() = %q, want %q", got, want)
	}

	db, err := sql.Open("pgx", srv.DSN())
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var one int
	if err := db.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
		t.Fatalf("query: %v", err)
	}
	if one != 1 {
		t.Fatalf("SELECT 1 = %d, want 1", one)
	}
}

// realDataDir is a data folder for a real-PostgreSQL test. With
// TELESRV_TEST_EMBEDDED_POSTGRES_CACHE naming a folder that holds the
// binaries archive (embedded-postgres-binaries-*.txz, as a release archive
// ships it in data/pgcache) nothing is downloaded.
func realDataDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if cache := os.Getenv("TELESRV_TEST_EMBEDDED_POSTGRES_CACHE"); cache != "" {
		entries, err := os.ReadDir(cache)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, "pgcache"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			data, err := os.ReadFile(filepath.Join(cache, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "pgcache", e.Name()), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return filepath.Join(root, "postgres")
}

// assertNothingLeft checks that a stopped server left no process behind and
// that its folder can be moved (Windows refuses while anything holds it).
func assertNothingLeft(t *testing.T, dataDir string) {
	t.Helper()
	if n := killOrphans(dataDir); n != 0 {
		t.Errorf("%d PostgreSQL process(es) were still running after Stop", n)
	}
	if err := os.Rename(dataDir, dataDir+"-moved"); err != nil {
		t.Errorf("the data folder is still in use after Stop: %v", err)
		return
	}
	_ = os.Rename(dataDir+"-moved", dataDir)
}

func TestStopOnNilServerIsNoop(t *testing.T) {
	var srv *Server
	if err := srv.Stop(); err != nil {
		t.Fatalf("Stop() on nil *Server = %v, want nil", err)
	}
}

func TestDataDirReady(t *testing.T) {
	dir := t.TempDir()
	if dataDirReady(dir) {
		t.Fatal("empty data dir reads as ready")
	}
	if err := os.WriteFile(filepath.Join(dir, "PG_VERSION"), []byte("17\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !dataDirReady(dir) {
		t.Fatal("PG_VERSION 17 does not read as ready for", pgVersion)
	}
	if err := os.WriteFile(filepath.Join(dir, "PG_VERSION"), []byte("16\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dataDirReady(dir) {
		t.Fatal("a PostgreSQL 16 data dir reads as ready")
	}
}

func TestDLLNotFoundHint(t *testing.T) {
	for _, msg := range []string{"exited with 0xC0000135", "exit status 3221225781"} {
		if !isDLLNotFound(msg) {
			t.Errorf("isDLLNotFound(%q) = false", msg)
		}
	}
	if isDLLNotFound("exit status 1") {
		t.Error("isDLLNotFound(exit status 1) = true")
	}
}

func TestStopStaleOnEmptyDirIsNoop(t *testing.T) {
	if StopStale(t.TempDir()) {
		t.Fatal("StopStale found something to stop in an empty folder")
	}
}
