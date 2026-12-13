package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/hotwallet"
	"telesrv/internal/app/cryptopay/wallet"
	"telesrv/internal/domain"
)

// The admin wallet (app/cryptopay/wallet): "Enable crypto payments" (the
// server creates its own wallet), the receiver's runtime settings,
// withdrawals from the server wallet, and showing its recovery phrase. All
// are commands with reason, dry run and an admin_commands audit row. The
// recovery phrase never goes into the audit row or the stored command
// result: it is handed back once, to the caller of the confirmed command.
const (
	// ActionCryptoPaySettings changes the receiver's runtime settings
	// (enabled, chains, RPC URL, confirmations, packages, rates,
	// auto-sweep) and applies them in-process.
	ActionCryptoPaySettings = "cryptopay.set_settings"
	// ActionCryptoPayEnable creates the server wallet (once) and turns
	// crypto payments on.
	ActionCryptoPayEnable = "cryptopay.enable"
	// ActionCryptoPayWithdraw moves the server wallet's funds on one chain
	// to a destination (signed and broadcast by the server).
	ActionCryptoPayWithdraw = "cryptopay.withdraw"
	// ActionCryptoPayRevealPhrase shows the server wallet's recovery phrase.
	ActionCryptoPayRevealPhrase = "cryptopay.reveal_recovery_phrase"
)

// CryptoWalletService is the admin wallet (wallet.Service satisfies it).
type CryptoWalletService interface {
	SettingsView(ctx context.Context) (cryptopay.SettingsView, error)
	CheckSettings(ctx context.Context, ch cryptopay.SettingsChange) (cryptopay.SettingsCheck, error)
	ApplySettings(ctx context.Context, ch cryptopay.SettingsChange, actor string) (cryptopay.SettingsCheck, error)
	View(ctx context.Context, refresh bool) (wallet.View, error)
	Enable(ctx context.Context, expectedVersion int64, actor string, dryRun bool) (cryptopay.SettingsCheck, error)
	HotWithdraw(ctx context.Context, req wallet.HotWithdrawRequest, actor, kind string, dryRun bool) (wallet.WithdrawResult, error)
	ServerWalletInfo(ctx context.Context) (hotwallet.Info, error)
	RecoveryPhrase(ctx context.Context) (string, error)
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

// CryptoPayEnableRequest is "Enable crypto payments".
type CryptoPayEnableRequest struct {
	CommandMeta
	// ExpectedVersion is the settings version the panel showed.
	ExpectedVersion int64 `json:"expected_version"`
}

// EnableCryptoPay creates the server wallet (once; its key is written to
// .env when it is not configured) and turns crypto payments on. The dry run
// checks everything with a throw-away wallet and creates nothing.
func (s *Service) EnableCryptoPay(ctx context.Context, req CryptoPayEnableRequest) (CommandResult, error) {
	w, err := s.walletSvc()
	if err != nil {
		return CommandResult{}, err
	}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPayEnable, 0, domain.Peer{}, req, func() (CommandResult, error) {
		check, err := w.Enable(ctx, req.ExpectedVersion, req.Actor, req.DryRun)
		if err != nil {
			return CommandResult{}, err
		}
		if req.DryRun {
			msg := "ready -- confirm to turn crypto payments on"
			if info, ierr := w.ServerWalletInfo(ctx); ierr == nil && !info.Exists {
				msg = "ready -- confirm to create the server wallet and turn crypto payments on"
			}
			return CommandResult{Message: msg, Details: settingsDetails(check)}, nil
		}
		details := settingsDetails(check)
		if info, ierr := w.ServerWalletInfo(ctx); ierr == nil {
			details["server_wallet_key_id"] = info.KeyID
		}
		msg := "crypto payments are on"
		if check.Settings.Testnet() {
			msg += " (TESTNET)"
		}
		return CommandResult{Message: msg, Details: details}, nil
	})
}

// CryptoWithdrawRequest moves the server wallet's funds on one chain.
type CryptoWithdrawRequest struct {
	CommandMeta
	wallet.HotWithdrawRequest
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

// WithdrawCrypto plans, signs and checks (dry run: nothing is sent) or also
// broadcasts a withdrawal of everything on the server wallet's deposit
// addresses of one chain to the destination. The audit row records
// destination, amounts, hashes, actor and reason.
func (s *Service) WithdrawCrypto(ctx context.Context, req CryptoWithdrawRequest) (CommandResult, error) {
	w, err := s.walletSvc()
	if err != nil {
		return CommandResult{}, err
	}
	req.To = strings.TrimSpace(req.To)
	req.Chain = strings.TrimSpace(req.Chain)
	if req.To == "" {
		return CommandResult{}, errors.New("the destination address is required")
	}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPayWithdraw, 0, domain.Peer{}, req, func() (CommandResult, error) {
		res, err := w.HotWithdraw(ctx, req.HotWithdrawRequest, req.Actor, wallet.SweepManual, req.DryRun)
		if err != nil {
			return CommandResult{}, err
		}
		details := withdrawDetails(res)
		if req.DryRun {
			msg := fmt.Sprintf("%s to %s in %d transaction(s), network fee %s -- confirm to send",
				strings.Join(wallet.SortedSymbols(res.Totals), " + "), res.To, len(res.Transactions), res.FeeTotal)
			if res.Testnet {
				msg += " (TESTNET)"
			}
			return CommandResult{Message: msg, Details: details}, nil
		}
		if res.Sent == 0 {
			return CommandResult{Details: details}, fmt.Errorf("no transaction was accepted by the node (%d failed)", res.Failed)
		}
		msg := fmt.Sprintf("%d transaction(s) sent", res.Sent)
		if res.Failed > 0 {
			msg += fmt.Sprintf(", %d failed -- see details, then try again", res.Failed)
		}
		return CommandResult{Message: msg, Details: details}, nil
	})
}

// RevealRecoveryPhrase is the audited "Show recovery phrase". The dry run
// checks the wallet can be opened. A confirmed, newly run command returns
// the phrase as its second value -- never stored in the command result or
// the audit row; replaying a command id returns the stored result and "".
func (s *Service) RevealRecoveryPhrase(ctx context.Context, meta CommandMeta) (CommandResult, string, error) {
	w, err := s.walletSvc()
	if err != nil {
		return CommandResult{}, "", err
	}
	phrase := ""
	res, err := s.runCommand(ctx, meta, ActionCryptoPayRevealPhrase, 0, domain.Peer{}, meta, func() (CommandResult, error) {
		info, err := w.ServerWalletInfo(ctx)
		if err != nil {
			return CommandResult{}, err
		}
		if !info.Exists {
			return CommandResult{}, wallet.ErrNoServerWallet
		}
		if !info.KeyReady {
			return CommandResult{}, errors.New(info.KeyProblem)
		}
		if meta.DryRun {
			return CommandResult{Message: "confirm to show the recovery phrase -- anyone who sees it can take every coin of the wallet",
				Details: map[string]any{"key_id": info.KeyID}}, nil
		}
		p, err := w.RecoveryPhrase(ctx)
		if err != nil {
			return CommandResult{}, err
		}
		phrase = p
		return CommandResult{Message: "recovery phrase shown", Details: map[string]any{"key_id": info.KeyID, "words": len(strings.Fields(p))}}, nil
	})
	if err != nil {
		return res, "", err
	}
	return res, phrase, nil
}
