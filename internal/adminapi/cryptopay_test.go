package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/admin"
	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/wallet"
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

func (fakeService) CryptoPaySettings(context.Context) (cryptopay.SettingsView, error) {
	return cryptopay.SettingsView{Account: -1}, nil
}

func (fakeService) SetCryptoPaySettings(_ context.Context, req admin.CryptoPaySettingsRequest) (admin.CommandResult, error) {
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPaySettings, Status: "completed"}, nil
}

func (fakeService) CryptoWallet(context.Context, bool) (wallet.View, error) {
	return wallet.View{Account: -1}, nil
}

func (fakeService) CryptoSweepPlan(_ context.Context, chain, to string) (wallet.PlanView, error) {
	return wallet.PlanView{Chain: chain, To: to}, nil
}

func (fakeService) WithdrawCrypto(_ context.Context, req admin.CryptoWithdrawRequest) (admin.CommandResult, error) {
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayWithdraw, Status: "completed"}, nil
}

type captureCryptoWalletService struct {
	fakeService
	settings admin.CryptoPaySettingsRequest
	withdraw admin.CryptoWithdrawRequest
	refresh  bool
}

func (s *captureCryptoWalletService) SetCryptoPaySettings(_ context.Context, req admin.CryptoPaySettingsRequest) (admin.CommandResult, error) {
	s.settings = req
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPaySettings, Status: "completed"}, nil
}

func (s *captureCryptoWalletService) WithdrawCrypto(_ context.Context, req admin.CryptoWithdrawRequest) (admin.CommandResult, error) {
	s.withdraw = req
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayWithdraw, Status: "completed"}, nil
}

func (s *captureCryptoWalletService) CryptoWallet(_ context.Context, refresh bool) (wallet.View, error) {
	s.refresh = refresh
	return wallet.View{Ready: true, Account: 0}, nil
}

func TestAdminAPICryptoWalletRoutes(t *testing.T) {
	svc := &captureCryptoWalletService{}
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
	settings := `{"command_id":"s-1","actor":"ops","reason":"new wallet","dry_run":true,"enabled":{"mode":"set","value":"true"},` +
		`"xpub":{"mode":"set","value":"xpub6Cabc"},"rpc_url":{"mode":"env"},"expected_version":3}`
	if rec := call(http.MethodPost, "/v1/cryptopay/settings/set", "scoped-premium", settings); rec.Code != http.StatusOK {
		t.Fatalf("settings status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !svc.settings.DryRun || svc.settings.Enabled.Value != "true" || svc.settings.XPub.Mode != "set" || svc.settings.RPCURL.Mode != "env" ||
		svc.settings.ExpectedVersion != 3 || svc.settings.Reason != "new wallet" {
		t.Fatalf("decoded settings = %+v", svc.settings)
	}
	withdraw := `{"command_id":"w-1","actor":"ops","reason":"weekly sweep","chain":"sepolia","to":"0x000000000000000000000000000000000000dEaD",` +
		`"transactions":[{"index":3,"raw":"0xf86c"}]}`
	if rec := call(http.MethodPost, "/v1/cryptopay/withdraw", "master", withdraw); rec.Code != http.StatusOK {
		t.Fatalf("withdraw status=%d body=%s", rec.Code, rec.Body.String())
	}
	if svc.withdraw.Chain != "sepolia" || len(svc.withdraw.Transactions) != 1 || svc.withdraw.Transactions[0].Index != 3 {
		t.Fatalf("decoded withdraw = %+v", svc.withdraw)
	}
	if rec := call(http.MethodGet, "/v1/cryptopay/wallet?refresh=1", "scoped-premium", ""); rec.Code != http.StatusOK || !svc.refresh {
		t.Fatalf("wallet status=%d refresh=%v", rec.Code, svc.refresh)
	}
	if rec := call(http.MethodPost, "/v1/cryptopay/sweep/plan", "scoped-premium", `{"chain":"sepolia","to":"0xabc"}`); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"to":"0xabc"`) {
		t.Fatalf("plan status=%d body=%s", rec.Code, rec.Body.String())
	}
	// A seed phrase field is not part of any request: unknown fields are refused.
	if rec := call(http.MethodPost, "/v1/cryptopay/withdraw", "master", `{"command_id":"w-2","mnemonic":"x"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status=%d", rec.Code)
	}
	for _, path := range []string{"/v1/cryptopay/settings", "/v1/cryptopay/wallet"} {
		for _, token := range []string{"", "scoped-review"} {
			if rec := call(http.MethodGet, path, token, ""); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
				t.Fatalf("%s token %q: status=%d", path, token, rec.Code)
			}
		}
	}
}
