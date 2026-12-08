// Package backup writes, verifies and restores a backup bundle of one
// owpengram installation: the database, local media, the data folder and the
// configuration (.env plus key files).
//
// A bundle is a plain folder:
//
//	owpengram-backup-20261208-153000/
//	  MANIFEST.json     what was backed up, from where, with counts and hashes
//	  SHA256SUMS        sha256sum(1) format; `sha256sum -c SHA256SUMS` works
//	  postgres.tar.gz   embedded PostgreSQL: a cold copy of PGDATA
//	  postgres.sql.gz   external PostgreSQL: pg_dump plain SQL (instead)
//	  media.tar         local blob storage (absent for S3 or --no-media)
//	  data.tar.gz       the rest of data/ (language packs, sticker seeds, ...)
//	  config.tar.gz     .env and key files -- SECRETS
//
// The embedded PostgreSQL ships no pg_dump, so its data folder is copied
// while it is stopped: owpengram-ctl is asked (procctl.Manager.Hold) to stop
// owpengram-server and PostgreSQL for the length of the copy and to start
// them again afterwards. Media is copied online, after the database, so every
// blob the database knows about is already on disk when the copy starts.
package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/config"
	"telesrv/internal/version"
)

// HoldFunc stops owpengram-server and the embedded PostgreSQL for the length
// of a cold copy (see procctl.Manager.Hold). held is false when nothing was
// running; release must always be called.
type HoldFunc func(timeout time.Duration) (release func(), held bool, err error)

// SchemaFunc reads golang-migrate's schema_migrations row.
type SchemaFunc func(ctx context.Context, dsn string) (version int64, dirty bool, err error)

// Options configures Backup.
type Options struct {
	Root    string
	OutDir  string // default <root>/backups
	NoMedia bool

	Env  LookupFunc // default os.Getenv
	Hold HoldFunc   // required for embedded PostgreSQL
	// HoldTimeout bounds the wait for the supervisor to stop everything.
	HoldTimeout time.Duration
	Schema      SchemaFunc                        // default: pgx query
	LookPath    func(file string) (string, error) // default exec.LookPath
	Now         func() time.Time
	Log         io.Writer // progress lines; nil = silent
}

// Result is what Backup made.
type Result struct {
	Bundle   string
	Manifest *Manifest
}

func (o *Options) defaults() {
	if o.Env == nil {
		o.Env = os.Getenv
	}
	if o.HoldTimeout <= 0 {
		o.HoldTimeout = 2 * time.Minute
	}
	if o.Schema == nil {
		o.Schema = querySchemaVersion
	}
	if o.LookPath == nil {
		o.LookPath = lookPath
	}
	if o.Now == nil {
		o.Now = time.Now
	}
}

func (o *Options) logf(format string, args ...any) {
	if o.Log != nil {
		fmt.Fprintf(o.Log, format+"\n", args...)
	}
}

