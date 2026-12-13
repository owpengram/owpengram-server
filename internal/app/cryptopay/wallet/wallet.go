// Package wallet is the server side of the admin panel's crypto wallet: the
// balances of the receiver's deposit addresses, and withdrawals from the
// server's own wallet (package hotwallet) -- by hand in the panel, or the
// automatic sweep to the owner's address.
//
// A withdrawal is planned from the deposit addresses of the server wallet
// (tokens first, then the native coin minus the fee), signed with the
// wallet's keys, checked like any signed sweep (every transaction comes
// from a deposit address of the wallet's key and moves only the native
// coin or a configured token to the chosen destination) and broadcast.
// Addresses of an older watch-only xpub are shown but never signed for: the
// operator sweeps them with their own seed (cmd/cryptopay-sweep).
package wallet

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/evm"
	"telesrv/internal/app/cryptopay/hdkey"
	"telesrv/internal/app/cryptopay/hotwallet"
	"telesrv/internal/store"
)

const (
	maxAddresses       = 2000
	maxPending         = 200
	balanceConcurrency = 6
	viewCacheTTL       = 20 * time.Second
	// MaxWithdrawTxs bounds one withdrawal request.
	MaxWithdrawTxs = 500
)

// Option configures the Service.
type Option func(*Service)

// WithRPC replaces the JSON-RPC client constructor (tests).
func WithRPC(f func(url string) evm.SweepRPC) Option {
	return func(s *Service) {
		if f != nil {
			s.rpc = f
		}
	}
}

// WithLogger sets the logger.
func WithLogger(l *zap.Logger) Option {
	return func(s *Service) {
		if l != nil {
			s.log = l
		}
	}
}

// WithClock injects the clock (tests).
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// WithServerWallet wires the server's own wallet (withdrawals, recovery
// phrase, auto-sweep).
func WithServerWallet(m *hotwallet.Manager) Option {
	return func(s *Service) { s.hot = m }
}

// Service is the admin wallet.
type Service struct {
	cp    *cryptopay.Service
	store store.CryptoPayStore
	rpc   func(url string) evm.SweepRPC
	log   *zap.Logger
	now   func() time.Time
	hot   *hotwallet.Manager

	mu      sync.Mutex
	cache   *View
	cacheAt time.Time

	// sweepMu serialises withdrawals (manual and automatic), so two never
	// use the same nonces.
	sweepMu sync.Mutex
}

