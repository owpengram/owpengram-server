package wallet

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/hotwallet"
	"telesrv/internal/domain"
)

// Sweep kinds.
const (
	SweepManual = "manual"
	SweepAuto   = "auto"
)

const (
	autoSweepFirst    = 2 * time.Minute
	autoSweepInterval = 30 * time.Minute
)

// ErrNoServerWallet: withdrawals need the server's own wallet.
var ErrNoServerWallet = errors.New("this server has no wallet of its own yet: press \"Enable crypto payments\" first")

// Enable turns crypto payments on with the server's own wallet (created on
// first use); dryRun only checks.
func (s *Service) Enable(ctx context.Context, expectedVersion int64, actor string, dryRun bool) (cryptopay.SettingsCheck, error) {
	if !dryRun {
		defer s.invalidate()
	}
	return s.cp.EnableWithServerWallet(ctx, expectedVersion, actor, dryRun)
}

// RecoveryPhrase decrypts the server wallet's recovery phrase (the audited
// "Show recovery phrase").
func (s *Service) RecoveryPhrase(ctx context.Context) (string, error) {
	if s.hot == nil {
		return "", ErrNoServerWallet
	}
	return s.hot.RecoveryPhrase(ctx)
}

// ServerWalletInfo is the server wallet's public state.
func (s *Service) ServerWalletInfo(ctx context.Context) (hotwallet.Info, error) {
	if s.hot == nil {
		return hotwallet.Info{}, ErrNoServerWallet
	}
	return s.hot.Info(ctx)
}

// HotWithdrawRequest is a withdrawal from the server wallet.
type HotWithdrawRequest struct {
	Chain string `json:"chain"`
	To    string `json:"to"`
}

// HotWithdraw moves everything on the server wallet's deposit addresses of
// chain to the destination: planned, signed by the server, checked like any
// signed sweep and (unless dryRun) broadcast and recorded. The dry run
// signs too (so a missing or wrong wallet key shows up) but sends nothing.
func (s *Service) HotWithdraw(ctx context.Context, req HotWithdrawRequest, actor, kind string, dryRun bool) (WithdrawResult, error) {
	if s.hot == nil {
		return WithdrawResult{}, ErrNoServerWallet
	}
	s.sweepMu.Lock()
	defer s.sweepMu.Unlock()
	info, err := s.hot.Info(ctx)
	if err != nil {
		return WithdrawResult{}, err
	}
	if !info.Exists {
		return WithdrawResult{}, ErrNoServerWallet
	}
	if !info.KeyReady {
		return WithdrawResult{}, errors.New(info.KeyProblem)
	}
	ws, err := s.cp.WalletSettings()
	if err != nil {
		return WithdrawResult{}, err
	}
	if ws.KeyID != info.KeyID {
		return WithdrawResult{}, errors.New("the receiving key is a watch-only xpub, not the server wallet: sweep it with cmd/cryptopay-sweep and its seed")
	}
	view, _, txs, c, err := s.plan(ctx, req.Chain, req.To)
	if err != nil {
		return WithdrawResult{}, err
	}
	if len(txs) == 0 {
		msg := "nothing to withdraw on " + c.Name
		if len(view.Notes) > 0 {
			msg += ": " + strings.Join(view.Notes, "; ")
		}
		return WithdrawResult{}, errors.New(msg)
	}
	signer, err := s.hot.Signer(ctx)
	if err != nil {
		return WithdrawResult{}, err
	}
	in := WithdrawRequest{Chain: c.Key, To: view.To, Transactions: make([]SignedInput, 0, len(txs))}
	for _, t := range txs {
		raw, err := signer.Sign(t.Index, t.From, t.Tx, c.NetworkID)
		if err != nil {
			signer.Close()
			return WithdrawResult{}, fmt.Errorf("sign deposit address #%d: %w", t.Index, err)
		}
		in.Transactions = append(in.Transactions, SignedInput{Index: t.Index, Raw: "0x" + hex.EncodeToString(raw)})
	}
	signer.Close()
	if dryRun {
		res, _, _, err := s.Check(ctx, in)
		return res, err
	}
	res, err := s.Broadcast(ctx, in)
	if err != nil {
		return WithdrawResult{}, err
	}
	hashes := make([]string, 0, len(res.Transactions))
	for _, t := range res.Transactions {
		if t.Sent {
			hashes = append(hashes, t.Hash)
		}
	}
	rec := domain.CryptoSweep{Kind: kind, Actor: actor, Chain: c.Key, Destination: res.To,
		Amounts: strings.Join(SortedSymbols(res.Totals), ", "), Fee: res.FeeTotal + " " + c.Native.Symbol,
		TxHashes: strings.Join(hashes, ","), Sent: res.Sent, Failed: res.Failed, CreatedAt: s.now().UTC()}
	if err := s.store.RecordSweep(ctx, rec); err != nil {
		s.log.Error("cryptopay wallet: record withdrawal", zap.Error(err))
	}
	return res, nil
}

func splitHashes(v string) []string {
	out := []string{}
	for _, h := range strings.Split(v, ",") {
		if h = strings.TrimSpace(h); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// RunAutoSweep moves the server wallet's funds to the configured auto-sweep
// address whenever a chain's native balance reaches the threshold; it
// returns when ctx ends.
func (s *Service) RunAutoSweep(ctx context.Context) {
	t := time.NewTimer(autoSweepFirst)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.AutoSweepOnce(ctx)
		t.Reset(autoSweepInterval)
	}
}

// AutoSweepOnce runs one auto-sweep pass over every chain.
func (s *Service) AutoSweepOnce(ctx context.Context) {
	settings := s.cp.Settings()
	if s.hot == nil || !settings.Enabled || settings.AutoSweepTo == "" || !s.cp.HasServerWallet() {
		return
	}
	min := settings.AutoSweepMin
	if min == nil {
		min = new(big.Rat)
	}
	for _, c := range settings.Chains {
		if c.Kind != "evm" {
			continue
		}
		_, plan, txs, _, err := s.plan(ctx, c.Key, settings.AutoSweepTo)
		if err != nil {
			s.log.Warn("cryptopay auto-sweep: plan", zap.String("chain", c.Key), zap.Error(err))
			continue
		}
		total := new(big.Int)
		for _, a := range plan.Addresses {
			if b, ok := new(big.Int).SetString(a.Balance, 10); ok {
				total.Add(total, b)
			}
		}
		threshold := new(big.Rat).Mul(min, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(c.Native.Decimals)), nil)))
		if len(txs) == 0 || new(big.Rat).SetInt(total).Cmp(threshold) < 0 || total.Sign() == 0 {
			continue
		}
		res, err := s.HotWithdraw(ctx, HotWithdrawRequest{Chain: c.Key, To: settings.AutoSweepTo}, "auto-sweep", SweepAuto, false)
		if err != nil {
			s.log.Warn("cryptopay auto-sweep", zap.String("chain", c.Key), zap.Error(err))
			continue
		}
		s.log.Info("cryptopay auto-sweep: sent", zap.String("chain", c.Key), zap.String("to", res.To), zap.Int("sent", res.Sent), zap.Int("failed", res.Failed),
			zap.Strings("amounts", SortedSymbols(res.Totals)))
	}
}
