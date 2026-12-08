package backup

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/embeddedpg"
)

// TestEmbeddedPostgresRoundTrip runs a real embedded PostgreSQL in a temp
// folder: back it up through a fake supervisor that really stops and starts
// it, change the data, restore, and check the restored database is the
// backed-up one. It needs the zonky binaries archive and is opt-in:
//
//	OWPG_BACKUP_E2E_PGCACHE=path/to/embedded-postgres-binaries-....txz go test ./internal/backup -run Embedded
func TestEmbeddedPostgresRoundTrip(t *testing.T) {
	txz := os.Getenv("OWPG_BACKUP_E2E_PGCACHE")
	if txz == "" {
		t.Skip("set OWPG_BACKUP_E2E_PGCACHE to a zonky embedded-postgres-binaries .txz to run")
	}
	port := 15987
	if v := os.Getenv("OWPG_BACKUP_E2E_PORT"); v != "" {
		port, _ = strconv.Atoi(v)
	}
	ctx := context.Background()
	env := envFrom(map[string]string{"TELESRV_EMBEDDED_POSTGRES_PORT": strconv.Itoa(port)})

	newRoot := func() string {
		root := t.TempDir()
		cache := filepath.Join(root, "data", "pgcache")
		if err := os.MkdirAll(cache, 0o755); err != nil {
			t.Fatal(err)
		}
		copyFile(t, txz, filepath.Join(cache, filepath.Base(txz)))
		writeFile(t, filepath.Join(root, ".env"), "TELESRV_POSTGRES_MODE=embedded\n")
		return root
	}
	start := func(root string) *embeddedpg.Server {
		srv, err := embeddedpg.Start(filepath.Join(root, "data", "postgres"), port, io.Discard)
		if err != nil {
			t.Fatalf("start embedded postgres: %v", err)
		}
		return srv
	}
	exec := func(sql string) {
		conn, err := pgx.Connect(ctx, embeddedpg.DSN(port))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	count := func() int64 {
		conn, err := pgx.Connect(ctx, embeddedpg.DSN(port))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		var n int64
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM backup_probe`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	root := newRoot()
	srv := start(root)
	exec(`CREATE TABLE schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)`)
	exec(`INSERT INTO schema_migrations VALUES (20261209030100, false)`)
	exec(`CREATE TABLE backup_probe (id int PRIMARY KEY, body text)`)
	exec(`INSERT INTO backup_probe SELECT g, repeat('x', 200) FROM generate_series(1, 5000) g`)
	writeFile(t, filepath.Join(root, "data", "blobs", "ab", "cd"), "media")

	// The fake supervisor stops and starts the real server, as owpengram-ctl does.
	hold := func(time.Duration) (func(), bool, error) {
		if err := srv.Stop(); err != nil {
			return func() {}, false, err
		}
		return func() { srv = start(root) }, true, nil
	}
	res, err := Backup(ctx, Options{Root: root, OutDir: filepath.Join(t.TempDir(), "out"), Env: env, Hold: hold})
	if err != nil {
		srv.Stop()
		t.Fatalf("Backup: %v", err)
	}
	if v := res.Manifest.Postgres.SchemaVersion; v == nil || *v != 20261209030100 {
		t.Errorf("schema version = %v", v)
	}
	t.Logf("database offline %.2fs, pgdata %d files", res.Manifest.Postgres.DBOfflineSeconds, res.Manifest.component(ComponentPostgres).Files)

	// The server is back after the backup; change the data and stop it.
	exec(`INSERT INTO backup_probe SELECT g, 'after' FROM generate_series(5001, 5100) g`)
	if n := count(); n != 5100 {
		t.Fatalf("count after backup = %d", n)
	}
	srv.Stop()

	if rep, err := Verify(res.Bundle); err != nil || !rep.OK() {
		t.Fatalf("verify: %v %v", err, rep.Problems)
	}

	// Restore onto a fresh install.
	fresh := newRoot()
	if _, err := Restore(ctx, RestoreOptions{Root: fresh, Bundle: res.Bundle, Env: env}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	srv2 := start(fresh)
	n := count()
	srv2.Stop()
	if n != 5000 {
		t.Fatalf("restored count = %d, want 5000", n)
	}

	// Restore over the changed original with --force.
	if _, err := Restore(ctx, RestoreOptions{Root: root, Bundle: res.Bundle, Env: env, Force: true}); err != nil {
		t.Fatalf("Restore --force: %v", err)
	}
	srv3 := start(root)
	n = count()
	srv3.Stop()
	if n != 5000 {
		t.Fatalf("force-restored count = %d, want 5000", n)
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}
