package procctl

import (
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// `owpengram-ctl stop` with no ctl running stops the server and admin panel a
// ctl that was ended by force left behind.
func TestStopLeftoversStopsOrphanedChildren(t *testing.T) {
	m := NewManager(t.TempDir())
	var child *exec.Cmd
	if runtime.GOOS == "windows" {
		child = exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "PROCCTL_TEST_JOB=child")
	} else {
		child = exec.Command("sleep", "120")
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = child.Wait(); close(exited) }()
	t.Cleanup(func() { _ = child.Process.Kill() })

	// A dead ctl pid: the ctl was ended, its server was not.
	if err := m.saveState(State{CtlPID: 0, ServerPID: child.Process.Pid}); err != nil {
		t.Fatal(err)
	}
	if !m.StopLeftovers() {
		t.Fatal("StopLeftovers found nothing to stop")
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the leftover server is still running")
	}
	if st := m.loadState(); st.ServerPID != 0 || st.AdminPID != 0 {
		t.Fatalf("state still names the stopped processes: %+v", st)
	}
	if m.StopLeftovers() {
		t.Fatal("second StopLeftovers found something to stop")
	}
}
