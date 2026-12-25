// Package embeddedpg wraps github.com/fergusstrange/embedded-postgres so a
// server can run with a natively compiled PostgreSQL and nothing to install:
// owpengram-ctl starts it before owpengram-server and owpengram-admin-panel
// and stops it on exit (TELESRV_POSTGRES_MODE=embedded, see internal/config).
//
// owpengram-ctl OWNS the server's lifecycle. owpengram-server and
// owpengram-admin-panel are ordinary clients: internal/config.Load computes
// the same deterministic DSN (this package's DSN function) for both, so
// neither needs to be told where it is, and a restart of either leaves the
// database running.
package embeddedpg

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

const (
	// DefaultPort avoids colliding with a system PostgreSQL that might also
	// be listening on 5432 on the same machine.
	DefaultPort = 15433
	// Username/Password/Database match the optional deploy/docker-compose.yml
	// postgres service (POSTGRES_USER/PASSWORD/DB all "owpengram") -- not a
	// security boundary (127.0.0.1-only), just consistent naming.
	username = "owpengram"
	password = "owpengram"
	database = "owpengram"
	// pgVersion is pinned to match the postgres:17-alpine of the optional
	// compose file, so a dump moves between the two without surprises.
	pgVersion = embeddedpostgres.V17
)

// DSN returns the connection string for an embedded server listening on
// port -- pure and side-effect-free, so internal/config can compute it for
// both cmd/telesrv (which also starts the server) and cmd/telesrv-admin
// (which only ever connects).
func DSN(port int) string {
	return fmt.Sprintf("postgres://%s:%s@127.0.0.1:%d/%s?sslmode=disable", username, password, port, database)
}

// Server is a running embedded PostgreSQL instance.
type Server struct {
	// db is set when the library started the server (every platform but
	// Windows), pgCtl when Start ran pg_ctl itself (Windows, see
	// startDetached).
	db      *embeddedpostgres.EmbeddedPostgres
	pgCtl   string
	dataDir string
	dsn     string
}

// detachedStart makes Start run pg_ctl itself, in a console of its own,
// instead of through the library. On Windows every process attached to a
// console gets that console's Ctrl+C and close events, and the library starts
// PostgreSQL in owpengram-ctl's console: closing that window then terminated
// the postmaster and its backends at random moments of their own shutdown
// (PostgreSQL answers a close event by starting a shutdown, and Windows ends
// the process the moment it has answered) -- a backend the postmaster had
// just created and not yet resumed was left behind for good, holding the data
// folder, the shared memory and the port. In a console of its own PostgreSQL
// sees none of these events: owpengram-ctl stops it with pg_ctl, cleanly. On
// Unix pg_ctl already starts the postmaster in a session of its own.
var detachedStart = runtime.GOOS == "windows"

// startWait is how long a detached start waits for PostgreSQL to accept
// connections.
const startWait = 10 * time.Minute

// Start launches an embedded PostgreSQL server rooted at dataDir
// (typically Config.EmbeddedPostgresDataDir), listening on port
// (Config.EmbeddedPostgresPort), and blocks until it's accepting
// connections. logger receives the server's own startup/shutdown output
// (verbose and, on Windows, in the OS's configured locale -- worth routing
// to a debug-level sink rather than stdout).
func Start(dataDir string, port int, logger io.Writer) (*Server, error) {
	return StartContext(context.Background(), dataDir, port, logger)
}

