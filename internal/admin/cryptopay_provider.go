package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/nowpayments"
	"telesrv/internal/domain"
)

// Crypto payments through NOWPayments (app/cryptopay provider.go): on/off,
// the credentials and settings, and the operator's tools for a payment
// whose notification never arrived. The API key and the
// IPN secret never reach the audit row or a command result: the audit row
// holds the change with them masked.
const (
	// ActionCryptoPayProvider changes the NOWPayments settings (on/off, API
	// key / IPN secret, sandbox, fees, payout currency).
	ActionCryptoPayProvider = "cryptopay.set_provider"
	// ActionCryptoPayProviderReconcile reads a NOWPayments payment by id
	// and settles its invoice (a missed IPN).
	ActionCryptoPayProviderReconcile = "cryptopay.provider_reconcile"
	// ActionCryptoPaySandboxPay pays a NOWPayments sandbox invoice with a
	// simulated buyer.
	ActionCryptoPaySandboxPay = "cryptopay.sandbox_pay"
	// ActionCryptoPayProviderExtra decides an extra NOWPayments payment on
	// an already settled invoice: credit its Stars once more, or resolve.
	ActionCryptoPayProviderExtra = "cryptopay.provider_extra"
)

// CryptoProviderService is the provider side of the receiver
// (*cryptopay.Service).
type CryptoProviderService interface {
	ProviderView(ctx context.Context) (cryptopay.ProviderView, error)
	CheckProviderSettings(ctx context.Context, ch cryptopay.ProviderChange) (cryptopay.ProviderCheck, error)
	ApplyProviderSettings(ctx context.Context, ch cryptopay.ProviderChange, actor string) (cryptopay.ProviderCheck, error)
	TestProviderConnection(ctx context.Context, apiKey string, sandbox *bool) (cryptopay.ProviderTestResult, error)
	ReconcileProviderPayment(ctx context.Context, invoiceID int64, paymentID string, dryRun bool) (domain.CryptoInvoice, nowpayments.Payment, error)
	SimulateSandboxPayment(ctx context.Context, invoiceID int64, testCase, payCurrency string) (domain.CryptoInvoice, nowpayments.Payment, error)
	ProviderPayments(ctx context.Context, invoiceID int64) ([]domain.CryptoProviderPayment, error)
	SettleExtraProviderPayment(ctx context.Context, invoiceID int64, paymentID string, credit bool, actor, note string, dryRun bool) (domain.CryptoProviderPaymentSettleResult, error)
}

var _ CryptoProviderService = (*cryptopay.Service)(nil)

var errCryptoProviderUnavailable = errors.New("payment providers are not available on this server")

func (s *Service) cryptoProviderSvc() (CryptoProviderService, error) {
	if s == nil || s.cryptoPay == nil {
		return nil, errCryptoProviderUnavailable
	}
	if p, ok := s.cryptoPay.(CryptoProviderService); ok {
		return p, nil
	}
	return nil, errCryptoProviderUnavailable
}

// CryptoPayProvider is the provider section of the panel.
func (s *Service) CryptoPayProvider(ctx context.Context) (cryptopay.ProviderView, error) {
	p, err := s.cryptoProviderSvc()
	if err != nil {
		return cryptopay.ProviderView{}, err
	}
	return p.ProviderView(ctx)
}

// CryptoPayProviderRequest changes the provider settings.
type CryptoPayProviderRequest struct {
	CommandMeta
	cryptopay.ProviderChange
}

func providerDetails(c cryptopay.ProviderCheck) map[string]any {
	changed := c.Changed
	if changed == nil {
		changed = []string{}
	}
	warnings := c.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	provider := cryptopay.ProviderOff
	if c.Settings.ProviderEnabled(cryptopay.ProviderNowPayments) {
		provider = cryptopay.ProviderNowPayments
	}
	enabled := domain.CryptoProviderIDs(c.Settings.Provider)
	if enabled == nil {
		enabled = []string{}
	}
	out := map[string]any{"changed": changed, "warnings": warnings, "provider": provider, "enabled_providers": enabled,
		"sandbox": c.Settings.NowPaymentsSandbox, "fee_paid_by_user": !c.Settings.NowPaymentsMerchantPaysFee,
		"payout_currency": c.Settings.NowPaymentsPayoutCurrency, "version": c.Settings.Version}
	if c.Test != nil {
		out["test"] = *c.Test
	}
	return out
}

