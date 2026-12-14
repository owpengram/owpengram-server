package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/admin"
)

type captureCryptoPayService struct {
	fakeService
	credit, resolve admin.CryptoPayInvoiceRequest
}

func (s *captureCryptoPayService) CreditCryptoInvoice(_ context.Context, req admin.CryptoPayInvoiceRequest) (admin.CommandResult, error) {
	s.credit = req
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayCredit, Status: "ok"}, nil
}

func (s *captureCryptoPayService) ResolveCryptoInvoice(_ context.Context, req admin.CryptoPayInvoiceRequest) (admin.CommandResult, error) {
	s.resolve = req
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayResolve, Status: "ok"}, nil
}

func TestAdminAPICryptoPayCreditAndResolve(t *testing.T) {
	svc := &captureCryptoPayService{}
	srv := &Server{
		token: "master",
		scoped: []ScopedToken{
			{Name: "billing", Token: "scoped-premium", Permissions: []string{PermissionPremiumManage}},
			{Name: "reviewer", Token: "scoped-review", Permissions: []string{PermissionVerificationReview}},
		},
		svc: svc,
	}
	body := `{"command_id":"cp-1","actor":"ops","reason":"paid from an exchange","invoice_id":17}`
	call := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		srv.routes().ServeHTTP(rec, req)
		return rec
	}
	if rec := call("/v1/cryptopay/credit", "master"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"action":"cryptopay.credit"`) {
		t.Fatalf("credit status=%d body=%s", rec.Code, rec.Body.String())
	}
	if svc.credit.InvoiceID != 17 || svc.credit.Reason != "paid from an exchange" || svc.credit.Actor != "ops" {
		t.Fatalf("decoded credit = %+v", svc.credit)
	}
	if rec := call("/v1/cryptopay/resolve", "scoped-premium"); rec.Code != http.StatusOK || svc.resolve.InvoiceID != 17 {
		t.Fatalf("resolve status=%d body=%s req=%+v", rec.Code, rec.Body.String(), svc.resolve)
	}
	for _, token := range []string{"", "scoped-review", "wrong"} {
		if rec := call("/v1/cryptopay/credit", token); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
			t.Fatalf("token %q: status=%d", token, rec.Code)
		}
	}
}

func (fakeService) SetCryptoPaySettings(_ context.Context, req admin.CryptoPaySettingsRequest) (admin.CommandResult, error) {
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPaySettings, Status: "completed"}, nil
}

type captureCryptoSettingsService struct {
	fakeService
	settings admin.CryptoPaySettingsRequest
}

func (s *captureCryptoSettingsService) SetCryptoPaySettings(_ context.Context, req admin.CryptoPaySettingsRequest) (admin.CommandResult, error) {
	s.settings = req
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPaySettings, Status: "completed"}, nil
}

func TestAdminAPICryptoPaySettingsRoutes(t *testing.T) {
	svc := &captureCryptoSettingsService{}
	srv := &Server{
		token: "master",
		scoped: []ScopedToken{
			{Name: "billing", Token: "scoped-premium", Permissions: []string{PermissionPremiumManage}},
			{Name: "reviewer", Token: "scoped-review", Permissions: []string{PermissionVerificationReview}},
		},
		svc: svc,
	}
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		srv.routes().ServeHTTP(rec, req)
		return rec
	}
	settings := `{"command_id":"s-1","actor":"ops","reason":"new prices","dry_run":true,"packages":{"mode":"set","value":"100:1"},"expected_version":3}`
	if rec := call(http.MethodPost, "/v1/cryptopay/settings/set", "scoped-premium", settings); rec.Code != http.StatusOK {
		t.Fatalf("settings status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !svc.settings.DryRun || svc.settings.ExpectedVersion != 3 || svc.settings.Reason != "new prices" || svc.settings.Packages.Value != "100:1" {
		t.Fatalf("decoded settings = %+v", svc.settings)
	}
	// The removed server wallet's settings are refused (unknown fields).
	retired := `{"command_id":"s-2","actor":"ops","reason":"x","dry_run":true,"rpc_url":{"mode":"set","value":"https://rpc"},"expected_version":3}`
	if rec := call(http.MethodPost, "/v1/cryptopay/settings/set", "scoped-premium", retired); rec.Code == http.StatusOK {
		t.Fatalf("rpc_url accepted: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/v1/cryptopay/settings/set", "scoped-review", settings); rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
		t.Fatalf("settings with another permission: %d", rec.Code)
	}
	// The server wallet's routes are gone.
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/v1/cryptopay/wallet"},
		{http.MethodGet, "/v1/cryptopay/settings"},
		{http.MethodPost, "/v1/cryptopay/enable"},
		{http.MethodPost, "/v1/cryptopay/withdraw"},
		{http.MethodPost, "/v1/cryptopay/recovery-phrase"},
	} {
		if rec := call(r.method, r.path, "master", `{}`); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s still answers: %d", r.method, r.path, rec.Code)
		}
	}
}
