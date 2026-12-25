package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/procctl"
)

// "Check updates" on a server without internet: the admin gets a plain
// "Can't reach GitHub" error (502) instead of a button that spins forever.
func TestCheckServerUpdatesOfflineSaysGitHubIsUnreachable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()

	ctl := procctl.NewManager(t.TempDir()) // no go.mod: a release-archive install
	ctl.ReleaseURL = "http://" + closed + "/latest"
	srv := &server{serverCtl: ctl}

	rec := httptest.NewRecorder()
	srv.handleCheckServerUpdatesAPI(rec, httptest.NewRequest(http.MethodGet, "/api/server/check-updates", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, body = %s, want 502", rec.Code, rec.Body.String())
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.HasPrefix(body.Error, "Can't reach GitHub to check for updates.") {
		t.Fatalf("error = %q, want it to say GitHub can't be reached", body.Error)
	}
}
