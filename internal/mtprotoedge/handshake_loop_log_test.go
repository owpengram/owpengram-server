package mtprotoedge

import (
	"testing"
	"time"
)

func TestHandshakeLoopLogThrottlesPerIP(t *testing.T) {
	l := newHandshakeLoopLog(5*time.Minute, 100)
	t0 := time.Unix(1_000_000, 0)

	if emit, n := l.note("203.0.113.7:40000", t0); !emit || n != 0 {
		t.Fatalf("first abort: emit=%v suppressed=%d, want true/0", emit, n)
	}
	// The same IP from other ports inside the window is counted, not logged.
	for i := 1; i <= 120; i++ {
		if emit, _ := l.note("203.0.113.7:4"+string(rune('0'+i%10))+"000", t0.Add(time.Duration(i)*time.Second)); emit {
			t.Fatalf("abort %d inside the window was logged", i)
		}
	}
	// Another IP is independent.
	if emit, _ := l.note("198.51.100.9:1234", t0.Add(time.Minute)); !emit {
		t.Fatalf("a different IP must be logged on its first abort")
	}
	// After the window the next abort logs and reports what it stood for.
	if emit, n := l.note("203.0.113.7:50000", t0.Add(5*time.Minute)); !emit || n != 120 {
		t.Fatalf("after the window: emit=%v suppressed=%d, want true/120", emit, n)
	}
	if emit, _ := l.note("203.0.113.7:50001", t0.Add(5*time.Minute+time.Second)); emit {
		t.Fatalf("the counter must restart after a logged line")
	}
}

func TestHandshakeLoopLogForgetsQuietIPsAndStaysBounded(t *testing.T) {
	l := newHandshakeLoopLog(time.Minute, 3)
	t0 := time.Unix(2_000_000, 0)

	for _, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"} {
		l.note(ip+":1", t0)
	}
	// A fourth IP on a full map starts it over instead of growing it.
	l.note("192.0.2.4:1", t0)
	if len(l.byIP) > 3 {
		t.Fatalf("tracked IPs = %d, want at most 3", len(l.byIP))
	}
	// IPs quiet for two windows are dropped on the next call.
	l.note("192.0.2.5:1", t0.Add(3*time.Minute))
	if _, ok := l.byIP["192.0.2.4"]; ok {
		t.Fatalf("a quiet IP was not forgotten")
	}
	if _, ok := l.byIP["192.0.2.5"]; !ok {
		t.Fatalf("the active IP must stay tracked")
	}
}
