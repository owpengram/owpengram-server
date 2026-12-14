package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/admin"
	"telesrv/internal/app/cryptopay"
)

func (fakeService) CryptoPayProvider(context.Context) (cryptopay.ProviderView, error) {
	return cryptopay.ProviderView{Provider: cryptopay.ProviderHotWallet}, nil
}

func (fakeService) SetCryptoPayProvider(_ context.Context, req admin.CryptoPayProviderRequest) (admin.CommandResult, error) {
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayProvider, Status: "completed"}, nil
}

func (fakeService) TestCryptoPayProvider(context.Context, admin.CryptoPayProviderTestRequest) (cryptopay.ProviderTestResult, error) {
	return cryptopay.ProviderTestResult{StatusOK: true}, nil
}

func (fakeService) ReconcileCryptoPayProvider(_ context.Context, req admin.CryptoPayProviderPaymentRequest) (admin.CommandResult, error) {
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayProviderReconcile, Status: "completed"}, nil
}

func (fakeService) SandboxPayCryptoPayProvider(_ context.Context, req admin.CryptoPayProviderPaymentRequest) (admin.CommandResult, error) {
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPaySandboxPay, Status: "completed"}, nil
}

type captureCryptoProviderService struct {
	fakeService
	set       admin.CryptoPayProviderRequest
	reconcile admin.CryptoPayProviderPaymentRequest
}

func (s *captureCryptoProviderService) SetCryptoPayProvider(_ context.Context, req admin.CryptoPayProviderRequest) (admin.CommandResult, error) {
	s.set = req
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayProvider, Status: "completed"}, nil
}

func (s *captureCryptoProviderService) ReconcileCryptoPayProvider(_ context.Context, req admin.CryptoPayProviderPaymentRequest) (admin.CommandResult, error) {
	s.reconcile = req
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayProviderReconcile, Status: "completed"}, nil
}

func TestAdminAPICryptoPayProviderRoutes(t *testing.T) {
	svc := &captureCryptoProviderService{}
	srv := &Server{
		token: "master",
		scoped: []ScopedToken{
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
	if rec := call(http.MethodGet, "/v1/cryptopay/provider", "master", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"provider":"hotwallet"`) || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("view status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := `{"command_id":"p-1","actor":"ops","reason":"switch","dry_run":false,"provider":"nowpayments","api_key":"k-placeholder","ipn_secret":"s-placeholder","sandbox":true,"expected_version":3}`
	if rec := call(http.MethodPost, "/v1/cryptopay/provider/set", "master", body); rec.Code != http.StatusOK {
		t.Fatalf("set status=%d body=%s", rec.Code, rec.Body.String())
	}
	if svc.set.Provider != "nowpayments" || svc.set.APIKey != "k-placeholder" || svc.set.IPNSecret != "s-placeholder" ||
		svc.set.Sandbox == nil || !*svc.set.Sandbox || svc.set.ExpectedVersion != 3 || svc.set.Actor != "ops" {
		t.Fatalf("decoded set = %+v", svc.set)
	}
	body = `{"command_id":"r-1","actor":"ops","reason":"missed ipn","invoice_id":9,"payment_id":"5524759814"}`
	if rec := call(http.MethodPost, "/v1/cryptopay/provider/reconcile", "master", body); rec.Code != http.StatusOK ||
		svc.reconcile.InvoiceID != 9 || svc.reconcile.PaymentID != "5524759814" {
		t.Fatalf("reconcile status=%d body=%s req=%+v", rec.Code, rec.Body.String(), svc.reconcile)
	}
	if rec := call(http.MethodPost, "/v1/cryptopay/provider/test", "master", `{"sandbox":true}`); rec.Code != http.StatusOK {
		t.Fatalf("test status=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/v1/cryptopay/provider/set", "/v1/cryptopay/provider/test", "/v1/cryptopay/provider/sandbox-pay"} {
		if rec := call(http.MethodPost, path, "scoped-review", `{}`); rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s with an unrelated scope: status=%d", path, rec.Code)
		}
	}
}

func (fakeService) SettleCryptoPayProviderExtra(_ context.Context, req admin.CryptoPayProviderExtraRequest) (admin.CommandResult, error) {
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayProviderExtra, Status: "completed"}, nil
}

func TestAdminAPICryptoPayProviderExtraRoute(t *testing.T) {
	srv := &Server{token: "master", svc: fakeService{}}
	req := httptest.NewRequest(http.MethodPost, "/v1/cryptopay/provider/extra",
		strings.NewReader(`{"command_id":"x-1","actor":"ops","reason":"paid twice","invoice_id":14,"payment_id":"5895343201","action":"credit"}`))
	req.Header.Set("Authorization", "Bearer master")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), admin.ActionCryptoPayProviderExtra) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