// StartContext is Start that gives up when ctx is done. On Windows a start
// waiting for PostgreSQL (a crash recovery can take minutes) is then
// abandoned and the half-started server stopped, so owpengram-ctl can stop
// within the few seconds Windows gives it when its window is closed.
func StartContext(ctx context.Context, dataDir string, port int, logger io.Writer) (*Server, error) {
	if port <= 0 {
		port = DefaultPort
	}
	// Absolute, so the leftover-process check (killOrphans) can compare it
	// with the paths of running executables.
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	// A previous run's embedded server can still be alive and holding this
	// exact port -- not from a clean Stop() (that always precedes releasing
	// it), but from owpengram-ctl itself being killed or crashing: on Unix
	// the postmaster runs in a session of its own and outlives it; on
	// Windows owpengram-ctl's Job Object (internal/procctl) normally takes it
	// down, but an owpengram-ctl older than that, or one started some other
	// way, leaves it -- or a lone backend whose postmaster is gone -- behind.
	// The library's own Start() only ever *detects* "something is already
	// listening on this port" and refuses outright; it never asks whether
	// that something is a stale instance of itself it could just clean up
	// and take over from -- so every start pre-empts that by stopping
	// whatever's already running against this exact data directory first. A
	// clean prior shutdown leaves no postmaster.pid and no process, so this
	// is a fast no-op in the overwhelmingly common case.
	StopStale(dataDir)

	// The binaries live outside the runtime directory, which the library
	// wipes on every Start: kept there, every start re-extracted the whole
	// PostgreSQL archive (~10 s of a 13 s start on a 4-thread Windows
	// laptop). A copy whose extraction never finished (no marker) is
	// removed so the library extracts it again.
	binDir := binariesDir(dataDir)
	keptBinaries := binariesReady(binDir)
	if !keptBinaries {
		_ = os.RemoveAll(binDir)
	}

	cfg := embeddedpostgres.DefaultConfig().
		Version(pgVersion).
		Port(uint32(port)).
		Username(username).
		Password(password).
		Database(database).
		// "C" rather than the en_US.utf8 of the compose file's image:
		// avoids depending on the host OS having that locale installed
		// (Windows Postgres builds use a different locale-name scheme
		// entirely) and only affects text sort order, not the data itself
		// -- pg_dump/pg_restore between the two do not depend on this
		// matching.
		Locale("C").
		Encoding("UTF8").
		// A release archive (see scripts/build-release.sh) pre-places
		// the exact cache file the library would otherwise fetch from
		// Maven Central on first run -- same filename scheme
		// (embedded-postgres-binaries-<os>-<arch>-<version>.txz) computed
		// from CachePath, so Start() below finds it already "downloaded"
		// and never touches the network. A git-clone install has no such
		// file here; the library just downloads it once as it always did,
		// straight into this same directory.
		CachePath(filepath.Join(filepath.Dir(dataDir), "pgcache")).
		DataPath(filepath.Join(dataDir, "data")).
		RuntimePath(filepath.Join(dataDir, "runtime")).
		BinariesPath(binDir).
		StartTimeout(60 * time.Second)
	if logger != nil {
		cfg = cfg.Logger(logger)
	}

	db := embeddedpostgres.NewDatabase(cfg)
	dataPath := filepath.Join(dataDir, "data")
	if !detachedStart || !keptBinaries || !dataDirReady(dataPath) {
		// The library extracts the binaries, runs initdb and creates the
		// database when they are not there yet.
		if err := db.Start(); err != nil {
			return nil, fmt.Errorf("start embedded postgres: %w", annotateStartError(err))
		}
		if !keptBinaries {
			// Best effort: without the marker the next start just extracts again.
			_ = markBinariesReady(binDir)
		}
		if !detachedStart {
			return &Server{db: db, dataDir: dataDir, dsn: DSN(port)}, nil
		}
		// First start on Windows: everything is in place now; start it
		// again away from this console (see detachedStart).
		if err := db.Stop(); err != nil {
			killOrphans(dataDir)
			return nil, fmt.Errorf("restart embedded postgres after the first-time setup: %w", err)
		}
	}

	pgCtl := filepath.Join(binDir, "bin", executableName("pg_ctl"))
	if err := startDetached(ctx, pgCtl, dataPath, port, logger); err != nil {
		// Whatever got started must not keep running without an owner.
		_ = runPgCtl(pgCtl, "stop", "-D", dataPath, "-m", "fast", "-w", "-t", "30")
		killOrphans(dataDir)
		return nil, fmt.Errorf("start embedded postgres: %w", annotateStartError(err))
	}
	return &Server{pgCtl: pgCtl, dataDir: dataDir, dsn: DSN(port)}, nil
}

