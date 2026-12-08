package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/deploy"
	"telesrv/internal/config"
)

// RestoreOptions configures Restore.
type RestoreOptions struct {
	Root   string
	Bundle string
	// Force allows restoring over existing data: everything that would be
	// replaced is renamed to <name>.pre-restore-<timestamp> first. Nothing is
	// ever deleted.
	Force bool

	Env LookupFunc // default os.Getenv
	// SupervisorRunning reports whether owpengram-ctl or owpengram-server is
	// running; restore refuses then.
	SupervisorRunning func() bool
	LookPath          func(file string) (string, error)
	// DatabaseHasTables tells whether an external database already holds
	// tables (default: pgx query).
	DatabaseHasTables func(ctx context.Context, dsn string) (bool, error)
	Now               func() time.Time
	Log               io.Writer
}

// RestoreResult is what Restore did.
type RestoreResult struct {
	Manifest   *Manifest
	Restored   []string // one line per component
	MovedAside []string // existing paths renamed to *.pre-restore-<ts>
	Notes      []string
}

func (o *RestoreOptions) defaults() {
	if o.Env == nil {
		o.Env = os.Getenv
	}
	if o.LookPath == nil {
		o.LookPath = lookPath
	}
	if o.DatabaseHasTables == nil {
		o.DatabaseHasTables = databaseHasTables
	}
	if o.Now == nil {
		o.Now = time.Now
	}
}

func (o *RestoreOptions) logf(format string, args ...any) {
	if o.Log != nil {
		fmt.Fprintf(o.Log, format+"\n", args...)
	}
}

// ConflictError lists what is in the way of a restore without --force.
type ConflictError struct{ Paths []string }

func (e *ConflictError) Error() string {
	const max = 20
	var b strings.Builder
	b.WriteString("the restore target is not empty:\n")
	for i, p := range e.Paths {
		if i == max {
			fmt.Fprintf(&b, "  ... and %d more\n", len(e.Paths)-max)
			break
		}
		fmt.Fprintf(&b, "  %s\n", p)
	}
	b.WriteString("run again with --force to move these aside (renamed to *.pre-restore-<timestamp>; nothing is deleted)")
	return b.String()
}

// step is one planned part of a restore.
type step struct {
	name  string
	apply func() (string, error)
}

