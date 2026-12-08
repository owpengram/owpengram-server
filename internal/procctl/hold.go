package procctl

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A maintenance hold lets another process (owpengram-ctl backup) take the
// database offline under a RUNNING supervisor: the supervisor stops
// owpengram-server and the embedded PostgreSQL, acknowledges, and starts them
// again once the hold is released. Stopping the supervisor instead would not
// work where a process manager (pm2, systemd) restarts it at once -- it would
// bring PostgreSQL back up in the middle of the copy.
//
// The hold file carries the requesting process's PID; a hold whose owner is
// gone (the backup crashed) is dropped, so the server cannot stay down forever.
const (
	holdRequestFileName = ".ctl_hold"
	holdAckFileName     = ".ctl_held"
)

// holdState is the supervisor's view of the hold. preempt returns a channel
// that is closed when a hold begins, so a running owpengram-server is asked to
// stop; it stays closed until the hold ends.
type holdState struct {
	mu sync.Mutex
	on bool
	ch chan struct{}
}

func newHoldState() *holdState { return &holdState{ch: make(chan struct{})} }

func (h *holdState) active() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.on
}

func (h *holdState) preempt() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ch
}

func (h *holdState) begin() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.on {
		return
	}
	h.on = true
	close(h.ch)
}

func (h *holdState) end() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.on {
		return
	}
	h.on = false
	h.ch = make(chan struct{})
}

// holdRequested reports whether a live process holds the supervisor. A hold
// file whose owner PID is gone is removed.
func (m *Manager) holdRequested() bool {
	path := filepath.Join(m.Root, holdRequestFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || !pidAlive(pid) {
		_ = os.Remove(path)
		return false
	}
	return true
}

// Hold asks a running supervisor to stop owpengram-server and the embedded
// PostgreSQL and waits until it has. held is false (and release a no-op) when
// no supervisor is running -- then nothing would start them anyway. release
// must always be called; it lets the supervisor start everything again.
func (m *Manager) Hold(timeout time.Duration) (release func(), held bool, err error) {
	noop := func() {}
	if !pidAlive(m.loadState().CtlPID) {
		return noop, false, nil
	}
	reqPath := filepath.Join(m.Root, holdRequestFileName)
	ackPath := filepath.Join(m.Root, holdAckFileName)
	_ = os.Remove(ackPath)
	if err := os.WriteFile(reqPath, []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return noop, false, fmt.Errorf("request maintenance hold: %w", err)
	}
	release = func() {
		_ = os.Remove(reqPath)
		// Wait (bounded) for the supervisor to notice, so a caller that
		// exits right away still sees the server coming back.
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(ackPath); os.IsNotExist(err) {
				return
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(ackPath); err == nil {
			return release, true, nil
		}
		if !pidAlive(m.loadState().CtlPID) {
			release()
			return noop, false, fmt.Errorf("owpengram-ctl exited while the maintenance hold was requested")
		}
		time.Sleep(300 * time.Millisecond)
	}
	release()
	return noop, false, fmt.Errorf("owpengram-ctl did not stop the server and PostgreSQL within %s", timeout)
}
