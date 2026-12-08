package procctl

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestHoldWithoutSupervisorIsNoop(t *testing.T) {
	m := NewManager(t.TempDir())
	release, held, err := m.Hold(time.Second)
	if err != nil || held {
		t.Fatalf("held=%v err=%v, want a no-op", held, err)
	}
	release()
	if _, err := os.Stat(filepath.Join(m.Root, holdRequestFileName)); !os.IsNotExist(err) {
		t.Fatal("hold file written with no supervisor running")
	}
}

func TestHoldHandshake(t *testing.T) {
	m := NewManager(t.TempDir())
	// This test process plays the running supervisor.
	m.updateState(func(s *State) { s.CtlPID = os.Getpid() })
	ack := filepath.Join(m.Root, holdAckFileName)
	done := make(chan struct{})
	go func() {
		defer close(done)
		active := false
		for i := 0; i < 200; i++ {
			req := m.holdRequested()
			switch {
			case req && !active:
				active = true
				os.WriteFile(ack, nil, 0o644)
			case !req && active:
				os.Remove(ack)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()

	release, held, err := m.Hold(5 * time.Second)
	if err != nil || !held {
		t.Fatalf("held=%v err=%v", held, err)
	}
	if _, err := os.Stat(ack); err != nil {
		t.Fatal("Hold returned before the acknowledgement")
	}
	release()
	if _, err := os.Stat(filepath.Join(m.Root, holdRequestFileName)); !os.IsNotExist(err) {
		t.Fatal("release left the hold file")
	}
	if _, err := os.Stat(ack); !os.IsNotExist(err) {
		t.Fatal("release returned before the supervisor let go")
	}
	<-done
}

func TestHoldTimesOutAndCleansUp(t *testing.T) {
	m := NewManager(t.TempDir())
	m.updateState(func(s *State) { s.CtlPID = os.Getpid() })
	_, held, err := m.Hold(700 * time.Millisecond)
	if err == nil || held {
		t.Fatalf("held=%v err=%v, want a timeout", held, err)
	}
	if _, err := os.Stat(filepath.Join(m.Root, holdRequestFileName)); !os.IsNotExist(err) {
		t.Fatal("timed-out hold left its request behind")
	}
}

func TestHoldRequestedDropsDeadOwner(t *testing.T) {
	m := NewManager(t.TempDir())
	path := filepath.Join(m.Root, holdRequestFileName)
	for _, content := range []string{"garbage", "0"} {
		os.WriteFile(path, []byte(content), 0o644)
		if m.holdRequested() {
			t.Fatalf("hold owned by %q counted as live", content)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("stale hold file %q not removed", content)
		}
	}
	os.WriteFile(path, []byte("  "+strconv.Itoa(os.Getpid())+"\n"), 0o644)
	if !m.holdRequested() {
		t.Fatal("hold owned by a live process not seen")
	}
}

func TestHoldStatePreempt(t *testing.T) {
	h := newHoldState()
	ch := h.preempt()
	select {
	case <-ch:
		t.Fatal("preempt closed before a hold")
	default:
	}
	h.begin()
	h.begin() // idempotent
	select {
	case <-ch:
	default:
		t.Fatal("preempt not closed by begin")
	}
	if !h.active() {
		t.Fatal("not active")
	}
	h.end()
	if h.active() {
		t.Fatal("still active")
	}
	select {
	case <-h.preempt():
		t.Fatal("a new run is preempted after the hold ended")
	default:
	}
}