// New wires the wallet over the receiver's settings and store.
func New(cp *cryptopay.Service, st store.CryptoPayStore, opts ...Option) *Service {
	s := &Service{
		cp: cp, store: st, log: zap.NewNop(), now: time.Now,
		rpc: func(url string) evm.SweepRPC { return evm.NewClient(url, 20*time.Second) },
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Receiver is the crypto payment receiver the wallet belongs to (its
// runtime settings live there).
func (s *Service) Receiver() *cryptopay.Service { return s.cp }

// AssetBalance is an amount of one coin.
type AssetBalance struct {
	Symbol   string `json:"symbol"`
	Contract string `json:"contract,omitempty"`
	Decimals int    `json:"decimals"`
	Raw      string `json:"raw"`
	Amount   string `json:"amount"`
}

// AddressView is one deposit address.
type AddressView struct {
	Index         int64          `json:"index"`
	Address       string         `json:"address"`
	KeyID         string         `json:"key_id"`
	CurrentKey    bool           `json:"current_key"`
	Invoices      int64          `json:"invoices"`
	OpenInvoices  int64          `json:"open_invoices"`
	LastInvoiceAt time.Time      `json:"last_invoice_at"`
	AddressURL    string         `json:"address_url,omitempty"`
	Balances      []AssetBalance `json:"balances"`
	Error         string         `json:"error,omitempty"`
}

// ChainWallet is the wallet on one chain.
type ChainWallet struct {
	Chain     cryptopay.ChainView `json:"chain"`
	Addresses []AddressView       `json:"addresses"`
	// Totals is every address; Sweepable only those of the current key
	// (the ones a sweep with the current seed can move).
	Totals    []AssetBalance `json:"totals"`
	Sweepable []AssetBalance `json:"sweepable"`
	Truncated bool           `json:"truncated,omitempty"`
	Error     string         `json:"error,omitempty"`
}

// PendingView is an incoming payment waiting for confirmations.
type PendingView struct {
	InvoiceID     int64     `json:"invoice_id"`
	Chain         string    `json:"chain"`
	Asset         string    `json:"asset"`
	Address       string    `json:"address"`
	TxHash        string    `json:"tx_hash"`
	Amount        string    `json:"amount"`
	Confirmations int64     `json:"confirmations"`
	Required      int       `json:"required"`
	InvoiceStatus string    `json:"invoice_status"`
	TxURL         string    `json:"tx_url,omitempty"`
	FirstSeenAt   time.Time `json:"first_seen_at"`
}

// SweepView is one recorded withdrawal of the server wallet.
type SweepView struct {
	ID          int64     `json:"id"`
	Kind        string    `json:"kind"`
	Actor       string    `json:"actor"`
	Chain       string    `json:"chain"`
	Destination string    `json:"destination"`
	Amounts     string    `json:"amounts"`
	Fee         string    `json:"fee"`
	TxHashes    []string  `json:"tx_hashes"`
	Sent        int       `json:"sent"`
	Failed      int       `json:"failed"`
	CreatedAt   time.Time `json:"created_at"`
}

// View is the wallet page.
type View struct {
	// ServerWallet is the server's own wallet (nil when this server has
	// none wired); Sweeps its latest withdrawals.
	ServerWallet *hotwallet.Info `json:"server_wallet,omitempty"`
	Sweeps       []SweepView     `json:"sweeps"`
	// AutoSweepTo / AutoSweepMin are the auto-sweep in effect ("" = off).
	AutoSweepTo  string `json:"auto_sweep_to,omitempty"`
	AutoSweepMin string `json:"auto_sweep_min,omitempty"`

	Ready      bool          `json:"ready"`
	Error      string        `json:"error,omitempty"`
	Active     bool          `json:"active"`
	Testnet    bool          `json:"testnet"`
	KeyID      string        `json:"key_id,omitempty"`
	KeyPath    string        `json:"key_path,omitempty"`
	Account    int           `json:"account"`
	XPubDepth  int           `json:"xpub_depth,omitempty"`
	XPubMasked string        `json:"xpub_masked,omitempty"`
	Chains     []ChainWallet `json:"chains"`
	Pending    []PendingView `json:"pending"`
	FetchedAt  time.Time     `json:"fetched_at"`
}

// View returns the balances (cached briefly; refresh forces a new read).
func (s *Service) View(ctx context.Context, refresh bool) (View, error) {
	s.mu.Lock()
	if !refresh && s.cache != nil && s.now().Sub(s.cacheAt) < viewCacheTTL {
		v := *s.cache
		s.mu.Unlock()
		return v, nil
	}
	s.mu.Unlock()
	v, err := s.buildView(ctx)
	if err != nil {
		return View{}, err
	}
	s.mu.Lock()
	s.cache, s.cacheAt = &v, s.now()
	s.mu.Unlock()
	return v, nil
}

func (s *Service) invalidate() {
	s.mu.Lock()
	s.cache = nil
	s.mu.Unlock()
}

func scale(raw *big.Int, decimals int) string { return cryptopay.FormatAmount(raw, decimals) }

func (s *Service) buildView(ctx context.Context) (View, error) {
	v := View{Account: -1, FetchedAt: s.now().UTC(), Chains: []ChainWallet{}, Pending: []PendingView{}, Sweeps: []SweepView{}}
	active := s.cp.Settings()
	v.Active, v.Testnet = active.Enabled, active.Enabled && active.Testnet()
	if active.Enabled && active.AutoSweepTo != "" {
		v.AutoSweepTo = active.AutoSweepTo
		if active.AutoSweepMin != nil {
			v.AutoSweepMin = active.AutoSweepMin.FloatString(8)
		}
	}
	if s.hot != nil {
		info, err := s.hot.Info(ctx)
		if err != nil {
			return View{}, err
		}
		v.ServerWallet = &info
		sweeps, err := s.store.ListSweeps(ctx, 20)
		if err != nil {
			return View{}, err
		}
		for _, sw := range sweeps {
			v.Sweeps = append(v.Sweeps, SweepView{ID: sw.ID, Kind: sw.Kind, Actor: sw.Actor, Chain: sw.Chain, Destination: sw.Destination,
				Amounts: sw.Amounts, Fee: sw.Fee, TxHashes: splitHashes(sw.TxHashes), Sent: sw.Sent, Failed: sw.Failed, CreatedAt: sw.CreatedAt})
		}
	}
	ws, err := s.cp.WalletSettings()
	if err != nil {
		v.Error = err.Error()
	} else {
		v.Ready = true
		v.KeyID, v.KeyPath, v.Account, v.XPubDepth, v.XPubMasked = ws.KeyID, ws.KeyPath, ws.Account, ws.XPubDepth, cryptopay.MaskXPub(ws.XPub)
		if !v.Active {
			v.Testnet = ws.Testnet()
		}
	}
	pending, err := s.store.ListPendingPayments(ctx, maxPending)
	if err != nil {
		return View{}, err
	}
	for _, p := range pending {
		pv := PendingView{InvoiceID: p.InvoiceID, Chain: p.Chain, Asset: p.Asset, Address: p.Address, TxHash: p.TxHash,
			Amount: cryptopay.FormatRaw(p.AmountRaw, p.Decimals), Confirmations: p.Confirmations, Required: p.Required,
			InvoiceStatus: string(p.InvoiceStatus), FirstSeenAt: p.FirstSeenAt}
		if p.TxURLTemplate != "" {
			pv.TxURL = strings.ReplaceAll(p.TxURLTemplate, "{tx}", p.TxHash)
		}
		v.Pending = append(v.Pending, pv)
	}
	if !v.Ready {
		return v, nil
	}
	addrs, err := s.store.ListDepositAddresses(ctx, maxAddresses+1)
	if err != nil {
		return View{}, err
	}
	truncated := len(addrs) > maxAddresses
	if truncated {
		addrs = addrs[:maxAddresses]
	}
	for _, c := range ws.Chains {
		cw := ChainWallet{Chain: chainView(c), Addresses: []AddressView{}, Truncated: truncated}
		for _, a := range addrs {
			if a.Chain != c.Key {
				continue
			}
			av := AddressView{Index: a.DerivationIndex, Address: a.Address, KeyID: a.KeyID, CurrentKey: a.KeyID == ws.KeyID,
				Invoices: a.Invoices, OpenInvoices: a.OpenInvoices, LastInvoiceAt: a.LastInvoiceAt}
			if a.AddressURLTemplate != "" {
				av.AddressURL = strings.ReplaceAll(a.AddressURLTemplate, "{address}", a.Address)
			} else if t := c.AddressURLTemplate(); t != "" {
				av.AddressURL = strings.ReplaceAll(t, "{address}", a.Address)
			}
			cw.Addresses = append(cw.Addresses, av)
		}
		if c.Kind != "evm" {
			cw.Error = "balances are not supported for this chain kind"
			v.Chains = append(v.Chains, cw)
			continue
		}
		s.fillBalances(ctx, c, &cw)
		v.Chains = append(v.Chains, cw)
	}
	return v, nil
}

func chainView(c cryptopay.ChainConfig) cryptopay.ChainView {
	cv := cryptopay.ChainView{Key: c.Key, Name: c.Name, NetworkID: c.NetworkID, Testnet: c.Testnet, Kind: c.Kind,
		RPCURL: cryptopay.MaskRPCURL(c.RPCURL), Confirmations: c.Confirmations, ExplorerURL: c.ExplorerURL,
		Native: cryptopay.AssetView{Symbol: c.Native.Symbol, Decimals: c.Native.Decimals}, Tokens: []cryptopay.AssetView{}}
	for _, t := range c.Tokens {
		cv.Tokens = append(cv.Tokens, cryptopay.AssetView{Symbol: t.Symbol, Contract: t.Contract, Decimals: t.Decimals})
	}
	return cv
}

// fillBalances reads every address's native and token balances.
func (s *Service) fillBalances(ctx context.Context, c cryptopay.ChainConfig, cw *ChainWallet) {
	rpc := s.rpc(c.RPCURL)
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	id, err := rpc.ChainID(cctx)
	if err != nil {
		cw.Error = "RPC endpoint unavailable: " + err.Error()
		return
	}
	if id != c.NetworkID {
		cw.Error = fmt.Sprintf("the RPC endpoint serves chain %d, not %d", id, c.NetworkID)
		return
	}
	assets := c.Assets()
	sem := make(chan struct{}, balanceConcurrency)
	var wg sync.WaitGroup
	for i := range cw.Addresses {
		wg.Add(1)
		sem <- struct{}{}
		go func(av *AddressView) {
			defer wg.Done()
			defer func() { <-sem }()
			for _, a := range assets {
				var bal *big.Int
				var err error
				if a.Native() {
					bal, err = rpc.Balance(cctx, av.Address)
				} else {
					bal, err = rpc.TokenBalance(cctx, a.Contract, av.Address)
				}
				if err != nil {
					av.Error = err.Error()
					return
				}
				av.Balances = append(av.Balances, AssetBalance{Symbol: a.Symbol, Contract: a.Contract, Decimals: a.Decimals, Raw: bal.String(), Amount: scale(bal, a.Decimals)})
			}
		}(&cw.Addresses[i])
	}
	wg.Wait()
	total, sweepable := newSums(assets), newSums(assets)
	for _, av := range cw.Addresses {
		for _, b := range av.Balances {
			total.add(b.Symbol, b.Raw)
			if av.CurrentKey {
				sweepable.add(b.Symbol, b.Raw)
			}
		}
	}
	cw.Totals, cw.Sweepable = total.list(), sweepable.list()
}

type sums struct {
	order  []cryptopay.Asset
	values map[string]*big.Int
}

func newSums(assets []cryptopay.Asset) *sums {
	s := &sums{order: assets, values: map[string]*big.Int{}}
	for _, a := range assets {
		s.values[a.Symbol] = new(big.Int)
	}
	return s
}

func (s *sums) add(symbol, raw string) {
	n, ok := new(big.Int).SetString(raw, 10)
	if !ok || s.values[symbol] == nil {
		return
	}
	s.values[symbol].Add(s.values[symbol], n)
}

func (s *sums) addInt(symbol string, n *big.Int) {
	if s.values[symbol] == nil || n == nil {
		return
	}
	s.values[symbol].Add(s.values[symbol], n)
}

func (s *sums) list() []AssetBalance {
	out := make([]AssetBalance, 0, len(s.order))
	for _, a := range s.order {
		v := s.values[a.Symbol]
		out = append(out, AssetBalance{Symbol: a.Symbol, Contract: a.Contract, Decimals: a.Decimals, Raw: v.String(), Amount: scale(v, a.Decimals)})
	}
	return out
}

// ---------------------------------------------------------------------------
// Sweep plan
// ---------------------------------------------------------------------------

// PlanTx is one unsigned transaction of a sweep.
type PlanTx struct {
	Index     int64  `json:"index"`
	From      string `json:"from"`
	Kind      string `json:"kind"` // "token" | "native"
	Symbol    string `json:"symbol"`
	Contract  string `json:"contract,omitempty"`
	Decimals  int    `json:"decimals"`
	Nonce     uint64 `json:"nonce"`
	GasPrice  string `json:"gas_price"`
	Gas       uint64 `json:"gas"`
	To        string `json:"to"`
	Value     string `json:"value"`
	Data      string `json:"data"`
	AmountRaw string `json:"amount_raw"`
	Amount    string `json:"amount"`
	FeeRaw    string `json:"fee_raw"`
}

// PlanView is a sweep plan: every transaction of a withdrawal.
type PlanView struct {
	Chain          string         `json:"chain"`
	ChainName      string         `json:"chain_name"`
	NetworkID      uint64         `json:"network_id"`
	Testnet        bool           `json:"testnet"`
	NativeSymbol   string         `json:"native_symbol"`
	NativeDecimals int            `json:"native_decimals"`
	To             string         `json:"to"`
	GasPrice       string         `json:"gas_price"`
	GasPriceGwei   string         `json:"gas_price_gwei"`
	KeyID          string         `json:"key_id"`
	Account        int            `json:"account"`
	XPubDepth      int            `json:"xpub_depth"`
	Tokens         []AssetBalance `json:"tokens"`
	Transactions   []PlanTx       `json:"transactions"`
	Totals         []AssetBalance `json:"totals"`
	FeeTotalRaw    string         `json:"fee_total_raw"`
	FeeTotal       string         `json:"fee_total"`
	Addresses      int            `json:"addresses"`
	Notes          []string       `json:"notes"`
	CreatedAt      time.Time      `json:"created_at"`
}

func (s *Service) chain(key string) (cryptopay.Settings, cryptopay.ChainConfig, error) {
	ws, err := s.cp.WalletSettings()
	if err != nil {
		return cryptopay.Settings{}, cryptopay.ChainConfig{}, err
	}
	key = strings.TrimSpace(key)
	if key == "" && len(ws.Chains) == 1 {
		key = ws.Chains[0].Key
	}
	for _, c := range ws.Chains {
		if c.Key == key {
			if c.Kind != "evm" {
				return cryptopay.Settings{}, cryptopay.ChainConfig{}, fmt.Errorf("chain %s: sweeping is supported on EVM chains only", key)
			}
			return ws, c, nil
		}
	}
	return cryptopay.Settings{}, cryptopay.ChainConfig{}, fmt.Errorf("chain %q is not configured", key)
}

// sources lists the current key's deposit addresses on chain, each checked
// against the xpub (a tampered database row is skipped, not swept).
func (s *Service) sources(ctx context.Context, ws cryptopay.Settings, chain string) ([]evm.SweepSource, map[string]bool, []string, error) {
	addrs, err := s.store.ListDepositAddresses(ctx, 100000)
	if err != nil {
		return nil, nil, nil, err
	}
	own := map[string]bool{}
	var out []evm.SweepSource
	var notes []string
	for _, a := range addrs {
		own[strings.ToLower(a.Address)] = true
		if a.Chain != chain || a.KeyID != ws.KeyID {
			continue
		}
		if a.DerivationIndex < 0 || a.DerivationIndex >= int64(hdkey.HardenedOffset) {
			continue
		}
		derived, err := deriveAddress(ws, a.DerivationIndex)
		if err != nil || !strings.EqualFold(derived, a.Address) {
			notes = append(notes, fmt.Sprintf("index %d: the stored address %s is not derived from the configured xpub; skipped", a.DerivationIndex, a.Address))
			continue
		}
		out = append(out, evm.SweepSource{Index: a.DerivationIndex, Address: derived})
	}
	return out, own, notes, nil
}

func deriveAddress(ws cryptopay.Settings, index int64) (string, error) {
	if ws.KeyRoot == nil || index < 0 || index >= int64(hdkey.HardenedOffset) {
		return "", errors.New("bad derivation index")
	}
	c, err := ws.KeyRoot.Child(uint32(index))
	if err != nil {
		return "", err
	}
	return hdkey.EthereumAddress(c.PublicKey()), nil
}

func planTokens(c cryptopay.ChainConfig) []evm.PlanToken {
	out := make([]evm.PlanToken, 0, len(c.Tokens))
	for _, t := range c.Tokens {
		out = append(out, evm.PlanToken{Symbol: t.Symbol, Contract: strings.ToLower(t.Contract), Decimals: t.Decimals, Gas: evm.DefaultTokenGas})
	}
	return out
}

// Plan builds the sweep of every current-key deposit address on chain to
// the destination to: per address the tokens first, then the native coin
// minus the fee (the same plan as cmd/cryptopay-sweep plan).
func (s *Service) Plan(ctx context.Context, chainKey, to string) (PlanView, error) {
	v, _, _, _, err := s.plan(ctx, chainKey, to)
	return v, err
}

// checkDestination validates a withdrawal destination.
func checkDestination(to string) error {
	to = strings.TrimSpace(to)
	if _, err := evm.AddressBytes(to); err != nil {
		return errors.New("the destination must be a 0x address (40 hex digits)")
	}
	if strings.ToLower(to) != to && strings.ToUpper(to[2:]) != to[2:] && hdkey.ChecksumAddress(to) != to {
		return errors.New("the destination's checksum (upper/lower case letters) is wrong: check it for a typo")
	}
	if strings.Trim(strings.ToLower(to[2:]), "0") == "" {
		return errors.New("the destination is the zero address: coins sent there are lost")
	}
	return nil
}

func (s *Service) plan(ctx context.Context, chainKey, to string) (PlanView, evm.Plan, []evm.PlannedTx, cryptopay.ChainConfig, error) {
	ws, c, err := s.chain(chainKey)
	if err != nil {
		return PlanView{}, evm.Plan{}, nil, cryptopay.ChainConfig{}, err
	}
	to = strings.TrimSpace(to)
	if err := checkDestination(to); err != nil {
		return PlanView{}, evm.Plan{}, nil, cryptopay.ChainConfig{}, err
	}
	srcs, own, notes, err := s.sources(ctx, ws, c.Key)
	if err != nil {
		return PlanView{}, evm.Plan{}, nil, cryptopay.ChainConfig{}, err
	}
	if own[strings.ToLower(to)] {
		return PlanView{}, evm.Plan{}, nil, cryptopay.ChainConfig{}, errors.New("the destination is one of the server's own deposit addresses: use a wallet of your own")
	}
	pctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	plan, err := evm.PlanSweep(pctx, s.rpc(c.RPCURL), c.NetworkID, to, srcs, planTokens(c), evm.PlanOptions{})
	if err != nil {
		return PlanView{}, evm.Plan{}, nil, cryptopay.ChainConfig{}, err
	}
	txs, buildNotes, err := evm.BuildTransfers(plan)
	if err != nil {
		return PlanView{}, evm.Plan{}, nil, cryptopay.ChainConfig{}, err
	}
	gp, _ := new(big.Int).SetString(plan.GasPrice, 10)
	v := PlanView{
		Chain: c.Key, ChainName: c.Name, NetworkID: c.NetworkID, Testnet: c.Testnet, NativeSymbol: c.Native.Symbol, NativeDecimals: c.Native.Decimals,
		To: plan.To, GasPrice: plan.GasPrice, GasPriceGwei: cryptopay.FormatAmount(gp, 9),
		KeyID: ws.KeyID, Account: ws.Account, XPubDepth: ws.XPubDepth, Transactions: []PlanTx{},
		Addresses: len(plan.Addresses), Notes: append(notes, buildNotes...), CreatedAt: s.now().UTC(),
	}
	for _, t := range plan.Tokens {
		v.Tokens = append(v.Tokens, AssetBalance{Symbol: t.Symbol, Contract: t.Contract, Decimals: t.Decimals})
	}
	if v.Notes == nil {
		v.Notes = []string{}
	}
	totals := newSums(c.Assets())
	fees := new(big.Int)
	for _, t := range txs {
		symbol, decimals := t.Symbol, t.Decimals
		if t.Kind == "native" {
			symbol, decimals = c.Native.Symbol, c.Native.Decimals
		}
		v.Transactions = append(v.Transactions, PlanTx{
			Index: t.Index, From: t.From, Kind: t.Kind, Symbol: symbol, Contract: t.Contract, Decimals: decimals,
			Nonce: t.Tx.Nonce, GasPrice: t.Tx.GasPrice.String(), Gas: t.Tx.Gas,
			To: hdkey.ChecksumAddress(hex.EncodeToString(t.Tx.To)), Value: t.Tx.Value.String(), Data: "0x" + hex.EncodeToString(t.Tx.Data),
			AmountRaw: t.Amount.String(), Amount: scale(t.Amount, decimals), FeeRaw: t.Fee.String(),
		})
		totals.addInt(symbol, t.Amount)
		fees.Add(fees, t.Fee)
	}
	v.Totals = totals.list()
	v.FeeTotalRaw, v.FeeTotal = fees.String(), scale(fees, c.Native.Decimals)
	return v, plan, txs, c, nil
}

// ---------------------------------------------------------------------------
// Withdraw: check and broadcast signed transactions
// ---------------------------------------------------------------------------

// SignedInput is one signed transaction of a withdrawal.
type SignedInput struct {
	Index int64  `json:"index"`
	Raw   string `json:"raw"`
}

// WithdrawRequest is the signed sweep.
type WithdrawRequest struct {
	Chain        string        `json:"chain"`
	To           string        `json:"to"`
	Transactions []SignedInput `json:"transactions"`
}

// WithdrawTx is one checked (and, unless a dry run, broadcast) transaction.
type WithdrawTx struct {
	Index     int64  `json:"index"`
	From      string `json:"from"`
	Kind      string `json:"kind"`
	Symbol    string `json:"symbol"`
	Nonce     uint64 `json:"nonce"`
	AmountRaw string `json:"amount_raw"`
	Amount    string `json:"amount"`
	FeeRaw    string `json:"fee_raw"`
	Hash      string `json:"hash"`
	Sent      bool   `json:"sent"`
	Error     string `json:"error,omitempty"`
}

// WithdrawResult reports a withdrawal.
type WithdrawResult struct {
	Chain        string         `json:"chain"`
	NetworkID    uint64         `json:"network_id"`
	Testnet      bool           `json:"testnet"`
	To           string         `json:"to"`
	Transactions []WithdrawTx   `json:"transactions"`
	Totals       []AssetBalance `json:"totals"`
	FeeTotalRaw  string         `json:"fee_total_raw"`
	FeeTotal     string         `json:"fee_total"`
	Sent         int            `json:"sent"`
	Failed       int            `json:"failed"`
}

// Check verifies a signed sweep without sending it: every transaction is a
// legacy EIP-155 transaction for the chain, signed by the deposit address
// of its index under the configured xpub, and moves either the native coin
// or a configured token to the destination -- nothing else.
func (s *Service) Check(ctx context.Context, req WithdrawRequest) (WithdrawResult, []evm.SignedTx, [][]byte, error) {
	ws, c, err := s.chain(req.Chain)
	if err != nil {
		return WithdrawResult{}, nil, nil, err
	}
	to, err := evm.AddressBytes(req.To)
	if err != nil {
		return WithdrawResult{}, nil, nil, errors.New("the destination must be a 0x address")
	}
	if len(req.Transactions) == 0 {
		return WithdrawResult{}, nil, nil, errors.New("no signed transactions")
	}
	if len(req.Transactions) > MaxWithdrawTxs {
		return WithdrawResult{}, nil, nil, fmt.Errorf("at most %d transactions per withdrawal", MaxWithdrawTxs)
	}
	tokens := map[string]cryptopay.Asset{}
	for _, t := range c.Tokens {
		tokens[strings.TrimPrefix(strings.ToLower(t.Contract), "0x")] = t
	}
	res := WithdrawResult{Chain: c.Key, NetworkID: c.NetworkID, Testnet: c.Testnet, To: hdkey.ChecksumAddress(req.To)}
	totals := newSums(c.Assets())
	fees := new(big.Int)
	seen := map[string]bool{}
	decoded := make([]evm.SignedTx, 0, len(req.Transactions))
	raws := make([][]byte, 0, len(req.Transactions))
	for i, in := range req.Transactions {
		fail := func(format string, args ...any) error {
			return fmt.Errorf("transaction %d (index %d): %s -- nothing was sent", i+1, in.Index, fmt.Sprintf(format, args...))
		}
		rawHex := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(in.Raw), "0x"), "0X")
		raw, err := hex.DecodeString(rawHex)
		if err != nil || len(raw) == 0 || len(raw) > 4096 {
			return WithdrawResult{}, nil, nil, fail("not a hex transaction")
		}
		tx, err := evm.DecodeSigned(raw)
		if err != nil {
			return WithdrawResult{}, nil, nil, fail("%v", err)
		}
		if tx.ChainID != c.NetworkID {
			return WithdrawResult{}, nil, nil, fail("signed for chain %d, not %s (%d)", tx.ChainID, c.Name, c.NetworkID)
		}
		want, err := deriveAddress(ws, in.Index)
		if err != nil || want != tx.From {
			return WithdrawResult{}, nil, nil, fail("not signed by deposit address #%d of the configured xpub", in.Index)
		}
		if tx.Tx.Gas == 0 || tx.Tx.Gas > evm.MaxSweepGas || tx.Tx.GasPrice.Sign() <= 0 {
			return WithdrawResult{}, nil, nil, fail("gas limit or price out of range")
		}
		nonceKey := fmt.Sprintf("%s|%d", tx.From, tx.Tx.Nonce)
		if seen[nonceKey] {
			return WithdrawResult{}, nil, nil, fail("nonce %d of %s appears twice", tx.Tx.Nonce, tx.From)
		}
		seen[nonceKey] = true
		fee := new(big.Int).Mul(tx.Tx.GasPrice, new(big.Int).SetUint64(tx.Tx.Gas))
		wt := WithdrawTx{Index: in.Index, From: tx.From, Nonce: tx.Tx.Nonce, Hash: tx.Hash, FeeRaw: fee.String()}
		switch {
		case hex.EncodeToString(tx.Tx.To) == hex.EncodeToString(to):
			if len(tx.Tx.Data) != 0 || tx.Tx.Value.Sign() <= 0 {
				return WithdrawResult{}, nil, nil, fail("a transfer to the destination must carry coins and no call data")
			}
			wt.Kind, wt.Symbol, wt.AmountRaw, wt.Amount = "native", c.Native.Symbol, tx.Tx.Value.String(), scale(tx.Tx.Value, c.Native.Decimals)
			totals.addInt(c.Native.Symbol, tx.Tx.Value)
		default:
			tok, ok := tokens[hex.EncodeToString(tx.Tx.To)]
			if !ok {
				return WithdrawResult{}, nil, nil, fail("sends to %s, which is neither the destination nor a configured token", hdkey.ChecksumAddress(hex.EncodeToString(tx.Tx.To)))
			}
			recipient, amount, ok := evm.ParseERC20Transfer(tx.Tx.Data)
			if !ok || tx.Tx.Value.Sign() != 0 || amount.Sign() <= 0 {
				return WithdrawResult{}, nil, nil, fail("%s call is not a plain transfer(to, amount)", tok.Symbol)
			}
			if hex.EncodeToString(recipient) != hex.EncodeToString(to) {
				return WithdrawResult{}, nil, nil, fail("%s transfer goes to %s, not the destination", tok.Symbol, hdkey.ChecksumAddress(hex.EncodeToString(recipient)))
			}
			wt.Kind, wt.Symbol, wt.AmountRaw, wt.Amount = "token", tok.Symbol, amount.String(), scale(amount, tok.Decimals)
			totals.addInt(tok.Symbol, amount)
		}
		fees.Add(fees, fee)
		res.Transactions = append(res.Transactions, wt)
		decoded = append(decoded, tx)
		raws = append(raws, raw)
	}
	res.Totals = totals.list()
	res.FeeTotalRaw, res.FeeTotal = fees.String(), scale(fees, c.Native.Decimals)
	return res, decoded, raws, nil
}

// Broadcast checks a signed sweep and broadcasts it in order (HotWithdraw
// signs with the server wallet; a sweep signed elsewhere goes through the
// same checks). After a
// failure the later transactions of the same address are not sent (their
// nonces would wait forever); other addresses go on (each reports its own
// result); the RPC endpoint must serve the chain.
func (s *Service) Broadcast(ctx context.Context, req WithdrawRequest) (WithdrawResult, error) {
	res, _, raws, err := s.Check(ctx, req)
	if err != nil {
		return WithdrawResult{}, err
	}
	_, c, err := s.chain(req.Chain)
	if err != nil {
		return WithdrawResult{}, err
	}
	rpc := s.rpc(c.RPCURL)
	bctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	id, err := rpc.ChainID(bctx)
	if err != nil {
		return WithdrawResult{}, fmt.Errorf("RPC endpoint unavailable, nothing was sent: %w", err)
	}
	if id != c.NetworkID {
		return WithdrawResult{}, fmt.Errorf("the RPC endpoint serves chain %d, not %d; nothing was sent", id, c.NetworkID)
	}
	defer s.invalidate()
	failedFrom := map[string]bool{}
	for i, raw := range raws {
		if failedFrom[res.Transactions[i].From] {
			// Its nonce follows the failed one: it could only get stuck.
			res.Transactions[i].Error = "not sent: an earlier transaction from this address failed"
			res.Failed++
			continue
		}
		hash, err := rpc.SendRawTransaction(bctx, "0x"+hex.EncodeToString(raw))
		if err != nil {
			failedFrom[res.Transactions[i].From] = true
			res.Transactions[i].Error = err.Error()
			res.Failed++
			s.log.Warn("cryptopay wallet: broadcast failed", zap.String("chain", c.Key), zap.Int64("index", res.Transactions[i].Index),
				zap.String("tx", res.Transactions[i].Hash), zap.Error(err))
			continue
		}
		if hash != "" && !strings.EqualFold(hash, res.Transactions[i].Hash) {
			res.Transactions[i].Error = "the node reported hash " + hash
		}
		res.Transactions[i].Sent = true
		res.Sent++
	}
	s.log.Info("cryptopay wallet: withdrawal broadcast", zap.String("chain", c.Key), zap.String("to", res.To),
		zap.Int("sent", res.Sent), zap.Int("failed", res.Failed))
	return res, nil
}

// SortedSymbols is a helper for stable output in logs and audit details.
func SortedSymbols(list []AssetBalance) []string {
	out := make([]string, 0, len(list))
	for _, b := range list {
		if b.Raw != "0" && b.Raw != "" {
			out = append(out, b.Amount+" "+b.Symbol)
		}
	}
	sort.Strings(out)
	return out
}

// SettingsView is the receiver's settings for the panel.
func (s *Service) SettingsView(ctx context.Context) (cryptopay.SettingsView, error) {
	return s.cp.SettingsView(ctx)
}

// CheckSettings validates a settings change (dry run).
func (s *Service) CheckSettings(ctx context.Context, ch cryptopay.SettingsChange) (cryptopay.SettingsCheck, error) {
	return s.cp.CheckSettings(ctx, ch)
}

// ApplySettings saves a settings change and applies it in-process.
func (s *Service) ApplySettings(ctx context.Context, ch cryptopay.SettingsChange, actor string) (cryptopay.SettingsCheck, error) {
	defer s.invalidate()
	return s.cp.ApplySettings(ctx, ch, actor)
}
