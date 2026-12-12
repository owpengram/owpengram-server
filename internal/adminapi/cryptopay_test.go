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