// Backup writes a new bundle under opts.OutDir. On failure the partial
// bundle folder (created by this call) is removed.
func Backup(ctx context.Context, opts Options) (res *Result, err error) {
	opts.defaults()
	layout, err := ResolveLayout(opts.Root, opts.Env)
	if err != nil {
		return nil, err
	}
	outDir := opts.OutDir
	if outDir == "" {
		outDir = filepath.Join(layout.Root, "backups")
	}
	if outDir, err = filepath.Abs(outDir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return nil, err
	}
	started := opts.Now()
	bundle := filepath.Join(outDir, "owpengram-backup-"+started.UTC().Format("20060102-150405"))
	if err := os.Mkdir(bundle, 0o700); err != nil {
		return nil, fmt.Errorf("create bundle folder: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(bundle)
		}
	}()

	host, _ := os.Hostname()
	man := &Manifest{
		Format:      FormatVersion,
		CreatedAt:   started.UTC(),
		Tool:        toolInfo(),
		Host:        host,
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		Postgres:    PostgresInfo{Mode: layout.PostgresMode},
		BlobBackend: layout.BlobBackend,
	}
	note := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		man.Notes = append(man.Notes, msg)
	}
	sums := map[string]string{}
	add := func(c Component) error {
		info, err := os.Stat(filepath.Join(bundle, c.Artifact))
		if err != nil {
			return err
		}
		c.Size = info.Size()
		man.Components = append(man.Components, c)
		sums[c.Artifact] = c.SHA256
		return nil
	}

	// 1. Database.
	switch layout.PostgresMode {
	case config.PostgresModeEmbedded:
		c, err := backupEmbedded(ctx, &opts, layout, bundle, man, note)
		if err != nil {
			return nil, err
		}
		if c != nil {
			if err := add(*c); err != nil {
				return nil, err
			}
		}
	default:
		c, err := backupExternal(ctx, &opts, layout, bundle, man, note)
		if err != nil {
			return nil, err
		}
		if err := add(*c); err != nil {
			return nil, err
		}
	}

	// 2. Media, online, after the database snapshot.
	switch {
	case opts.NoMedia:
		note("media skipped (--no-media)")
	case layout.BlobBackend != "localfs":
		note("media is in S3 (%s backend) and is NOT in this bundle; back up the bucket with the storage provider's tools", layout.BlobBackend)
	default:
		if _, err := os.Stat(layout.BlobDir); errors.Is(err, os.ErrNotExist) {
			note("media folder %s does not exist; nothing to copy", displayPath(layout.Root, layout.BlobDir))
			break
		}
		opts.logf("copying media from %s ...", layout.BlobDir)
		st, err := writeArchive(ctx, filepath.Join(bundle, artifactMedia), false, []treeSource{{root: layout.BlobDir, prefix: prefixMedia}})
		if err != nil {
			return nil, fmt.Errorf("media: %w", err)
		}
		if st.Skipped > 0 {
			note("media: %d entries skipped (symlinks, special files or files deleted during the copy)", st.Skipped)
		}
		if err := add(Component{Name: ComponentMedia, Artifact: artifactMedia, Format: "tar", Source: displayPath(layout.Root, layout.BlobDir), Files: st.Files, Bytes: st.Bytes, Skipped: st.Skipped, SHA256: st.SHA256}); err != nil {
			return nil, err
		}
	}

	// 3. The rest of data/.
	if info, err := os.Stat(layout.DataDir); err == nil && info.IsDir() {
		skip := dataSkipper(layout, outDir)
		opts.logf("copying %s ...", layout.DataDir)
		st, err := writeArchive(ctx, filepath.Join(bundle, artifactData), true, []treeSource{{root: layout.DataDir, prefix: prefixData, skip: skip}})
		if err != nil {
			return nil, fmt.Errorf("data: %w", err)
		}
		if st.Skipped > 0 {
			note("data: %d entries skipped (symlinks, special files or files deleted during the copy)", st.Skipped)
		}
		if err := add(Component{Name: ComponentData, Artifact: artifactData, Format: "tar.gz", Source: "data", Files: st.Files, Bytes: st.Bytes, Skipped: st.Skipped, SHA256: st.SHA256}); err != nil {
			return nil, err
		}
	}

	// 4. Configuration and keys.
	var sources []treeSource
	external := 0
	for _, p := range append([]string{layout.EnvFile}, layout.Secrets...) {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		cp := ConfigPath{Dir: info.IsDir()}
		if rel, ok := relTo(layout.Root, p); ok {
			cp.Name, cp.Path = "files/"+rel, rel
		} else {
			cp.Name, cp.Path = fmt.Sprintf("external/%d/%s", external, filepath.Base(p)), p
			external++
		}
		man.ConfigPaths = append(man.ConfigPaths, cp)
		sources = append(sources, treeSource{root: p, prefix: cp.Name})
	}
	if len(sources) == 0 {
		note("no .env or key files found; the bundle has no configuration")
	} else {
		st, err := writeArchive(ctx, filepath.Join(bundle, artifactConfig), true, sources)
		if err != nil {
			return nil, fmt.Errorf("config: %w", err)
		}
		if err := add(Component{Name: ComponentConfig, Artifact: artifactConfig, Format: "tar.gz", Source: ".env + keys", Files: st.Files, Bytes: st.Bytes, Skipped: st.Skipped, SHA256: st.SHA256}); err != nil {
			return nil, err
		}
	}

	// 5. Manifest and checksums.
	if err := writeJSONFile(filepath.Join(bundle, manifestName), man); err != nil {
		return nil, err
	}
	msum, err := fileSHA256(filepath.Join(bundle, manifestName))
	if err != nil {
		return nil, err
	}
	sums[manifestName] = msum
	if err := writeSums(bundle, sums); err != nil {
		return nil, err
	}
	return &Result{Bundle: bundle, Manifest: man}, nil
}

// dataSkipper keeps out of data.tar.gz what has its own artifact (database,
// media, keys), caches, and leftovers of earlier restores.
func dataSkipper(l *Layout, outDir string) func(rel string) bool {
	var skip []string
	for _, p := range append([]string{l.PGDir, l.PGCache, l.BlobDir, l.BlobStagingDir, l.MapTileDir, outDir}, l.Secrets...) {
		if rel, ok := relTo(l.DataDir, p); ok {
			skip = append(skip, rel)
		}
	}
	return func(rel string) bool {
		return underAny(rel, skip) || isRestoreLeftover(rel)
	}
}

