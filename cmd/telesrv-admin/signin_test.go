package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"telesrv/internal/procctl"
)

func newSignInTestServer(t *testing.T, env string, loaded bool) *server {
	t.Helper()
	dir := t.TempDir()
	if env != "" {
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := procctl.NewManager(dir)
	m.Logf = func(string, ...any) {}
	return &server{cfg: uiConfig{RepoRoot: dir, EmailSignupEnabled: loaded}, serverCtl: m}
}

func TestAccountIdentityFollowsEmailSignupSetting(t *testing.T) {
	cases := []struct {
		name   string
		env    string
		loaded bool
		want   string
	}{
		{"no .env, loaded off", "", false, "phone"},
		{"no .env, loaded on", "", true, "email"},
		{".env on", "TELESRV_EMAIL_SIGNUP_ENABLE=true\n", false, "email"},
		// A saved change shows before the restart that applies it.
		{".env off overrides loaded on", "TELESRV_EMAIL_SIGNUP_ENABLE=false\n", true, "phone"},
		{"unparsable keeps loaded", "TELESRV_EMAIL_SIGNUP_ENABLE=maybe\n", true, "email"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newSignInTestServer(t, tc.env, tc.loaded)
			if got := s.accountIdentity(); got != tc.want {
				t.Fatalf("accountIdentity() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSignInOverviewWithoutReadStore(t *testing.T) {
	s := newSignInTestServer(t, "TELESRV_EMAIL_SIGNUP_ENABLE=true\n", false)
	rec := httptest.NewRecorder()
	s.handleSignInOverviewAPI(rec, httptest.NewRequest(http.MethodGet, "/api/server/sign-in", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["identity"] != "email" {
		t.Fatalf("identity = %v, want email", body["identity"])
	}
	if _, ok := body["accounts"]; ok {
		t.Fatalf("accounts present without a read store: %v", body)
	}
}

func TestRefuseEmailSignupAccountWithoutReadStoreLetsThrough(t *testing.T) {
	s := newSignInTestServer(t, "", false)
	rec := httptest.NewRecorder()
	if s.refuseEmailSignupAccount(rec, context.Background(), 42, "phone number") {
		t.Fatalf("refused without a read store: %s", rec.Body.String())
	}
}
