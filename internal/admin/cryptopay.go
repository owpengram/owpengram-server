package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"telesrv/internal/domain"
)

// Crypto payment receiver (app/cryptopay) manual actions. Reading the
// invoice list is the admin UI's own direct DB read; only these writes go
// through the command log.
const (
	// ActionCryptoPayCredit credits an invoice's Stars by hand: a payment the
	// watcher could not settle (underpaid, expired, paid on another chain,
	// stuck RPC). Idempotent: an invoice is credited at most once.
	ActionCryptoPayCredit = "cryptopay.credit"
	// ActionCryptoPayResolve marks an invoice handled without crediting
	// Stars (an overpayment refunded out of band, a duplicate).
	ActionCryptoPayResolve = "cryptopay.resolve"
)

// CryptoPayService is the operator-facing slice of crypto payments
// (app/cryptopay.Service satisfies it as-is). Credit and resolve work while
// crypto payments are off too (e.g. an invoice of the removed server
// wallet).
type CryptoPayService interface {
	Invoice(ctx context.Context, id int64) (domain.CryptoInvoice, bool, error)
	AdminCredit(ctx context.Context, id int64, actor, note string) (domain.CryptoCreditResult, error)
	AdminResolve(ctx context.Context, id int64, actor, note string) (domain.CryptoInvoice, error)
}

// CryptoPayInvoiceRequest names one invoice. Reason is required: it is the
// note stored on the invoice and in the audit log.
type CryptoPayInvoiceRequest struct {
	CommandMeta
	InvoiceID int64 `json:"invoice_id"`
}

func (s *Service) cryptoPayInvoiceCommand(ctx context.Context, req CryptoPayInvoiceRequest) (domain.CryptoInvoice, error) {
	if req.InvoiceID <= 0 {
		return domain.CryptoInvoice{}, fmt.Errorf("invoice_id is required")
	}
	if strings.TrimSpace(req.Reason) == "" {
		return domain.CryptoInvoice{}, fmt.Errorf("reason is required")
	}
	if s == nil || s.cryptoPay == nil {
		return domain.CryptoInvoice{}, fmt.Errorf("crypto payments are not available on this server")
	}
	inv, found, err := s.cryptoPay.Invoice(ctx, req.InvoiceID)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	if !found {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	return inv, nil
}

func cryptoInvoiceDetails(inv domain.CryptoInvoice) map[string]any {
	return map[string]any{
		"invoice_id": inv.ID, "user_id": inv.UserID, "status": string(inv.Status), "stars": inv.Stars,
		"chain": inv.Chain, "asset": inv.Asset, "amount_raw": inv.AmountRaw, "received_raw": inv.ReceivedRaw,
		"surplus_raw": inv.SurplusRaw,
	}
}

// CreditCryptoInvoice credits the invoice's Stars to its owner through the
// Stars ledger (reason crypto_purchase), exactly once.
func (s *Service) CreditCryptoInvoice(ctx context.Context, req CryptoPayInvoiceRequest) (CommandResult, error) {
	inv, err := s.cryptoPayInvoiceCommand(ctx, req)
	if err != nil {
		return CommandResult{}, err
	}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPayCredit, inv.UserID, domain.Peer{}, req, func() (CommandResult, error) {
		if req.DryRun {
			return CommandResult{Message: "dry-run completed", Details: cryptoInvoiceDetails(inv)}, nil
		}
		res, err := s.cryptoPay.AdminCredit(ctx, inv.ID, req.Actor, strings.TrimSpace(req.Reason))
		if errors.Is(err, domain.ErrCryptoInvoiceOwnerGone) {
			return CommandResult{}, fmt.Errorf("the invoice's account was deleted; resolve it instead")
		}
		if err != nil {
			return CommandResult{}, err
		}
		details := cryptoInvoiceDetails(res.Invoice)
		if !res.Credited {
			return CommandResult{Message: "invoice was already credited", Details: details}, nil
		}
		details["balance"] = res.Balance.Balance
		return CommandResult{Message: "stars credited", Details: details}, nil
	})
}

// ResolveCryptoInvoice marks the invoice handled (status credited) without
// crediting Stars, settling any recorded surplus.
func (s *Service) ResolveCryptoInvoice(ctx context.Context, req CryptoPayInvoiceRequest) (CommandResult, error) {
	inv, err := s.cryptoPayInvoiceCommand(ctx, req)
	if err != nil {
		return CommandResult{}, err
	}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPayResolve, inv.UserID, domain.Peer{}, req, func() (CommandResult, error) {
		if req.DryRun {
			return CommandResult{Message: "dry-run completed", Details: cryptoInvoiceDetails(inv)}, nil
		}
		updated, err := s.cryptoPay.AdminResolve(ctx, inv.ID, req.Actor, strings.TrimSpace(req.Reason))
		if err != nil {
			return CommandResult{}, err
		}
		return CommandResult{Message: "invoice resolved", Details: cryptoInvoiceDetails(updated)}, nil
	})
}
