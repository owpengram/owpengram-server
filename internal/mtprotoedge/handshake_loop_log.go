package mtprotoedge

import (
	"net"
	"sync"
	"time"
)

// handshakeLoopLogEvery is how often one remote IP may produce a log line
// about an aborted req_pq restart loop (see errTooManyHandshakeReqPQ).
//
// Clients that never finish a key exchange (scanners, third-party apps with a
// foreign RSA key, ...) hit the loop guard over and over, around once a second
// per IP and around ten times a second across a public server. Logging every
// abort turned the server log into gigabytes of the same line; one line per IP
// per window, carrying how many aborts it stands for, keeps the signal.
const handshakeLoopLogEvery = 5 * time.Minute

// handshakeLoopLogMaxIPs bounds the tracked IPs so a wide scan cannot grow the
// map without limit; when it is full the map starts over, which at worst logs
// one extra line per IP.
const handshakeLoopLogMaxIPs = 10000

type handshakeLoopLogEntry struct {
	lastLogged time.Time
	lastSeen   time.Time
	suppressed int
}

// handshakeLoopLog throttles "req_pq restart loop" log lines per remote IP.
type handshakeLoopLog struct {
	mu     sync.Mutex
	every  time.Duration
	maxIPs int
	byIP   map[string]*handshakeLoopLogEntry
	lastGC time.Time
}

func newHandshakeLoopLog(every time.Duration, maxIPs int) *handshakeLoopLog {
	return &handshakeLoopLog{
		every:  every,
		maxIPs: maxIPs,
		byIP:   make(map[string]*handshakeLoopLogEntry),
	}
}

// note records one aborted handshake from remote ("ip:port" or a bare ip) at
// now. It reports whether a line should be logged now and how many aborts from
// that IP were skipped since its previous line.
func (l *handshakeLoopLog) note(remote string, now time.Time) (emit bool, suppressed int) {
	ip := remote
	if host, _, err := net.SplitHostPort(remote); err == nil {
		ip = host
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.gc(now)
	e, ok := l.byIP[ip]
	if !ok {
		if len(l.byIP) >= l.maxIPs {
			l.byIP = make(map[string]*handshakeLoopLogEntry)
		}
		l.byIP[ip] = &handshakeLoopLogEntry{lastLogged: now, lastSeen: now}
		return true, 0
	}
	e.lastSeen = now
	if now.Sub(e.lastLogged) >= l.every {
		suppressed = e.suppressed
		e.suppressed = 0
		e.lastLogged = now
		return true, suppressed
	}
	e.suppressed++
	return false, 0
}

// gc drops IPs that have been quiet for two windows. Called with mu held.
func (l *handshakeLoopLog) gc(now time.Time) {
	if now.Sub(l.lastGC) < l.every {
		return
	}
	l.lastGC = now
	for ip, e := range l.byIP {
		if now.Sub(e.lastSeen) > 2*l.every {
			delete(l.byIP, ip)
		}
	}
}