// Restore puts a verified bundle back into opts.Root. owpengram-ctl must be
// stopped. Every check runs before anything is changed: a refused restore
// leaves the installation untouched.
func Restore(ctx context.Context, opts RestoreOptions) (*RestoreResult, error) {
	opts.defaults()
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, err
	}
	if opts.SupervisorRunning != nil && opts.SupervisorRunning() {
		return nil, fmt.Errorf("owpengram-ctl (or owpengram-server) is running: stop it first with `owpengram-ctl stop`, and stop pm2/systemd from restarting it during the restore")
	}

	opts.logf("verifying %s ...", opts.Bundle)
	rep, err := Verify(opts.Bundle)
	if err != nil {
		return nil, err
	}
	if !rep.OK() {
		return nil, fmt.Errorf("the bundle failed verification:\n  %s", strings.Join(rep.Problems, "\n  "))
	}
	man := rep.Manifest
	res := &RestoreResult{Manifest: man}
	ts := opts.Now().UTC().Format("20060102-150405")
	note := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		res.Notes = append(res.Notes, msg)
	}

	// The layout comes from the .env being restored (when the bundle has
	// one): that is the configuration the server will run with afterwards.
	envValues, err := bundleEnv(opts.Bundle, man)
	if err != nil {
		return nil, err
	}
	if envValues == nil {
		if envValues, err = ReadEnvFile(filepath.Join(root, ".env")); err != nil {
			return nil, fmt.Errorf("read .env: %w", err)
		}
		note("the bundle has no .env; using the current one")
	}
	layout, err := resolveLayoutFrom(root, envValues, opts.Env)
	if err != nil {
		return nil, err
	}

	var conflicts []string
	var steps []step

	// Config and data: file by file. Identical files are left alone.
	if c := man.component(ComponentConfig); c != nil {
		mapper, err := configMapper(root, man.ConfigPaths)
		if err != nil {
			return nil, err
		}
		file := filepath.Join(opts.Bundle, c.Artifact)
		cf, err := restoreFiles(file, true, mapper, ts, true)
		if err != nil {
			return nil, err
		}
		conflicts = append(conflicts, cf.conflicts...)
		steps = append(steps, step{"config", func() (string, error) {
			r, err := restoreFiles(file, true, mapper, ts, false)
			res.MovedAside = append(res.MovedAside, r.moved...)
			return fmt.Sprintf("config: %d files written, %d unchanged", r.written, r.same), err
		}})
	}
	if c := man.component(ComponentData); c != nil {
		mapper := prefixMapper(prefixData, layout.DataDir)
		file := filepath.Join(opts.Bundle, c.Artifact)
		cf, err := restoreFiles(file, true, mapper, ts, true)
		if err != nil {
			return nil, err
		}
		conflicts = append(conflicts, cf.conflicts...)
		steps = append(steps, step{"data", func() (string, error) {
			r, err := restoreFiles(file, true, mapper, ts, false)
			res.MovedAside = append(res.MovedAside, r.moved...)
			return fmt.Sprintf("data: %d files written, %d unchanged", r.written, r.same), err
		}})
	}

	// Database.
	if c := man.component(ComponentPostgres); c != nil {
		file := filepath.Join(opts.Bundle, c.Artifact)
		switch c.Format {
		case "tar.gz":
			if layout.PostgresMode != config.PostgresModeEmbedded {
				return nil, fmt.Errorf("the bundle holds an embedded PostgreSQL data folder, but this installation is configured for an external PostgreSQL; switch TELESRV_POSTGRES_MODE to embedded first")
			}
			if _, err := os.Stat(filepath.Join(layout.PGData, "postmaster.pid")); err == nil {
				return nil, fmt.Errorf("%s exists: PostgreSQL is running or was not shut down cleanly; stop it first", filepath.Join(layout.PGData, "postmaster.pid"))
			}
			if empty, err := dirEmpty(layout.PGData); err != nil {
				return nil, err
			} else if !empty {
				conflicts = append(conflicts, layout.PGData+" (database)")
			}
			steps = append(steps, step{"postgres", func() (string, error) {
				moved, n, err := restoreTree(file, true, prefixPGData, layout.PGData, ts)
				if moved != "" {
					res.MovedAside = append(res.MovedAside, moved)
				}
				return fmt.Sprintf("database: %d files into %s", n, layout.PGData), err
			}})
		case "sql.gz":
			if layout.PostgresMode != config.PostgresModeExternal || strings.TrimSpace(layout.DSN) == "" {
				return nil, fmt.Errorf("the bundle holds a pg_dump of an external PostgreSQL, but this installation uses the embedded one; set TELESRV_POSTGRES_MODE=external and TELESRV_POSTGRES_DSN, or load postgres.sql.gz into the database with psql by hand")
			}
			psql, err := opts.LookPath("psql")
			if err != nil {
				return nil, fmt.Errorf("restoring an external PostgreSQL needs psql, which is not on PATH: install the PostgreSQL client tools")
			}
			has, err := opts.DatabaseHasTables(ctx, layout.DSN)
			if err != nil {
				return nil, fmt.Errorf("check the target database: %w", err)
			}
			if has {
				conflicts = append(conflicts, redactDSN(layout.DSN)+" (database has tables; --force lets the dump DROP and recreate its objects -- that cannot be moved aside, back the database up first)")
			}
			steps = append(steps, step{"postgres", func() (string, error) {
				opts.logf("loading the dump with %s ...", psql)
				err := runPSQL(ctx, psql, layout.DSN, file)
				return "database: pg_dump loaded into " + redactDSN(layout.DSN), err
			}})
		default:
			return nil, fmt.Errorf("%s: unknown format %q", c.Artifact, c.Format)
		}
		if v := man.Postgres.SchemaVersion; v != nil {
			if latest := latestMigration(); latest > 0 && *v > latest {
				note("the bundle's schema version %d is newer than this build's latest migration %d: run the same or a newer owpengram release", *v, latest)
			}
		}
	} else {
		note("the bundle has no database; the current one is left as it is")
	}

	// Media.
	if c := man.component(ComponentMedia); c != nil {
		if layout.BlobBackend != "localfs" {
			return nil, fmt.Errorf("the bundle holds local media, but this installation stores media in %s; set TELESRV_BLOB_BACKEND=localfs or upload media.tar's blobs/ to the bucket by hand", layout.BlobBackend)
		}
		file := filepath.Join(opts.Bundle, c.Artifact)
		if empty, err := dirEmpty(layout.BlobDir); err != nil {
			return nil, err
		} else if !empty {
			conflicts = append(conflicts, layout.BlobDir+" (media)")
		}
		steps = append(steps, step{"media", func() (string, error) {
			moved, n, err := restoreTree(file, false, prefixMedia, layout.BlobDir, ts)
			if moved != "" {
				res.MovedAside = append(res.MovedAside, moved)
			}
			return fmt.Sprintf("media: %d files into %s", n, layout.BlobDir), err
		}})
	} else if man.BlobBackend == "localfs" {
		note("the bundle has no media (backed up with --no-media?); the current media folder is left as it is")
	}

	if len(conflicts) > 0 && !opts.Force {
		return nil, &ConflictError{Paths: conflicts}
	}

	for _, s := range steps {
		opts.logf("restoring %s ...", s.name)
		line, err := s.apply()
		if err != nil {
			return res, fmt.Errorf("restore %s: %w (already restored: %s)", s.name, err, strings.Join(res.Restored, "; "))
		}
		res.Restored = append(res.Restored, line)
	}
	return res, nil
}

