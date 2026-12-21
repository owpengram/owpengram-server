package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/admin"
)

// The provider switch forwards the signed-in operator, the provider and
// the settings version, and is a dry run until the operator confirms.
func TestPaymentsProviderEnabledBFF(t *testing.T) {
	upstream := &verificationUpstream{body: admin.CommandResult{CommandID: "c1", Status: "completed", DryRun: true}}
	api := httptest.NewServer(upstream.handler(t))
	defer api.Close()
	srv := &server{cfg: uiConfig{AdminAPIURL: api.URL, AdminAPIToken: "api-secret"}}

	call := func(body string) *httptest.ResponseRecorder {
		req := requestWithActor(httptest.NewRequest(http.MethodPost, "/api/actions/payments-provider-enabled", strings.NewReader(body)), "operator")
		rec := httptest.NewRecorder()
		srv.handlePaymentsProviderEnabledAPI(rec, req)
		return rec
	}
	if rec := call(`{"reason":"x","enabled":true}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("no provider: status=%d", rec.Code)
	}
	rec := call(`{"reason":"provider maintenance","provider":"nowpayments","enabled":false,"expected_version":7}`)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if upstream.path != "/v1/payments/provider/enabled" {
		t.Fatalf("upstream path=%q", upstream.path)
	}
	var got admin.PaymentsProviderEnabledRequest
	if err := json.Unmarshal(upstream.raw, &got); err != nil {
		t.Fatalf("decode: %v (%s)", err, upstream.raw)
	}
	if got.Actor != "operator" || got.Provider != "nowpayments" || got.Enabled || got.ExpectedVersion != 7 || !got.DryRun || got.CommandID == "" {
		t.Fatalf("forwarded=%+v", got)
	}
}
