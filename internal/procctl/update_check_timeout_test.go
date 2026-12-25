package procctl

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// shorten sets *p to v for the duration of the test.
func shorten[T any](t *testing.T, p *T, v T) {
	t.Helper()
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

// hangingServer accepts requests and never answers until the test ends.
func hangingServer(t *testing.T) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	return srv
}

// closedAddr is a local address nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// "Check updates" on an offline server: GitHub never answers, so the check
// gives up at its timeout with ErrGitHubUnreachable instead of spinning.
func TestCheckReleaseGivesUpWhenGitHubDoesNotAnswer(t *testing.T) {
	shorten(t, &releaseCheckTimeout, 300*time.Millisecond)
	srv := hangingServer(t)
	m := NewManager(t.TempDir())
	m.ReleaseURL = srv.URL + "/latest"
	started := time.Now()
	_, _, err := m.CheckRelease(context.Background())
	if !errors.Is(err, ErrGitHubUnreachable) {
		t.Fatalf("CheckRelease err = %v, want ErrGitHubUnreachable", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("CheckRelease took %s, want it to stop at its timeout", elapsed)
	}
}

func TestCheckReleaseNoNetworkIsUnreachable(t *testing.T) {
	m := NewManager(t.TempDir())
	m.ReleaseURL = "http://" + closedAddr(t) + "/latest"
	if _, _, err := m.CheckRelease(context.Background()); !errors.Is(err, ErrGitHubUnreachable) {
		t.Fatalf("CheckRelease err = %v, want ErrGitHubUnreachable", err)
	}
}

// A rate-limited answer is GitHub reachable but refusing: said as such.
func TestCheckReleaseRateLimitIsNotUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	m := NewManager(t.TempDir())
	m.ReleaseURL = srv.URL + "/latest"
	_, _, err := m.CheckRelease(context.Background())
	if err == nil || errors.Is(err, ErrGitHubUnreachable) || !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("CheckRelease err = %v, want a rate-limit error", err)
	}
}

// gitCheckout makes root a git repository whose origin is remoteURL.
func gitCheckout(t *testing.T, remoteURL string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", remoteURL},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return root
}

// A git checkout whose remote hangs: git fetch is stopped at its timeout.
func TestCheckUpdatesGitFetchStopsAtTimeout(t *testing.T) {
	shorten(t, &gitFetchTimeout, time.Second)
	shorten(t, &gitWaitDelay, time.Second)
	srv := hangingServer(t)
	m := NewManager(gitCheckout(t, srv.URL+"/owpengram-server.git"))
	started := time.Now()
	_, err := m.CheckUpdates(context.Background())
	if !errors.Is(err, ErrGitHubUnreachable) || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("CheckUpdates err = %v, want a git fetch timeout", err)
	}
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("CheckUpdates took %s, want it to stop at its timeout", elapsed)
	}
}

func TestCheckUpdatesUnreachableRemote(t *testing.T) {
	m := NewManager(gitCheckout(t, "http://"+closedAddr(t)+"/owpengram-server.git"))
	if _, err := m.CheckUpdates(context.Background()); !errors.Is(err, ErrGitHubUnreachable) {
		t.Fatalf("CheckUpdates err = %v, want ErrGitHubUnreachable", err)
	}
}