func backupEmbedded(ctx context.Context, opts *Options, l *Layout, bundle string, man *Manifest, note func(string, ...any)) (*Component, error) {
	if _, err := os.Stat(filepath.Join(l.PGData, "PG_VERSION")); err != nil {
		note("embedded PostgreSQL has no database at %s yet; the bundle has no database", displayPath(l.Root, l.PGData))
		return nil, nil
	}
	if v, err := os.ReadFile(filepath.Join(l.PGData, "PG_VERSION")); err == nil {
		man.Postgres.ServerVersion = strings.TrimSpace(string(v))
	}
	// The schema version can only be read while the database is up.
	readSchema(ctx, opts, l.DSN, man, note)

	if opts.Hold == nil {
		return nil, fmt.Errorf("internal error: no supervisor hold for the embedded PostgreSQL")
	}
	opts.logf("stopping owpengram-server and the embedded PostgreSQL for the copy ...")
	holdStart := opts.Now()
	release, held, err := opts.Hold(opts.HoldTimeout)
	if err != nil {
		return nil, fmt.Errorf("%w (an owpengram-ctl started before this version cannot pause for a backup: restart it once)", err)
	}
	var once sync.Once
	releaseOnce := func() {
		once.Do(func() {
			if held {
				opts.logf("starting owpengram-server and PostgreSQL again ...")
			}
			release()
		})
	}
	defer releaseOnce()
	man.Postgres.SupervisorHeld = held

	pidFile := filepath.Join(l.PGData, "postmaster.pid")
	if !held {
		if _, err := os.Stat(pidFile); err == nil {
			return nil, fmt.Errorf("%s exists but owpengram-ctl is not running: PostgreSQL is still running or was not shut down cleanly; start owpengram-ctl (the backup pauses it) or stop PostgreSQL first", pidFile)
		}
	} else if err := waitGone(pidFile, 30*time.Second); err != nil {
		return nil, fmt.Errorf("PostgreSQL did not stop: %w", err)
	}

	opts.logf("copying the database from %s ...", l.PGData)
	st, err := writeArchive(ctx, filepath.Join(bundle, artifactPGData), true, []treeSource{{
		root:   l.PGData,
		prefix: prefixPGData,
		skip: func(rel string) bool {
			return rel == "postmaster.pid" || rel == "postmaster.opts"
		},
	}})
	releaseOnce()
	offline := opts.Now().Sub(holdStart)
	if held {
		man.Postgres.DBOfflineSeconds = float64(offline.Round(100*time.Millisecond)) / float64(time.Second)
		opts.logf("database was offline for %s", offline.Round(time.Second))
	}
	if err != nil {
		return nil, fmt.Errorf("database copy: %w", err)
	}
	if st.Skipped > 0 {
		note("database copy: %d entries skipped (symlinks or special files) -- tablespaces outside PGDATA are NOT included", st.Skipped)
	}
	return &Component{Name: ComponentPostgres, Artifact: artifactPGData, Format: "tar.gz", Source: displayPath(l.Root, l.PGData), Files: st.Files, Bytes: st.Bytes, Skipped: st.Skipped, SHA256: st.SHA256}, nil
}

func backupExternal(ctx context.Context, opts *Options, l *Layout, bundle string, man *Manifest, note func(string, ...any)) (*Component, error) {
	if strings.TrimSpace(l.DSN) == "" {
		return nil, fmt.Errorf("external PostgreSQL: TELESRV_POSTGRES_DSN is not set")
	}
	pgDump, err := opts.LookPath("pg_dump")
	if err != nil {
		return nil, fmt.Errorf("external PostgreSQL needs pg_dump, which is not on PATH: install the PostgreSQL client tools (same major version as the server or newer) and run the backup again")
	}
	readSchema(ctx, opts, l.DSN, man, note)
	opts.logf("dumping the database with %s ...", pgDump)
	st, serverVersion, err := runPGDump(ctx, pgDump, l.DSN, filepath.Join(bundle, artifactPGDump))
	if err != nil {
		return nil, err
	}
	man.Postgres.ServerVersion = serverVersion
	return &Component{Name: ComponentPostgres, Artifact: artifactPGDump, Format: "sql.gz", Source: "pg_dump " + redactDSN(l.DSN), Bytes: st.Bytes, SHA256: st.SHA256}, nil
}

func readSchema(ctx context.Context, opts *Options, dsn string, man *Manifest, note func(string, ...any)) {
	qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	v, dirty, err := opts.Schema(qctx, dsn)
	if err != nil {
		note("schema version not recorded: %v", err)
		return
	}
	man.Postgres.SchemaVersion = &v
	man.Postgres.SchemaDirty = &dirty
	if dirty {
		note("schema_migrations is marked dirty (version %d): a migration failed before this backup", v)
	}
}

func querySchemaVersion(ctx context.Context, dsn string) (int64, bool, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return 0, false, fmt.Errorf("database not reachable (%v)", firstLine(err.Error()))
	}
	defer conn.Close(context.Background())
	var v int64
	var dirty bool
	if err := conn.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations LIMIT 1`).Scan(&v, &dirty); err != nil {
		return 0, false, fmt.Errorf("read schema_migrations: %v", firstLine(err.Error()))
	}
	return v, dirty, nil
}

func waitGone(p string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s still exists after %s", p, timeout)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func toolInfo() ToolInfo {
	t := ToolInfo{Release: version.Release, GoVersion: runtime.Version()}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" {
				t.Commit = s.Value
			}
		}
	}
	return t
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
