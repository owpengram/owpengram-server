//go:build !windows

package embeddedpg

import "os/exec"

// ownConsole: there are no consoles to keep apart outside Windows.
func ownConsole(cmd *exec.Cmd) {}

// killOrphans: on Unix a backend whose postmaster is gone notices and exits
// by itself, and a postmaster that outlived owpengram-ctl is stopped by
// pg_ctl (StopStale), so there is nothing to end here.
func killOrphans(dataDir string) int { return 0 }
