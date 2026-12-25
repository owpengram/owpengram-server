//go:build !unix && !windows

package procctl

import "os/exec"

// killTreeOnCancel: no process groups here; cancelling kills only cmd.
func killTreeOnCancel(cmd *exec.Cmd) {}
