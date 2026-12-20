package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writePanelEnv points config loading at a temp .env holding the panel's own
// essentials plus extra lines.
func writePanelEnv(t *testing.T, extra string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "panel.env")
	content := "TELESRV_ADMIN_UI_PASSWORD=test-password\n" +
		"TELESRV_ADMIN_API_TOKEN=test-api-token\n" +
		"TELESRV_ADMIN_SESSION_KEY=test-session-key\n" + extra
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TELESRV_CONFIG", path)
}

// The report that started this: one bad server setting kept the panel -- the
// tool to fix it -- from starting at all.
func TestPanelStartsWithBrokenServerSettingAndReportsIt(t *testing.T) {
	writePanelEnv(t, "TELESRV_PUBLIC_BASE_URL=https://example.test/#home\n"+
		"TELESRV_PUBLIC_DOWNLOAD_URL=ftp://example.test\n")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("panel refused to start: %v", err)
	}
	if cfg.Password != "test-password" {
		t.Fatal("panel lost its own settings")
	}

	srv := &server{}
	rec := httptest.NewRecorder()
	srv.handleConfigIssuesAPI(rec, httptest.NewRequest(http.MethodGet, "/api/server/config-issues", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	var out configIssuesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var blocking, fallback bool
	for _, issue := range out.Issues {
		if issue.Key == "TELESRV_PUBLIC_BASE_URL" && issue.Blocking {
			blocking = true
		}
		if issue.Key == "TELESRV_PUBLIC_DOWNLOAD_URL" && !issue.Blocking {
			fallback = true
		}
	}
	if !blocking || !fallback {
		t.Fatalf("issues = %+v, want PUBLIC_BASE_URL blocking and PUBLIC_DOWNLOAD_URL as a fallback", out.Issues)
	}
}

func TestPanelStillRefusesItsOwnBrokenSetting(t *testing.T) {
	writePanelEnv(t, "TELESRV_ADMIN_UI_PERMISSIONS=bad!permission\n")
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "TELESRV_ADMIN_UI_PERMISSIONS") {
		t.Fatalf("err = %v, want a refusal naming TELESRV_ADMIN_UI_PERMISSIONS", err)
	}
}

func TestPanelEssentialKeys(t *testing.T) {
	for key, want := range map[string]bool{
		"TELESRV_ADMIN_UI_ADDR":       true,
		"TELESRV_ADMIN_UI_PASSWORD":   true,
		"TELESRV_ADMIN_SESSION_KEY":   true,
		"TELESRV_ADMIN_API_TOKEN":     true,
		"TELESRV_POSTGRES_DSN":        true,
		"TELESRV_POSTGRES_MODE":       true,
		"TELESRV_ADMIN_SCOPED_TOKENS": false,
		"TELESRV_PUBLIC_BASE_URL":     false,
		"TELESRV_LISTEN":              false,
	} {
		if got := panelEssentialKey(key); got != want {
			t.Errorf("panelEssentialKey(%s) = %v, want %v", key, got, want)
		}
	}
}

func TestSaveValidationRefusesBadValue(t *testing.T) {
	writePanelEnv(t, "")
	root := t.TempDir()
	template := "TELESRV_PUBLIC_APP_SCHEME=owpg\n# TELESRV_PUBLIC_DOWNLOAD_URL=\n"
	if err := os.WriteFile(filepath.Join(root, ".env.example"), []byte(template), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("TELESRV_PUBLIC_APP_SCHEME=owpg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &server{serverCtl: newServerCtl(root)}

	bad := srv.validateEnvValues(map[string]string{"TELESRV_PUBLIC_APP_SCHEME": "tg"})
	if bad.OK || bad.Key != "TELESRV_PUBLIC_APP_SCHEME" {
		t.Fatalf("bad value: %+v, want refused at TELESRV_PUBLIC_APP_SCHEME", bad)
	}
	if good := srv.validateEnvValues(map[string]string{"TELESRV_PUBLIC_DOWNLOAD_URL": "https://example.test/#download"}); !good.OK {
		t.Fatalf("good value refused: %+v", good)
	}

	// The dry run of the save command refuses it too, and nothing is written.
	raw, _ := json.Marshal(updateServerEnvAPIRequest{Reason: "test", Values: map[string]string{"TELESRV_PUBLIC_APP_SCHEME": "tg"}})
	req := httptest.NewRequest(http.MethodPost, "/api/actions/update-server-env", strings.NewReader(string(raw)))
	rec := httptest.NewRecorder()
	srv.handleUpdateServerEnvAPI(rec, req)
	var result struct {
		Status  string         `json:"status"`
		Error   string         `json:"error"`
		Details map[string]any `json:"details"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &result)
	if result.Status != "failed" || result.Details["key"] != "TELESRV_PUBLIC_APP_SCHEME" {
		t.Fatalf("dry run = %s, want failed at TELESRV_PUBLIC_APP_SCHEME", rec.Body.String())
	}
	data, _ := os.ReadFile(filepath.Join(root, ".env"))
	if string(data) != "TELESRV_PUBLIC_APP_SCHEME=owpg\n" {
		t.Fatalf(".env changed by validation: %q", data)
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".env.check") {
			t.Fatalf("validation left %s behind", e.Name())
		}
	}
}
