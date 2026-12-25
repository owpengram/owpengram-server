package procctl

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"telesrv/internal/config"
	"telesrv/internal/embeddedpg"
)

// stopRequestFileName is how `owpengram-ctl stop` asks a running supervisor to
// shut down. A file rather than a signal because Windows has no signal that
// lets a process clean up after itself (the embedded PostgreSQL must be
// stopped gracefully, not killed).
const stopRequestFileName = ".ctl_stop"

const (
	// A process that stayed up this long before exiting was not crash-looping,
	// so it is started again at once instead of backing off.
	healthyRunTime = 10 * time.Second
	maxBackoff     = 30 * time.Second
	// stopGrace is how long a child gets to exit after a polite request before
	// it is killed.
	stopGrace = 15 * time.Second
)

// EnvValue reads one key from .env ("" when absent).
func (m *Manager) EnvValue(key string) string {
	values, err := m.readEnvFile()
	if err != nil {
		return ""
	}
	return values[key]
}

// StorageConfigured reports whether the first-run wizard's storage step has
// been done: .env names where PostgreSQL lives. An .env written by an older
// version (it carries a DSN or a TELESRV_EDITION) counts, so an existing
// install starts straight away instead of asking again.
func (m *Manager) StorageConfigured() bool {
	values, err := m.readEnvFile()
	if err != nil {
		return false
	}
	return values["TELESRV_POSTGRES_MODE"] != "" || values["TELESRV_EDITION"] != "" || values["TELESRV_POSTGRES_DSN"] != ""
}

// stateMu serializes the read-modify-write of the PID file between the
// supervisor's goroutines.
var stateMu sync.Mutex

func (m *Manager) updateState(f func(*State)) {
	stateMu.Lock()
	defer stateMu.Unlock()
	st := m.loadState()
	f(&st)
	_ = m.saveState(st)
}

