package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/wallet"
	"telesrv/internal/domain"
)

// The admin wallet (app/cryptopay/wallet): runtime settings of the crypto
// payment receiver, and withdrawals of browser-signed sweeps. Both are
// commands with reason, dry run and an admin_commands audit row. The server
// side only ever sees public material -- an xpub, unsigned plans, signed
// transactions -- never a seed or private key.
const (
	// ActionCryptoPaySettings changes the receiver's runtime settings
	// (enabled, xpub, chains, RPC URL, confirmations) and applies them
	// in-process.
	ActionCryptoPaySettings = "cryptopay.set_settings"
	// ActionCryptoPayWithdraw broadcasts a sweep the operator signed in the
	// browser, after checking every transaction goes to the destination.
	ActionCryptoPayWithdraw = "cryptopay.withdraw"
)

// CryptoWalletService is the admin wallet (wallet.Service satisfies it).
type CryptoWalletService interface {
	SettingsView(ctx context.Context) (cryptopay.SettingsView, error)
	CheckSettings(ctx context.Context, ch cryptopay.SettingsChange) (cryptopay.SettingsCheck, error)
	ApplySettings(ctx context.Context, ch cryptopay.SettingsChange, actor string) (cryptopay.SettingsCheck, error)
	View(ctx context.Context, refresh bool) (wallet.View, error)
	Plan(ctx context.Context, chain, to string) (wallet.PlanView, error)
	CheckWithdraw(ctx context.Context, req wallet.WithdrawRequest) (wallet.WithdrawResult, error)
	Withdraw(ctx context.Context, req wallet.WithdrawRequest) (wallet.WithdrawResult, error)
}

var errCryptoWalletUnavailable = errors.New("the crypto wallet is not available on this server")

func (s *Service) walletSvc() (CryptoWalletService, error) {
	if s == nil || s.cryptoWallet == nil {
		return nil, errCryptoWalletUnavailable
	}
	return s.cryptoWallet, nil
}

// CryptoPaySettings is the receiver's settings for the panel.
func (s *Service) CryptoPaySettings(ctx context.Context) (cryptopay.SettingsView, error) {
	w, err := s.walletSvc()
	if err != nil {
		return cryptopay.SettingsView{}, err
	}
	return w.SettingsView(ctx)
}

// CryptoWallet is the wallet page (balances, pending payments).
func (s *Service) CryptoWallet(ctx context.Context, refresh bool) (wallet.View, error) {
	w, err := s.walletSvc()
	if err != nil {
		return wallet.View{}, err
	}
	return w.View(ctx, refresh)
}

// CryptoSweepPlan builds the unsigned sweep for the browser to sign.
func (s *Service) CryptoSweepPlan(ctx context.Context, chain, to string) (wallet.PlanView, error) {
	w, err := s.walletSvc()
	if err != nil {
		return wallet.PlanView{}, err
	}
	return w.Plan(ctx, chain, to)
}

// CryptoPaySettingsRequest changes the receiver's settings.
type CryptoPaySettingsRequest struct {
	CommandMeta
	cryptopay.SettingsChange
}

func settingsDetails(c cryptopay.SettingsCheck) map[string]any {
	chains := make([]string, 0, len(c.Settings.Chains))
	for _, ch := range c.Settings.Chains {
		chains = append(chains, ch.Key)
	}
	changed := c.Changed
	if changed == nil {
		changed = []string{}
	}
	warnings := c.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	return map[string]any{
		"changed": changed, "warnings": warnings, "enabled": c.Settings.Enabled, "chains": chains,
		"key_id": c.KeyID, "key_changed": c.KeyChanged, "version": c.Override.Version,
	}
}

// SetCryptoPaySettings validates (dry run) or saves and applies a settings
// change. The audit row holds the change with the RPC URL masked.
func (s *Service) SetCryptoPaySettings(ctx context.Context, req CryptoPaySettingsRequest) (CommandResult, error) {
	w, err := s.walletSvc()
	if err != nil {
		return CommandResult{}, err
	}
	audit := CryptoPaySettingsRequest{CommandMeta: req.CommandMeta, SettingsChange: req.SettingsChange.Redacted()}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPaySettings, 0, domain.Peer{}, audit, func() (CommandResult, error) {
		if req.DryRun {
			check, err := w.CheckSettings(ctx, req.SettingsChange)
			if err != nil {
				return CommandResult{}, err
			}
			return CommandResult{Message: "settings validated -- confirm to save and apply them now (no restart)", Details: settingsDetails(check)}, nil
		}
		check, err := w.ApplySettings(ctx, req.SettingsChange, req.Actor)
		if err != nil {
			return CommandResult{}, err
		}
		return CommandResult{Message: "settings saved and applied", Details: settingsDetails(check)}, nil
	})
}

// CryptoWithdrawRequest broadcasts a browser-signed sweep.
type CryptoWithdrawRequest struct {
	CommandMeta
	wallet.WithdrawRequest
}

func withdrawDetails(r wallet.WithdrawResult) map[string]any {
	txs := make([]map[string]any, 0, len(r.Transactions))
	hashes := make([]string, 0, len(r.Transactions))
	for _, t := range r.Transactions {
		row := map[string]any{"index": t.Index, "from": t.From, "kind": t.Kind, "symbol": t.Symbol, "amount": t.Amount, "nonce": t.Nonce, "hash": t.Hash, "sent": t.Sent}
		if t.Error != "" {
			row["error"] = t.Error
		}
		txs = append(txs, row)
		hashes = append(hashes, t.Hash)
	}
	return map[string]any{
		"chain": r.Chain, "network_id": r.NetworkID, "testnet": r.Testnet, "destination": r.To,
		"amounts": wallet.SortedSymbols(r.Totals), "fee_total": r.FeeTotal, "transactions": txs, "tx_hashes": hashes,
		"sent": r.Sent, "failed": r.Failed,
	}
}

// WithdrawCrypto checks (dry run) or broadcasts a signed sweep. Every
// transaction must be signed by a deposit address of the configured xpub and
// move coins only to the destination; the audit row records destination,
// amounts, hashes, actor and reason.
func (s *Service) WithdrawCrypto(ctx context.Context, req CryptoWithdrawRequest) (CommandResult, error) {
	w, err := s.walletSvc()
	if err != nil {
		return CommandResult{}, err
	}
	if strings.TrimSpace(req.To) == "" || len(req.Transactions) == 0 {
		return CommandResult{}, errors.New("destination and signed transactions are required")
	}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPayWithdraw, 0, domain.Peer{}, req, func() (CommandResult, error) {
		if req.DryRun {
			res, err := w.CheckWithdraw(ctx, req.WithdrawRequest)
			if err != nil {
				return CommandResult{}, err
			}
			msg := fmt.Sprintf("%d signed transaction(s) checked -- confirm to broadcast", len(res.Transactions))
			if res.Testnet {
				msg += " (TESTNET)"
			}
			return CommandResult{Message: msg, Details: withdrawDetails(res)}, nil
		}
		res, err := w.Withdraw(ctx, req.WithdrawRequest)
		if err != nil {
			return CommandResult{}, err
		}
		details := withdrawDetails(res)
		if res.Sent == 0 {
			return CommandResult{Details: details}, fmt.Errorf("no transaction was accepted by the node (%d failed)", res.Failed)
		}
		msg := fmt.Sprintf("%d transaction(s) broadcast", res.Sent)
		if res.Failed > 0 {
			msg += fmt.Sprintf(", %d failed -- see details, then plan again", res.Failed)
		}
		return CommandResult{Message: msg, Details: details}, nil
	})
}
