//go:build windows

package procctl

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestMain lets the test binary play owpengram-ctl and one of its children
// (PROCCTL_TEST_JOB=ctl / child).
func TestMain(m *testing.M) {
	switch os.Getenv("PROCCTL_TEST_JOB") {
	case "ctl":
		if err := bindChildrenToCtl(); err != nil {
			fmt.Println("bind:", err)
			os.Exit(1)
		}
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "PROCCTL_TEST_JOB=child")
		if err := child.Start(); err != nil {
			fmt.Println("start:", err)
			os.Exit(1)
		}
		fmt.Println(child.Process.Pid)
		time.Sleep(2 * time.Minute)
		os.Exit(0)
	case "child":
		time.Sleep(2 * time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// When owpengram-ctl is ended by force, everything it started goes with it.
func TestJobEndsChildrenWhenCtlIsKilled(t *testing.T) {
	ctl := exec.Command(os.Args[0])
	ctl.Env = append(os.Environ(), "PROCCTL_TEST_JOB=ctl")
	out, err := ctl.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := ctl.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		_ = ctl.Process.Kill()
		t.Fatalf("read child pid: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		_ = ctl.Process.Kill()
		t.Fatalf("helper said %q", line)
	}
	child, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(childPID))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = windows.TerminateProcess(child, 1)
		windows.CloseHandle(child)
	})

	if ev, _ := windows.WaitForSingleObject(child, 0); ev == windows.WAIT_OBJECT_0 {
		t.Fatal("child exited before ctl was killed")
	}
	_ = ctl.Process.Kill() // TerminateProcess, like Task Manager or Stop-Process
	_ = ctl.Wait()
	if ev, _ := windows.WaitForSingleObject(child, 5000); ev != windows.WAIT_OBJECT_0 {
		t.Fatal("the child outlived the killed ctl")
	}
}
