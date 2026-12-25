//go:build unix

package procctl

import (
	"os/exec"
	"syscall"
)

// killTreeOnCancel makes a cancelled cmd take its children down with it.
// git fetch runs git-remote-https (and maybe ssh) as children; killing only
// git leaves them running, holding the output pipe open. The command gets
// its own process group, and cancelling kills the whole group.
func killTreeOnCancel(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
