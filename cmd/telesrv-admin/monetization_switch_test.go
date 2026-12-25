package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The session tells the panel whether TELESRV_MONETIZATION_ENABLED is on, so
// it can hide the Economy pages of a messaging-only server.
func TestPanelSessionReportsMonetization(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		srv := panelServer(t, permissionAll)
		srv.cfg.MonetizationEnabled = enabled
		cookies, _ := signIn(t, srv)
		rec := httptest.NewRecorder()
		srv.routes().ServeHTTP(rec, withCookies(httptest.NewRequest(http.MethodGet, "/api/session", nil), cookies))
		if rec.Code != http.StatusOK {
			t.Fatalf("session status=%d body=%s", rec.Code, rec.Body.String())
		}
		var body struct {
			MonetizationEnabled *bool `json:"monetization_enabled"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.MonetizationEnabled == nil || *body.MonetizationEnabled != enabled {
			t.Fatalf("enabled=%v: session body=%s", enabled, rec.Body.String())
		}
	}
}