// SetCryptoPayProvider validates (dry run: also tests the connection) or
// saves and applies a provider change.
func (s *Service) SetCryptoPayProvider(ctx context.Context, req CryptoPayProviderRequest) (CommandResult, error) {
	p, err := s.cryptoProviderSvc()
	if err != nil {
		return CommandResult{}, err
	}
	audit := CryptoPayProviderRequest{CommandMeta: req.CommandMeta, ProviderChange: req.ProviderChange.Redacted()}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPayProvider, 0, domain.Peer{}, audit, func() (CommandResult, error) {
		if req.DryRun {
			check, err := p.CheckProviderSettings(ctx, req.ProviderChange)
			if err != nil {
				return CommandResult{}, err
			}
			return CommandResult{Message: "provider settings validated -- confirm to save and apply them now (no restart)", Details: providerDetails(check)}, nil
		}
		check, err := p.ApplyProviderSettings(ctx, req.ProviderChange, req.Actor)
		if err != nil {
			return CommandResult{}, err
		}
		return CommandResult{Message: "provider settings saved and applied", Details: providerDetails(check)}, nil
	})
}

// CryptoPayProviderTestRequest is "Test connection": APIKey "" = the
// stored key; Sandbox nil = the stored switch.
type CryptoPayProviderTestRequest struct {
	APIKey  string `json:"api_key,omitempty"`
	Sandbox *bool  `json:"sandbox,omitempty"`
}

// TestCryptoPayProvider calls the provider's status and an authenticated
// endpoint (it changes nothing, so it is not a command).
func (s *Service) TestCryptoPayProvider(ctx context.Context, req CryptoPayProviderTestRequest) (cryptopay.ProviderTestResult, error) {
	p, err := s.cryptoProviderSvc()
	if err != nil {
		return cryptopay.ProviderTestResult{}, err
	}
	return p.TestProviderConnection(ctx, req.APIKey, req.Sandbox)
}

// CryptoPayProviderPaymentRequest names a provider invoice and, for a
// reconcile, one of its payments (PaymentID "" = re-read every known one).
type CryptoPayProviderPaymentRequest struct {
	CommandMeta
	InvoiceID   int64  `json:"invoice_id"`
	PaymentID   string `json:"payment_id,omitempty"`
	Case        string `json:"case,omitempty"`
	PayCurrency string `json:"pay_currency,omitempty"`
}

func providerPaymentDetails(inv domain.CryptoInvoice, p nowpayments.Payment) map[string]any {
	d := cryptoInvoiceDetails(inv)
	d["provider"] = inv.Provider
	d["provider_invoice_id"] = inv.ProviderInvoiceID
	d["sandbox"] = inv.ProviderSandbox
	d["provider_status"] = inv.ProviderStatus
	if p.PaymentID != "" {
		d["payment_id"] = p.PaymentID.String()
		d["payment_status"] = p.PaymentStatus.String()
		d["pay_currency"] = p.PayCurrency.String()
		d["actually_paid"] = p.ActuallyPaid.String()
		d["price_amount"] = p.PriceAmount.String()
		d["price_currency"] = p.PriceCurrency.String()
		d["outcome_amount"] = p.OutcomeAmount.String()
		d["outcome_currency"] = p.OutcomeCurrency.String()
		d["order_id"] = p.OrderID.String()
	}
	return d
}

func (s *Service) providerInvoiceCommand(req CryptoPayProviderPaymentRequest) (CryptoProviderService, error) {
	if req.InvoiceID <= 0 {
		return nil, fmt.Errorf("invoice_id is required")
	}
	if strings.TrimSpace(req.Reason) == "" {
		return nil, fmt.Errorf("reason is required")
	}
	return s.cryptoProviderSvc()
}

// ReconcileCryptoPayProvider reads a NOWPayments payment (by its id from
// the NOWPayments dashboard, or every known payment of the invoice) and
// settles the invoice: it credits the Stars exactly once when the payment is
// finished for the invoice's price. The dry run only reads.
func (s *Service) ReconcileCryptoPayProvider(ctx context.Context, req CryptoPayProviderPaymentRequest) (CommandResult, error) {
	p, err := s.providerInvoiceCommand(req)
	if err != nil {
		return CommandResult{}, err
	}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPayProviderReconcile, 0, domain.Peer{}, req, func() (CommandResult, error) {
		inv, pay, err := p.ReconcileProviderPayment(ctx, req.InvoiceID, req.PaymentID, req.DryRun)
		if err != nil {
			return CommandResult{}, err
		}
		details := providerPaymentDetails(inv, pay)
		if req.DryRun {
			msg := "payment read -- confirm to record it and settle the invoice"
			if req.PaymentID == "" {
				msg = "confirm to re-read every known NOWPayments payment of the invoice"
			}
			return CommandResult{Message: msg, Details: details}, nil
		}
		return CommandResult{Message: "invoice is now " + string(inv.Status), Details: details}, nil
	})
}