// dataDirReady mirrors the library's own check for a data directory it can
// start from without initdb: PG_VERSION names this major version.
func dataDirReady(dataPath string) bool {
	data, err := os.ReadFile(filepath.Join(dataPath, "PG_VERSION"))
	if err != nil {
		return false
	}
	v := strings.TrimSpace(string(data))
	return v != "" && strings.HasPrefix(string(pgVersion), v)
}

// startDetached runs `pg_ctl start` in a console of its own and waits until
// the server accepts connections -- up to startWait, since recovering from a
// crash (the machine lost power, the process was ended by force) replays WAL
// first, or until ctx is done. PostgreSQL writes its output to logger when
// that is a file; to nowhere otherwise (a pipe would never be closed while
// the server runs, so waiting for pg_ctl would never end).
func startDetached(ctx context.Context, pgCtl, dataPath string, port int, logger io.Writer) error {
	ln, err := net.Listen("tcp", fmt.Sprintf("localhost:%d", port))
	if err != nil {
		return fmt.Errorf("process already listening on port %d", port)
	}
	_ = ln.Close()

	out, ok := logger.(*os.File)
	if !ok {
		devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer devNull.Close()
		out = devNull
	}
	cmd := exec.CommandContext(ctx, pgCtl, "start", "-w", "-t", strconv.Itoa(int(startWait/time.Second)), "-D", dataPath, "-o", fmt.Sprintf("-p %d", port))
	cmd.Stdout = out
	cmd.Stderr = out
	ownConsole(cmd)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%s: %w (details in the PostgreSQL log)", cmd.String(), err)
	}
	return nil
}

// runPgCtl runs pg_ctl in a console of its own: a stop that runs while
// owpengram-ctl's window is being closed must not be ended by that window's
// close event.
func runPgCtl(pgCtl string, args ...string) error {
	cmd := exec.Command(pgCtl, args...)
	ownConsole(cmd)
	return cmd.Run()
}

// binariesReadyMarker is written into the binaries directory once a server
// has started from it, i.e. once the extraction is known to be complete.
const binariesReadyMarker = ".owpengram-extracted"

// binariesDir is where the extracted PostgreSQL of this version is kept,
// next to (never inside) the data directory a backup copies.
func binariesDir(dataDir string) string {
	return filepath.Join(dataDir, "binaries", string(pgVersion))
}

func binariesReady(binDir string) bool {
	if _, err := os.Stat(filepath.Join(binDir, binariesReadyMarker)); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(binDir, "bin", executableName("pg_ctl")))
	return err == nil
}

// markBinariesReady records a complete extraction. On Windows it also
// leaves an empty "bin/pg_ctl": the library decides whether to extract by
// looking for that name without ".exe", so on Windows it would extract on
// every start. Nothing runs the empty file -- exec resolves "bin/pg_ctl" to
// pg_ctl.exe, as it always has.
func markBinariesReady(binDir string) error {
	if runtime.GOOS == "windows" {
		placeholder := filepath.Join(binDir, "bin", "pg_ctl")
		if _, err := os.Stat(placeholder); err != nil {
			if err := os.WriteFile(placeholder, nil, 0o644); err != nil {
				return err
			}
		}
	}
	return os.WriteFile(filepath.Join(binDir, binariesReadyMarker), []byte(string(pgVersion)+"\n"), 0o644)
}

func executableName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// annotateStartError appends an actionable hint when the built-in PostgreSQL
// fails to start on Windows with STATUS_DLL_NOT_FOUND (0xc0000135): the zonky
// PostgreSQL binaries are MSVC builds, so they need the Microsoft Visual C++
// Redistributable that a bare Windows install often lacks. Other errors (and
// every error on non-Windows) pass through unchanged.
func annotateStartError(err error) error {
	if runtime.GOOS != "windows" || err == nil || !isDLLNotFound(err.Error()) {
		return err
	}
	return fmt.Errorf("%w\n\n    the built-in PostgreSQL needs the Microsoft Visual C++ Redistributable\n    (2015-2022, x64) -- install vc_redist.x64.exe from\n    https://aka.ms/vs/17/release/vc_redist.x64.exe and start again", err)
}