// RequestStop asks a running supervisor to shut down and waits for it to be
// gone. It reports false when none was running.
func (m *Manager) RequestStop(timeout time.Duration) (bool, error) {
	st := m.loadState()
	if !pidAlive(st.CtlPID) {
		return false, nil
	}
	if err := os.WriteFile(filepath.Join(m.Root, stopRequestFileName), nil, 0o644); err != nil {
		return true, err
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !pidAlive(st.CtlPID) {
			return true, nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return true, fmt.Errorf("owpengram-ctl (pid %d) did not stop within %s", st.CtlPID, timeout)
}

// Run is the whole program: it blocks until ctx is cancelled (or a stop is
// requested), keeping owpengram-admin-panel and owpengram-server running, and
// stops everything on the way out. logf receives one line per event.
//
// onAdminReady, when set, is called once owpengram-admin-panel is listening --
// it starts even before the first-run storage setup, so this is the moment the
// operator can open the panel and log in. onServerReady, when set, is called
// once owpengram-server is actually listening (migrations and the one-time
// media seed run first, and on a first run it only happens after the setup).
func (m *Manager) Run(ctx context.Context, logf func(format string, args ...any), onAdminReady, onServerReady func()) error {
	st := m.loadState()
	if st.CtlPID != os.Getpid() && pidAlive(st.CtlPID) {
		return fmt.Errorf("owpengram-ctl is already running (pid %d) -- stop it first with `owpengram-ctl stop`", st.CtlPID)
	}
	// On Windows: nothing started from here on can outlive this process.
	if err := bindChildrenToCtl(); err != nil {
		logf("warning: could not tie the server's processes to owpengram-ctl (%v) -- if it is ended by force, run `owpengram-ctl stop` to stop what is left", err)
	}
	// Left over from a version that started both detached, or from a ctl that
	// was killed: they would hold the ports the new ones need.
	for _, pid := range []int{st.ServerPID, st.AdminPID} {
		if pid > 0 && pidAlive(pid) {
			logf("stopping a leftover process (pid %d) from an earlier run", pid)
			killPID(pid)
		}
	}
	_ = os.Remove(filepath.Join(m.Root, stopRequestFileName))
	m.updateState(func(s *State) { s.CtlPID, s.ServerPID, s.AdminPID = os.Getpid(), 0, 0 })
	defer m.updateState(func(s *State) { s.CtlPID, s.ServerPID, s.AdminPID = 0, 0, 0 })

	logf("building owpengram-server and owpengram-admin-panel...")
	if log, err := m.buildBoth(ctx); err != nil {
		return fmt.Errorf("build failed: %w\n%s", err, log)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Report readiness once the admin panel is listening. It starts before the
	// server (and, on a first run, before the storage setup is finished), so
	// this is the moment the operator can actually open the panel and log in --
	// even when the server itself is still waiting for the first-run setup.
	if onAdminReady != nil {
		go func() {
			addr := m.adminListenAddr()
			for runCtx.Err() == nil {
				if addr != "" && listening(addr) {
					onAdminReady()
					return
				}
				sleepCtx(runCtx, 500*time.Millisecond)
			}
		}()
	}
	// Report the web client separately: it is served by the server on its own
	// listener, so it only becomes reachable once the server is running -- on
	// a first run that is only after the setup is finished.
	if onServerReady != nil {
		go func() {
			addr := m.serverListenAddr()
			for runCtx.Err() == nil {
				if addr != "" && listening(addr) {
					onServerReady()
					return
				}
				sleepCtx(runCtx, 500*time.Millisecond)
			}
		}()
	}

	pg := &postgresOwner{m: m, logf: logf}
	defer pg.stop()
	holds := newHoldState()
	defer os.Remove(filepath.Join(m.Root, holdAckFileName))

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		m.supervise(runCtx, logf, service{
			name: "owpengram-admin-panel", exe: m.adminExe(), logPath: m.adminLog(),
			setPID: func(pid int) { m.updateState(func(s *State) { s.AdminPID = pid }) },
		})
	}()
	go func() {
		defer wg.Done()
		m.supervise(runCtx, logf, service{
			name: "owpengram-server", exe: m.serverExe(), logPath: m.serverLog(),
			setPID:  func(pid int) { m.updateState(func(s *State) { s.ServerPID = pid }) },
			preempt: holds.preempt,
			gate: func(ctx context.Context) (bool, string) {
				if holds.active() {
					return false, "paused for maintenance (backup)"
				}
				if !m.StorageConfigured() {
					return false, "waiting for the first-run setup to choose where data is stored"
				}
				if err := pg.ensure(ctx); err != nil {
					return false, "PostgreSQL is not ready: " + err.Error()
				}
				return true, ""
			},
		})
	}()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
loop:
	for {
		select {
		case <-ctx.Done():
			logf("stopping...")
			break loop
		case <-ticker.C:
			if _, err := os.Stat(filepath.Join(m.Root, stopRequestFileName)); err == nil {
				_ = os.Remove(filepath.Join(m.Root, stopRequestFileName))
				logf("stop requested")
				break loop
			}
			m.serviceHold(logf, holds, pg)
		}
	}
	cancel()
	wg.Wait()
	logf("owpengram-server and owpengram-admin-panel are stopped")
	return nil
}

// serviceHold starts or ends a maintenance hold (see hold.go): on a new hold
// it stops owpengram-server, waits for it to exit, stops the embedded
// PostgreSQL and acknowledges; once the hold file is gone it lets both start
// again.
func (m *Manager) serviceHold(logf func(string, ...any), holds *holdState, pg *postgresOwner) {
	ackPath := filepath.Join(m.Root, holdAckFileName)
	requested := m.holdRequested()
	switch {
	case requested && !holds.active():
		logf("maintenance hold: stopping owpengram-server and PostgreSQL")
		holds.begin()
		deadline := time.Now().Add(stopGrace + 5*time.Second)
		for time.Now().Before(deadline) && pidAlive(m.loadState().ServerPID) {
			time.Sleep(300 * time.Millisecond)
		}
		if pid := m.loadState().ServerPID; pidAlive(pid) {
			killPID(pid)
		}
		pg.hold()
		if err := os.WriteFile(ackPath, nil, 0o644); err != nil {
			logf("maintenance hold: write acknowledgement: %v", err)
		}
		logf("maintenance hold: server and PostgreSQL are stopped")
	case !requested && holds.active():
		pg.release()
		holds.end()
		_ = os.Remove(ackPath)
		logf("maintenance hold released: starting owpengram-server again")
	}
}

// serverListenAddr returns TELESRV_LISTEN (the listener that carries MTProto
// and, on its HTTP side, the embedded web client) as a loopback dial target,
// or "" when it cannot be determined.
func (m *Manager) serverListenAddr() string {
	addr := m.EnvValue("TELESRV_LISTEN")
	if addr == "" {
		addr = "0.0.0.0:2398" // config default
	}
	return BrowsableHostPort(addr)
}

// adminListenAddr returns TELESRV_ADMIN_UI_ADDR as a loopback dial target, or
// "" when it is unset.
func (m *Manager) adminListenAddr() string {
	return BrowsableHostPort(m.EnvValue("TELESRV_ADMIN_UI_ADDR"))
}

// listening reports whether a TCP listener answers on addr (host:port).
func listening(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// service is one child the supervisor keeps running.
type service struct {
	name, exe, logPath string
	setPID             func(int)
	// preempt, when set, returns a channel that is closed when the running
	// process must stop without the supervisor stopping (a maintenance hold).
	preempt func() <-chan struct{}
	// gate, when set, must report true before each (re)start; otherwise the
	// reason is logged and it is asked again shortly.
	gate func(ctx context.Context) (ok bool, why string)
}

// supervise runs svc until ctx is cancelled, starting it again whenever it
// exits.
func (m *Manager) supervise(ctx context.Context, logf func(string, ...any), svc service) {
	failures := 0
	lastWhy := ""
	for ctx.Err() == nil {
		if svc.gate != nil {
			ok, why := svc.gate(ctx)
			if !ok {
				if why != lastWhy {
					logf("%s: %s", svc.name, why)
					lastWhy = why
				}
				sleepCtx(ctx, 2*time.Second)
				continue
			}
			lastWhy = ""
		}

		started := time.Now()
		childCtx, cancelChild := context.WithCancel(ctx)
		if svc.preempt != nil {
			stopCh := svc.preempt()
			go func() {
				select {
				case <-stopCh:
					cancelChild()
				case <-childCtx.Done():
				}
			}()
		}
		err := m.runChild(childCtx, logf, svc)
		preempted := childCtx.Err() != nil
		cancelChild()
		if ctx.Err() != nil {
			return
		}
		if preempted {
			// Stopped for a maintenance hold: the gate keeps it down until
			// the hold ends, so no crash back-off.
			failures = 0
			continue
		}
		if time.Since(started) >= healthyRunTime {
			failures = 0
		} else {
			failures++
		}
		delay := time.Second
		if failures > 0 {
			delay = time.Duration(1<<min(failures, 5)) * time.Second
			if delay > maxBackoff {
				delay = maxBackoff
			}
		}
		if err != nil {
			logf("%s stopped: %v -- starting it again in %s", svc.name, err, delay)
		} else {
			logf("%s stopped -- starting it again in %s", svc.name, delay)
		}
		sleepCtx(ctx, delay)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// runChild starts the process and blocks until it exits or ctx is cancelled,
// in which case it is asked to stop (and killed if it will not).
func (m *Manager) runChild(ctx context.Context, logf func(string, ...any), svc service) error {
	if err := os.MkdirAll(filepath.Dir(svc.logPath), 0o755); err != nil {
		return fmt.Errorf("mkdir logs: %w", err)
	}
	// A release archive may have been packaged on an OS without an executable
	// bit (NTFS), so set it before exec.
	_ = os.Chmod(svc.exe, 0o755)
	logf2, err := os.OpenFile(svc.logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open log: %w", err)
	}
	defer logf2.Close()

	cmd := exec.Command(svc.exe)
	cmd.Dir = m.Root
	cmd.Stdout = logf2
	cmd.Stderr = logf2
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", svc.exe, err)
	}
	logf("%s started (pid %d)", svc.name, cmd.Process.Pid)
	svc.setPID(cmd.Process.Pid)
	defer svc.setPID(0)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(stopGrace):
			_ = cmd.Process.Kill()
			<-done
		}
		return ctx.Err()
	}
}

// postgresOwner holds the embedded PostgreSQL for the supervisor's lifetime.
// It is started before owpengram-server and survives that process restarting.
type postgresOwner struct {
	m    *Manager
	logf func(string, ...any)

	mu      sync.Mutex
	held    bool // a maintenance hold keeps it stopped
	srv     *embeddedpg.Server
	logFile *os.File // the server writes to it until it is stopped
}

// ensure brings PostgreSQL to the state .env asks for: running when the mode
// is embedded, left alone (and stopped if it was ours) when it is external.
func (p *postgresOwner) ensure(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	embedded, dir, port, err := p.m.embeddedPostgres()
	if !embedded {
		p.stopLocked()
		return nil
	}
	if p.held {
		return fmt.Errorf("paused for maintenance")
	}
	if p.srv != nil {
		return nil
	}
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Join(p.m.Root, "logs"), 0o755); err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(p.m.Root, "logs", "postgres.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}

	p.logf("starting the embedded PostgreSQL on port %d (data in %s)", port, dir)
	srv, err := embeddedpg.StartContext(ctx, dir, port, logFile)
	if err != nil {
		logFile.Close()
		return err
	}
	p.srv, p.logFile = srv, logFile
	p.logf("embedded PostgreSQL is ready")
	return nil
}

// embeddedPostgres reports whether .env asks for the embedded PostgreSQL,
// and where its folder is and which port it listens on. The process
// environment wins over .env, the same as in config.Load, so the processes
// started here and this agree on the port and the folder.
func (m *Manager) embeddedPostgres() (embedded bool, dir string, port int, err error) {
	fileValues, _ := m.readEnvFile()
	value := func(key string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return fileValues[key]
	}
	mode := config.ResolvePostgresMode(value("TELESRV_POSTGRES_MODE"), value("TELESRV_EDITION"), value("TELESRV_POSTGRES_DSN"))
	if mode != config.PostgresModeEmbedded {
		return false, "", 0, nil
	}
	dir = value("TELESRV_EMBEDDED_POSTGRES_DIR")
	if dir == "" {
		dir = "data/postgres"
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(m.Root, dir)
	}
	port = embeddedpg.DefaultPort
	if v := value("TELESRV_EMBEDDED_POSTGRES_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > 65535 {
			return true, dir, 0, fmt.Errorf("TELESRV_EMBEDDED_POSTGRES_PORT %q is not a port", v)
		}
		port = n
	}
	return true, dir, port, nil
}

// StopLeftovers stops what an owpengram-ctl that was ended by force left
// running -- owpengram-server, the admin panel and this install's embedded
// PostgreSQL (on Unix they all outlive it) -- when no owpengram-ctl is
// running. It reports whether there was anything to stop.
func (m *Manager) StopLeftovers() bool {
	st := m.loadState()
	if pidAlive(st.CtlPID) {
		return false
	}
	found := false
	for _, pid := range []int{st.ServerPID, st.AdminPID} {
		if pid > 0 && pidAlive(pid) {
			killPID(pid)
			found = true
		}
	}
	m.updateState(func(s *State) { s.CtlPID, s.ServerPID, s.AdminPID = 0, 0, 0 })
	if embedded, dir, _, _ := m.embeddedPostgres(); embedded && dir != "" && embeddedpg.StopStale(dir) {
		found = true
	}
	return found
}

// hold stops PostgreSQL and keeps ensure from starting it until release.
func (p *postgresOwner) hold() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.held = true
	p.stopLocked()
}

func (p *postgresOwner) release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.held = false
}

func (p *postgresOwner) stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked()
}

func (p *postgresOwner) stopLocked() {
	if p.srv == nil {
		return
	}
	p.logf("stopping the embedded PostgreSQL")
	if err := p.srv.Stop(); err != nil {
		p.logf("stopping the embedded PostgreSQL: %v", err)
	} else {
		p.logf("embedded PostgreSQL is stopped")
	}
	p.srv = nil
	if p.logFile != nil {
		p.logFile.Close()
		p.logFile = nil
	}
}
