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

func (fakeService) WithdrawCrypto(_ context.Context, req admin.CryptoWithdrawRequest) (admin.CommandResult, error) {
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayWithdraw, Status: "completed"}, nil
}

func (fakeService) EnableCryptoPay(_ context.Context, req admin.CryptoPayEnableRequest) (admin.CommandResult, error) {
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayEnable, Status: "completed"}, nil
}

func (fakeService) RevealRecoveryPhrase(_ context.Context, meta admin.CommandMeta) (admin.CommandResult, string, error) {
	return admin.CommandResult{CommandID: meta.CommandID, Action: admin.ActionCryptoPayRevealPhrase, Status: "completed"}, "", nil
}

type captureCryptoWalletService struct {
	fakeService
	settings admin.CryptoPaySettingsRequest
	withdraw admin.CryptoWithdrawRequest
	enable   admin.CryptoPayEnableRequest
	reveal   admin.CommandMeta
	refresh  bool
}

func (s *captureCryptoWalletService) EnableCryptoPay(_ context.Context, req admin.CryptoPayEnableRequest) (admin.CommandResult, error) {
	s.enable = req
	return admin.CommandResult{CommandID: req.CommandID, Action: admin.ActionCryptoPayEnable, Status: "completed"}, nil
}

func (s *captureCryptoWalletService) RevealRecoveryPhrase(_ context.Context, meta admin.CommandMeta) (admin.CommandResult, string, error) {
	s.reveal = meta
	phrase := ""
	if !meta.DryRun {
		phrase = "word word word"
	}
	return admin.CommandResult{CommandID: meta.CommandID, Action: admin.ActionCryptoPayRevealPhrase, Status: "completed", DryRun: meta.DryRun}, phrase, nil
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
	settings := `{"command_id":"s-1","actor":"ops","reason":"new prices","dry_run":true,"enabled":{"mode":"set","value":"true"},` +
		`"rpc_url":{"mode":"default"},"packages":{"mode":"set","value":"100:1"},"tokens":{"mode":"set","value":"sepolia:USDC:0x1c7D4B196Cb0C7B01d743Fbc6116a902379C7238:6"},` +
		`"explorer_url":{"mode":"keep"},"invoice_ttl":{"mode":"set","value":"30m"},"poll_interval":{"mode":"default"},"late_window":{"mode":"set","value":"24h"},` +
		`"auto_sweep_to":{"mode":"keep"},"expected_version":3}`
	if rec := call(http.MethodPost, "/v1/cryptopay/settings/set", "scoped-premium", settings); rec.Code != http.StatusOK {
		t.Fatalf("settings status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !svc.settings.DryRun || svc.settings.Enabled.Value != "true" || svc.settings.RPCURL.Mode != "default" ||
		svc.settings.ExpectedVersion != 3 || svc.settings.Reason != "new prices" || svc.settings.Packages.Value != "100:1" ||
		svc.settings.Tokens.Mode != "set" || svc.settings.InvoiceTTL.Value != "30m" || svc.settings.PollInterval.Mode != "default" || svc.settings.LateWindow.Value != "24h" {
		t.Fatalf("decoded settings = %+v", svc.settings)
	}
	// The retired watch-only xpub is not a setting any more.
	retired := `{"command_id":"s-2","actor":"ops","reason":"x","dry_run":true,"xpub":{"mode":"set","value":"xpub6Cabc"},"expected_version":3}`
	if rec := call(http.MethodPost, "/v1/cryptopay/settings/set", "scoped-premium", retired); rec.Code == http.StatusOK {
		t.Fatalf("xpub accepted: status=%d body=%s", rec.Code, rec.Body.String())
	}
	withdraw := `{"command_id":"w-1","actor":"ops","reason":"weekly sweep","chain":"sepolia","to":"0x000000000000000000000000000000000000dEaD"}`
	if rec := call(http.MethodPost, "/v1/cryptopay/withdraw", "master", withdraw); rec.Code != http.StatusOK {
		t.Fatalf("withdraw status=%d body=%s", rec.Code, rec.Body.String())
	}
	if svc.withdraw.Chain != "sepolia" || svc.withdraw.To != "0x000000000000000000000000000000000000dEaD" || svc.withdraw.Reason != "weekly sweep" {
		t.Fatalf("decoded withdraw = %+v", svc.withdraw)
	}
	if rec := call(http.MethodPost, "/v1/cryptopay/enable", "scoped-premium", `{"command_id":"e-1","actor":"ops","reason":"go","dry_run":true,"expected_version":2}`); rec.Code != http.StatusOK ||
		svc.enable.ExpectedVersion != 2 || !svc.enable.DryRun {
		t.Fatalf("enable status=%d req=%+v", rec.Code, svc.enable)
	}
	rec := call(http.MethodPost, "/v1/cryptopay/recovery-phrase", "master", `{"command_id":"r-1","actor":"ops","reason":"backup","dry_run":true}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"recovery_phrase":`) || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("reveal dry run status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/v1/cryptopay/recovery-phrase", "master", `{"command_id":"r-2","actor":"ops","reason":"backup"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"recovery_phrase":"word word word"`) {
		t.Fatalf("reveal status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodGet, "/v1/cryptopay/wallet?refresh=1", "scoped-premium", ""); rec.Code != http.StatusOK || !svc.refresh {
		t.Fatalf("wallet status=%d refresh=%v", rec.Code, svc.refresh)
	}
	// Browser-signed sweeps are gone.
	if rec := call(http.MethodPost, "/v1/cryptopay/sweep/plan", "scoped-premium", `{"chain":"sepolia","to":"0xabc"}`); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("sweep plan route still answers: %d", rec.Code)
	}
	// A seed phrase field is not part of any request: unknown fields are refused.
	if rec := call(http.MethodPost, "/v1/cryptopay/withdraw", "master", `{"command_id":"w-2","mnemonic":"x"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status=%d", rec.Code)
	}
	if rec := call(http.MethodPost, "/v1/cryptopay/recovery-phrase", "scoped-review", `{"command_id":"r-3","actor":"ops","reason":"x"}`); rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
		t.Fatalf("reveal with another permission: %d", rec.Code)
	}
	for _, path := range []string{"/v1/cryptopay/settings", "/v1/cryptopay/wallet"} {
		for _, token := range []string{"", "scoped-review"} {
			if rec := call(http.MethodGet, path, token, ""); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
				t.Fatalf("%s token %q: status=%d", path, token, rec.Code)
			}
		}
	}
}
