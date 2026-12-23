package embeddedpg

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestKeptBinariesNeedMarkerAndPgCtl(t *testing.T) {
	dataDir := t.TempDir()
	binDir := binariesDir(dataDir)
	if binariesReady(binDir) {
		t.Fatal("empty dir reads as ready")
	}
	if err := os.MkdirAll(filepath.Join(binDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	pgCtl := filepath.Join(binDir, "bin", executableName("pg_ctl"))
	if err := os.WriteFile(pgCtl, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if binariesReady(binDir) {
		t.Fatal("an extraction without the marker (maybe interrupted) reads as ready")
	}
	if err := markBinariesReady(binDir); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if !binariesReady(binDir) {
		t.Fatal("marked extraction does not read as ready")
	}
	// The library skips extraction only when "bin/pg_ctl" (no extension)
	// exists, on every platform.
	if _, err := os.Stat(filepath.Join(binDir, "bin", "pg_ctl")); err != nil {
		t.Fatalf("bin/pg_ctl after marking: %v", err)
	}
	if runtime.GOOS == "windows" {
		if data, err := os.ReadFile(pgCtl); err != nil || string(data) != "x" {
			t.Fatalf("pg_ctl.exe changed by marking: %q, %v", data, err)
		}
	}
	if err := os.Remove(pgCtl); err != nil {
		t.Fatal(err)
	}
	if binariesReady(binDir) {
		t.Fatal("marker without pg_ctl reads as ready")
	}
}

func TestPgCtlPathPrefersKeptBinaries(t *testing.T) {
	dataDir := t.TempDir()
	legacy := filepath.Join(dataDir, "runtime", "bin", executableName("pg_ctl"))
	if got := pgCtlPath(dataDir); got != legacy {
		t.Fatalf("pgCtlPath without kept binaries = %q, want the runtime one %q", got, legacy)
	}
	kept := filepath.Join(binariesDir(dataDir), "bin", executableName("pg_ctl"))
	if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := pgCtlPath(dataDir); got != kept {
		t.Fatalf("pgCtlPath = %q, want the kept one %q", got, kept)
	}
}