// isDLLNotFound spots STATUS_DLL_NOT_FOUND in the library's log text (hex)
// or in pg_ctl's own exit status (decimal).
func isDLLNotFound(msg string) bool {
	msg = strings.ToLower(msg)
	return strings.Contains(msg, "0xc0000135") || strings.Contains(msg, "3221225781")
}

// DSN is this running server's connection string.
func (s *Server) DSN() string { return s.dsn }

// StopStale best-effort-stops whatever embedded PostgreSQL is still running
// against dataDir without an owner: first a graceful `pg_ctl stop -m fast`,
// so a shutdown mid-checkpoint can't corrupt data; then, on Windows, it ends
// every process still running from this install's PostgreSQL binaries -- a
// backend whose postmaster is gone never exits by itself there, and it keeps
// the shared memory (the next start fails with "pre-existing shared memory
// block is still in use"), the port and the folder (Windows refuses to delete
// it). Silent and harmless when there's nothing to stop: no postmaster.pid at
// all (the overwhelmingly common case -- a clean prior Stop() always removes
// it), no runtime downloaded yet (the very first run ever), or a
// postmaster.pid left over from a process that's already gone (pg_ctl's own
// stale-lock handling reports that as an error, which is discarded here
// exactly like every other outcome -- Start() right after this call is what
// actually surfaces a real, still-unavailable port as an error worth the
// caller seeing). It reports whether there was anything to stop.
func StopStale(dataDir string) bool {
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	found := false
	if _, err := os.Stat(filepath.Join(dataDir, "data", "postmaster.pid")); err == nil {
		pgCtl := pgCtlPath(dataDir)
		if _, err := os.Stat(pgCtl); err == nil {
			// Exit status 0 only when a server was running and is stopped now.
			found = runPgCtl(pgCtl, "stop", "-D", filepath.Join(dataDir, "data"), "-m", "fast", "-w", "-t", "60") == nil
		}
	}
	if killOrphans(dataDir) > 0 {
		found = true
	}
	if detachedStart {
		// Nothing of this install's PostgreSQL runs any more, so a
		// postmaster.pid left now is stale. Left in place it can fool the
		// next `pg_ctl start -w`: a file written less than two seconds before
		// that start (a postmaster ended right after starting) reads as the
		// new server being ready while that one is still starting.
		_ = os.Remove(filepath.Join(dataDir, "data", "postmaster.pid"))
	}
	return found
}

// pgCtlPath finds the pg_ctl of whatever server may still be running:
// the kept binaries, or the runtime directory a release before them
// extracted into.
func pgCtlPath(dataDir string) string {
	kept := filepath.Join(binariesDir(dataDir), "bin", executableName("pg_ctl"))
	if _, err := os.Stat(kept); err == nil {
		return kept
	}
	return filepath.Join(dataDir, "runtime", "bin", executableName("pg_ctl"))
}

// Stop shuts the server down. Must be called after every user of DSN() has
// finished with it (e.g. after a pgx pool's own Close()) -- embedded
// Postgres has no other client to hand off to once this returns. A nil
// receiver is a no-op, so a deferred Stop() is safe even when Start never
// ran (an external PostgreSQL). Nothing of the server outlives it: on
// Windows any process still running from its binaries afterwards is ended.
func (s *Server) Stop() error {
	if s == nil {
		return nil
	}
	var err error
	switch {
	case s.pgCtl != "":
		dataPath := filepath.Join(s.dataDir, "data")
		err = runPgCtl(s.pgCtl, "stop", "-D", dataPath, "-m", "fast", "-w", "-t", "60")
		if err != nil {
			// Still not down after a minute of a fast shutdown: stop it at
			// once (crash-safe, it recovers from WAL on the next start).
			if runPgCtl(s.pgCtl, "stop", "-D", dataPath, "-m", "immediate", "-w", "-t", "15") == nil {
				err = nil
			}
		}
	case s.db != nil:
		err = s.db.Stop()
	default:
		return nil
	}
	killOrphans(s.dataDir)
	return err
}