// bundleEnv returns the .env stored in the bundle, nil when there is none.
func bundleEnv(bundle string, man *Manifest) (map[string]string, error) {
	c := man.component(ComponentConfig)
	if c == nil {
		return nil, nil
	}
	var member string
	for _, cp := range man.ConfigPaths {
		if cp.Path == ".env" && !cp.Dir {
			member = cp.Name
		}
	}
	if member == "" {
		return nil, nil
	}
	var data []byte
	err := walkArchive(filepath.Join(bundle, c.Artifact), true, func(e archiveEntry, r io.Reader) error {
		if e.Name == member && !e.Dir {
			var err error
			data, err = io.ReadAll(r)
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, fmt.Errorf("%s: .env is missing from the archive", c.Artifact)
	}
	return parseEnv(data), nil
}

// mapFunc turns an archive member name into its destination path.
type mapFunc func(name string) (dst string, ok bool)

func prefixMapper(prefix, target string) mapFunc {
	return func(name string) (string, bool) {
		if name == prefix {
			return target, true
		}
		if rest, ok := strings.CutPrefix(name, prefix+"/"); ok {
			return filepath.Join(target, filepath.FromSlash(rest)), true
		}
		return "", false
	}
}

func configMapper(root string, paths []ConfigPath) (mapFunc, error) {
	type entry struct{ name, dst string }
	var entries []entry
	for _, cp := range paths {
		var dst string
		switch {
		case filepath.IsAbs(cp.Path):
			dst = filepath.Clean(cp.Path)
		case isAbsAnyOS(cp.Path):
			return nil, fmt.Errorf("key path %s was absolute on the backed-up system and cannot be mapped here; restore it by hand from config.tar.gz (%s)", cp.Path, cp.Name)
		default:
			dst = filepath.Join(root, filepath.FromSlash(cp.Path))
		}
		entries = append(entries, entry{cp.Name, dst})
	}
	// Longest name first, so nested entries win.
	sort.Slice(entries, func(i, j int) bool { return len(entries[i].name) > len(entries[j].name) })
	return func(name string) (string, bool) {
		for _, e := range entries {
			if name == e.name {
				return e.dst, true
			}
			if rest, ok := strings.CutPrefix(name, e.name+"/"); ok {
				return filepath.Join(e.dst, filepath.FromSlash(rest)), true
			}
		}
		return "", false
	}, nil
}

type filesResult struct {
	written, same int64
	moved         []string
	conflicts     []string
}

// restoreFiles writes every mapped member of an archive to its destination.
// An identical existing file is left alone; a different one (or a folder
// where a file goes, and back) is renamed to *.pre-restore-<ts> first. With
// dryRun nothing is written and the would-be renames come back as conflicts.
func restoreFiles(file string, gz bool, mapper mapFunc, ts string, dryRun bool) (filesResult, error) {
	var r filesResult
	aside := func(dst string) error {
		if dryRun {
			r.conflicts = append(r.conflicts, dst)
			return nil
		}
		moved := dst + ".pre-restore-" + ts
		if err := os.Rename(dst, moved); err != nil {
			return err
		}
		r.moved = append(r.moved, moved)
		return nil
	}
	err := walkArchive(file, gz, func(e archiveEntry, rd io.Reader) error {
		dst, ok := mapper(e.Name)
		if !ok {
			return nil
		}
		existing, statErr := os.Lstat(dst)
		exists := statErr == nil
		if e.Dir {
			if exists && !existing.IsDir() {
				if err := aside(dst); err != nil {
					return err
				}
			}
			if dryRun {
				return nil
			}
			return os.MkdirAll(dst, dirMode(e.Mode))
		}
		if exists {
			if existing.Mode().IsRegular() && existing.Size() == e.Size {
				same, err := sameContent(dst, rd)
				if err != nil {
					return err
				}
				if same {
					r.same++
					return nil
				}
			}
			if err := aside(dst); err != nil {
				return err
			}
		}
		if dryRun {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := writeMember(dst, e, rd, ts); err != nil {
			return err
		}
		r.written++
		return nil
	})
	return r, err
}

// writeMember writes a member next to dst and renames it into place, so a
// failure never leaves a half-written file under the real name.
func writeMember(dst string, e archiveEntry, rd io.Reader, ts string) error {
	mode := e.Mode
	if mode == 0 {
		mode = 0o600
	}
	tmp := dst + ".restoring-" + ts
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.CopyN(out, rd, e.Size); err != nil {
		out.Close()
		os.Remove(tmp)
		return fmt.Errorf("write %s: %w", dst, err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// sameContent compares a file on disk with the rest of r (same size known).
func sameContent(p string, r io.Reader) (bool, error) {
	want, err := fileSHA256(p)
	if err != nil {
		return false, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == want, nil
}

// restoreTree extracts one top-level folder of an archive as target. It is
// extracted next to target first; an existing non-empty target is then
// renamed to <target>.pre-restore-<ts> (the caller has checked --force) and
// the new tree renamed into place.
func restoreTree(file string, gz bool, prefix, target, ts string) (movedAside string, files int64, err error) {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return "", 0, err
	}
	staging := target + ".restoring-" + ts
	if err := os.Mkdir(staging, 0o700); err != nil {
		return "", 0, err
	}
	files, err = extractArchive(file, gz, staging, prefix, nil)
	if err != nil {
		_ = os.RemoveAll(staging) // only what this call extracted
		return "", files, err
	}
	empty, err := dirEmpty(target)
	if err != nil {
		_ = os.RemoveAll(staging)
		return "", files, err
	}
	if _, statErr := os.Lstat(target); statErr == nil {
		if empty {
			if err := os.Remove(target); err != nil {
				_ = os.RemoveAll(staging)
				return "", files, err
			}
		} else {
			movedAside = target + ".pre-restore-" + ts
			if err := os.Rename(target, movedAside); err != nil {
				_ = os.RemoveAll(staging)
				return "", files, fmt.Errorf("move %s aside: %w", target, err)
			}
		}
	}
	if err := os.Rename(staging, target); err != nil {
		if movedAside != "" {
			_ = os.Rename(movedAside, target)
			movedAside = ""
		}
		return "", files, fmt.Errorf("move the restored tree into place: %w (it is still in %s)", err, staging)
	}
	// PostgreSQL insists on a private data folder.
	_ = os.Chmod(target, 0o700)
	return movedAside, files, nil
}

func databaseHasTables(ctx context.Context, dsn string) (bool, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(cctx, dsn)
	if err != nil {
		return false, fmt.Errorf("database not reachable (%v)", firstLine(err.Error()))
	}
	defer conn.Close(context.Background())
	var n int64
	err = conn.QueryRow(cctx, `SELECT count(*) FROM pg_catalog.pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')`).Scan(&n)
	return n > 0, err
}

// latestMigration is the highest migration version built into this binary.
func latestMigration() int64 {
	entries, err := fs.ReadDir(deploy.Migrations, "migrations")
	if err != nil {
		return 0
	}
	var latest int64
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".up.sql") {
			continue
		}
		i := strings.IndexByte(name, '_')
		if i <= 0 {
			continue
		}
		if v, err := strconv.ParseInt(name[:i], 10, 64); err == nil && v > latest {
			latest = v
		}
	}
	return latest
}