// SandboxPayCryptoPayProvider makes the NOWPayments sandbox pay a sandbox
// invoice (case success / partially_paid / failed / common).
func (s *Service) SandboxPayCryptoPayProvider(ctx context.Context, req CryptoPayProviderPaymentRequest) (CommandResult, error) {
	p, err := s.providerInvoiceCommand(req)
	if err != nil {
		return CommandResult{}, err
	}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPaySandboxPay, 0, domain.Peer{}, req, func() (CommandResult, error) {
		if req.DryRun {
			return CommandResult{Message: "confirm to have the NOWPayments sandbox pay invoice #" + fmt.Sprint(req.InvoiceID) +
				" (case " + firstNonEmpty(req.Case, "success") + ")"}, nil
		}
		inv, pay, err := p.SimulateSandboxPayment(ctx, req.InvoiceID, req.Case, req.PayCurrency)
		if err != nil {
			return CommandResult{}, err
		}
		return CommandResult{Message: "sandbox payment created; NOWPayments now runs it through its statuses (IPN + polling)",
			Details: providerPaymentDetails(inv, pay)}, nil
	})
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// CryptoPayProviderExtraRequest decides an extra payment: Action "credit"
// (the invoice's Stars once more, exactly once for that payment) or
// "resolve" (handled without Stars, e.g. refunded by hand).
type CryptoPayProviderExtraRequest struct {
	CommandMeta
	InvoiceID int64  `json:"invoice_id"`
	PaymentID string `json:"payment_id"`
	Action    string `json:"action"`
}

// SettleCryptoPayProviderExtra runs CryptoPayProviderExtraRequest.
func (s *Service) SettleCryptoPayProviderExtra(ctx context.Context, req CryptoPayProviderExtraRequest) (CommandResult, error) {
	p, err := s.cryptoProviderSvc()
	if err != nil {
		return CommandResult{}, err
	}
	if req.InvoiceID <= 0 || strings.TrimSpace(req.PaymentID) == "" {
		return CommandResult{}, fmt.Errorf("invoice_id and payment_id are required")
	}
	var credit bool
	switch req.Action {
	case "credit":
		credit = true
	case "resolve":
	default:
		return CommandResult{}, fmt.Errorf("action must be credit or resolve")
	}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPayProviderExtra, 0, domain.Peer{}, req, func() (CommandResult, error) {
		res, err := p.SettleExtraProviderPayment(ctx, req.InvoiceID, req.PaymentID, credit, req.Actor, strings.TrimSpace(req.Reason), req.DryRun)
		if err != nil {
			return CommandResult{}, err
		}
		d := cryptoInvoiceDetails(res.Invoice)
		d["payment_id"] = res.Payment.PaymentID
		d["payment_status"] = res.Payment.Status
		d["pay_currency"] = res.Payment.PayCurrency
		d["actually_paid"] = res.Payment.ActuallyPaid
		d["resolution"] = res.Payment.Resolution
		d["payment_stars_credited"] = res.Payment.StarsCredited
		switch {
		case req.DryRun && res.Payment.Resolution == "":
			msg := fmt.Sprintf("confirm to mark payment %s handled without Stars", res.Payment.PaymentID)
			if credit {
				msg = fmt.Sprintf("confirm to credit %d Stars once more for payment %s", res.Invoice.Stars, res.Payment.PaymentID)
			}
			return CommandResult{Message: msg, Details: d}, nil
		case !res.Settled:
			return CommandResult{Message: "payment " + res.Payment.PaymentID + " was already decided: " + res.Payment.Resolution, Details: d}, nil
		case res.Credited:
			return CommandResult{Message: fmt.Sprintf("%d Stars credited for payment %s", res.Payment.StarsCredited, res.Payment.PaymentID), Details: d}, nil
		}
		return CommandResult{Message: "payment " + res.Payment.PaymentID + " marked resolved", Details: d}, nil
	})
}
