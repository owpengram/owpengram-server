//go:build windows

package embeddedpg

import (
	"context"
	"database/sql"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestMain lets the test binary stand in for a PostgreSQL process: with
// EMBEDDEDPG_TEST_SLEEP set it only sleeps.
func TestMain(m *testing.M) {
	if os.Getenv("EMBEDDEDPG_TEST_SLEEP") != "" {
		time.Sleep(2 * time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// startCopyOfSelf copies the test binary to path and runs it as a sleeper.
func startCopyOfSelf(t *testing.T, path string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	dst.Close()
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), "EMBEDDEDPG_TEST_SLEEP=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd
}

func exited(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	ev, _ := windows.WaitForSingleObject(h, 0)
	return ev == windows.WAIT_OBJECT_0
}

// A backend left behind by a postmaster that is gone (the owner's report: a
// lone postgres.exe --forkchild="backend" kept the unpacked release folder
// locked) is ended; a process from anywhere else is not.
func TestKillOrphansEndsOnlyThisInstallsBinaries(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "postgres")
	orphan := startCopyOfSelf(t, filepath.Join(binariesDir(dataDir), "bin", "postgres.exe"))
	legacy := startCopyOfSelf(t, filepath.Join(dataDir, "runtime", "bin", "postgres.exe"))
	// Same name, same parent folder, but not this install's binaries.
	other := startCopyOfSelf(t, filepath.Join(dataDir, "elsewhere", "postgres.exe"))
	otherInstall := startCopyOfSelf(t, filepath.Join(root, "postgres2", "binaries", "bin", "postgres.exe"))

	if n := killOrphans(dataDir); n != 2 {
		t.Fatalf("killOrphans = %d, want 2", n)
	}
	for _, c := range []*exec.Cmd{orphan, legacy} {
		if !exited(c.Process.Pid) {
			t.Fatalf("pid %d (%s) still running", c.Process.Pid, c.Path)
		}
	}
	for _, c := range []*exec.Cmd{other, otherInstall} {
		if exited(c.Process.Pid) {
			t.Fatalf("pid %d (%s) was ended but is not this install's PostgreSQL", c.Process.Pid, c.Path)
		}
	}
	// The folder is free again once they are gone.
	if err := os.Remove(filepath.Join(binariesDir(dataDir), "bin", "postgres.exe")); err != nil {
		t.Fatalf("the ended process's executable is still locked: %v", err)
	}
	if n := killOrphans(dataDir); n != 0 {
		t.Fatalf("second killOrphans = %d, want 0", n)
	}
}

// The owner's case end to end: the postmaster is gone (ended by force) while
// a client is connected, and the next Start still comes up -- whatever it
// left behind is stopped first -- and the final Stop leaves nothing running.
//
//	TELESRV_TEST_EMBEDDED_POSTGRES=1 go test ./internal/embeddedpg/ -run Real -v -count=1
func TestStartAfterPostmasterKilledReal(t *testing.T) {
	if os.Getenv("TELESRV_TEST_EMBEDDED_POSTGRES") == "" {
		t.Skip("set TELESRV_TEST_EMBEDDED_POSTGRES=1 to run (downloads a real Postgres binary)")
	}
	dataDir := realDataDir(t)
	const port = 25598

	srv, err := Start(dataDir, port, io.Discard)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	db, err := sql.Open("pgx", srv.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Ping(); err != nil {
		t.Fatalf("ping: %v", err)
	}

	pidFile, err := os.ReadFile(filepath.Join(dataDir, "data", "postmaster.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.SplitN(strings.TrimSpace(string(pidFile)), "\n", 2)[0])
	if err != nil {
		t.Fatalf("postmaster.pid: %q", pidFile)
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatalf("open postmaster %d: %v", pid, err)
	}
	_ = windows.TerminateProcess(h, 1)
	_, _ = windows.WaitForSingleObject(h, 5000)
	windows.CloseHandle(h)

	logPath := filepath.Join(t.TempDir(), "postgres.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	pgLog := func() string { data, _ := os.ReadFile(logPath); return string(data) }
	srv2, err := Start(dataDir, port, logFile)
	if err != nil {
		t.Fatalf("Start after the postmaster was killed: %v\n%s", err, pgLog())
	}
	db2, err := sql.Open("pgx", srv2.DSN())
	if err != nil {
		t.Fatal(err)
	}
	var one int
	if err := db2.QueryRow("SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("query after restart: %v\n%s", err, pgLog())
	}
	db2.Close()
	db.Close()
	if err := srv2.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	assertNothingLeft(t, dataDir)
}

// A start abandoned half-way (owpengram-ctl is being stopped while
// PostgreSQL is still starting) leaves nothing running.
func TestCancelledStartLeavesNothingReal(t *testing.T) {
	if os.Getenv("TELESRV_TEST_EMBEDDED_POSTGRES") == "" {
		t.Skip("set TELESRV_TEST_EMBEDDED_POSTGRES=1 to run (downloads a real Postgres binary)")
	}
	dataDir := realDataDir(t)
	const port = 25597
	// The first start sets everything up; the abandoned one is a plain start.
	srv, err := Start(dataDir, port, io.Discard)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := srv.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	srv, err = StartContext(ctx, dataDir, port, io.Discard)
	if err == nil {
		// Too fast to abandon on this machine; still must stop cleanly.
		t.Log("the start finished before it could be abandoned")
		if err := srv.Stop(); err != nil {
			t.Fatalf("Stop: %v", err)
		}
	}
	assertNothingLeft(t, dataDir)
	if _, err := os.Stat(filepath.Join(dataDir, "data", "postmaster.pid")); err == nil {
		t.Error("postmaster.pid is still there: the server was not shut down cleanly")
	}
}
