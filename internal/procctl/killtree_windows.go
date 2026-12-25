//go:build windows

package procctl

import (
	"os/exec"
	"strconv"
)

// killTreeOnCancel makes a cancelled cmd take its children down with it.
// git fetch runs git-remote-https (and maybe ssh) as children; killing only
// git leaves them running, holding the output pipe and the checkout open.
func killTreeOnCancel(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		hideWindow(kill)
		if err := kill.Run(); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
