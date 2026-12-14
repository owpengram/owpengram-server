// Package cryptopay is the server's self-hosted crypto payment receiver:
// users buy Stars with on-chain coins (from the apps' Top Up screen through
// a checkout page, or in @premiumbot), nothing else.
//
// There are no user crypto balances, withdrawals or transfers. Each invoice
// gets its own deposit address derived from the extended PUBLIC key of the
// server's own wallet (BIP32/BIP44, m/44'/60'/0'/0/<index> on EVM chains;
// package hotwallet: created by the admin panel's "Enable crypto payments",
// recovery phrase encrypted in the database, so the server can move those
// funds -- the panel withdraws them). The receiver itself only ever sees
// the public key. Everything else is configured in the admin panel
// (runtime_settings.go).
//
// One shared watcher per chain polls every poll interval (panel setting),
// keeps its scan cursor and every observation in the store (so it resumes
// after a restart), backs off on RPC errors, and credits an invoice's Stars
// through the Stars ledger exactly once, after the payment has the chain's
// required confirmations.
package cryptopay

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay/hdkey"
	"telesrv/internal/domain"
	"telesrv/internal/store"
)

const (
	// MaxOpenInvoicesPerUser bounds how many unpaid, unexpired invoices one
	// account may hold (each burns a derivation index).
	MaxOpenInvoicesPerUser = 3
	// CreditActorWatcher is CreditedBy for automatic credits.
	CreditActorWatcher = "watcher"

	maxWatchedPerChain  = 5000
	startHeightMargin   = 2
	checkNowMinInterval = 2 * time.Second
	maxBackoff          = 5 * time.Minute
)

var (
	ErrDisabled            = errors.New("crypto payments are disabled")
	ErrUnknownPackage      = errors.New("unknown Stars package")
	ErrUnknownCoin         = errors.New("unknown coin")
	ErrTooManyOpenInvoices = errors.New("too many open crypto invoices")
	ErrChainUnavailable    = errors.New("chain is not reachable right now")
	// ErrChainMismatch: the RPC endpoint serves a different chain than the
	// configured one (e.g. a mainnet URL configured for Sepolia).
	ErrChainMismatch = errors.New("rpc endpoint serves a different chain id")
)

// Notifier is told about invoice changes the user should see (the
// @premiumbot invoice message). Calls arrive on the service's own goroutine,
// never while the service holds a lock.
type Notifier interface {
	// CryptoInvoiceChanged: status, amounts or confirmations changed.
	CryptoInvoiceChanged(ctx context.Context, inv domain.CryptoInvoice)
	// CryptoInvoiceCredited: Stars were just credited for the invoice.
	CryptoInvoiceCredited(ctx context.Context, inv domain.CryptoInvoice)
}

// Option configures the Service.
type Option func(*Service)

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

// WithRates replaces the fixed configured rates.
func WithRates(r RateProvider) Option {
	return func(s *Service) {
		if r != nil {
			s.customRates = r
		}
	}
}

// WithDriverFactory sets how Reconfigure builds the chain drivers of new
// settings (cmd/telesrv passes the EVM driver constructor).
func WithDriverFactory(f func(Settings) ([]Driver, error)) Option {
	return func(s *Service) { s.driverFactory = f }
}

// Service is the receiver.
type Service struct {
	store         store.CryptoPayStore
	log           *zap.Logger
	now           func() time.Time
	customRates   RateProvider
	driverFactory func(Settings) ([]Driver, error)

	// cur is the active configuration: settings, drivers and rates. It is
	// replaced as a whole by Reconfigure (admin panel settings); every
	// operation works on one snapshot of it.
	cur    atomic.Pointer[runtimeState]
	reload chan struct{}

	// syncMu serialises watcher passes per chain key across
	// reconfigurations (an old snapshot's pass and the new one's never
	// overlap on the same cursor).
	syncMu    sync.Mutex
	syncLocks map[string]*sync.Mutex

	// cfgMu serialises settings changes (runtime_settings.go).
	cfgMu sync.Mutex
	// startupProblems: configuration problems found while the server
	// loaded its configuration (shown with the panel's apply error).
	startupProblems []string
	override        domain.CryptoPaySettingsOverride
	applyErr        string
	// serverWallet creates the server's own wallet; hotXPub is its account
	// xpub once it exists (it then is the receiving key).
	serverWallet ServerWallet
	hotXPub      string

	notifyMu  sync.RWMutex
	notifiers []Notifier
	events    chan event
	running   atomic.Bool

	// Hosted payment provider (provider.go). np is the active NOWPayments
	// configuration; the rest is guarded by cfgMu: the provider settings
	// row, their apply problems, the opened credentials (never logged), the
	// checkout origin and the credential sealer.
	np           atomic.Pointer[npRuntime]
	provider     domain.CryptoPayProviderSettings
	providerErr  string
	npOpenErrs   []string // the stored credentials could not be opened at startup
	npKey        string
	npSecret     string
	checkoutBase string
	sealer       SecretSealer
	npBaseURL    string
	npHTTP       *http.Client
	npWake       chan struct{}
	npCheckMu    sync.Mutex
	npLastCheck  map[int64]time.Time
	// npLastReturn: when a checkout's return URL last read a payment from
	// the API (CheckoutProviderReturn), by checkout id; under npCheckMu.
	npLastReturn map[string]time.Time
	// npMin is NOWPayments' latest minimum payment check, npMinGood the
	// last one that set a floor, npMinSleep waits between its calls (nil =
	// a real timer; the tests replace it) (provider_minimum.go).
	npMin      atomic.Pointer[npMinimum]
	npMinGood  atomic.Pointer[npMinimum]
	npMinSleep func(ctx context.Context, d time.Duration) bool
}

// runtimeState is one immutable configuration of the receiver.
type runtimeState struct {
	settings Settings
	chains   map[string]*chainRuntime
	order    []string
	rates    RateProvider
}

type chainRuntime struct {
	cfg         ChainConfig
	driver      Driver
	mu          sync.Mutex
	lastSync    time.Time
	backoff     time.Duration
	nextAttempt time.Time
}

type event struct {
	inv      domain.CryptoInvoice
	credited bool
}

// NewService wires the receiver. Every configured chain needs a driver.
func NewService(settings Settings, st store.CryptoPayStore, drivers []Driver, opts ...Option) (*Service, error) {
	s := &Service{
		store:     st,
		events:    make(chan event, 256),
		reload:    make(chan struct{}, 1),
		npWake:    make(chan struct{}, 1),
		syncLocks: map[string]*sync.Mutex{},
		log:       zap.NewNop(),
		now:       time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	state, err := s.newState(settings, drivers)
	if err != nil {
		return nil, err
	}
	s.cur.Store(state)
	return s, nil
}

func (s *Service) newState(settings Settings, drivers []Driver) (*runtimeState, error) {
	st := &runtimeState{settings: settings, chains: map[string]*chainRuntime{}, rates: s.customRates}
	if st.rates == nil {
		st.rates = FixedRatesFromCoins(settings.Coins)
	}
	if !settings.Enabled {
		return st, nil
	}
	if s.store == nil {
		return nil, errors.New("cryptopay: store is required")
	}
	byKey := map[string]Driver{}
	for _, d := range drivers {
		byKey[d.Chain().Key] = d
	}
	for _, c := range settings.Chains {
		d := byKey[c.Key]
		if d == nil {
			return nil, fmt.Errorf("cryptopay: no driver for chain %s", c.Key)
		}
		st.chains[c.Key] = &chainRuntime{cfg: c, driver: d}
		st.order = append(st.order, c.Key)
	}
	return st, nil
}

// state is the active configuration snapshot.
func (s *Service) state() *runtimeState { return s.cur.Load() }

// Reconfigure switches the receiver to settings without a restart: it
// builds the new drivers, swaps the configuration in one step and makes
// the watcher restart its loop with it (a pass already running finishes on
// the old snapshot first). Invoices keep their own address, key id,
// confirmations and explorer links, so open invoices of an older
// configuration are still watched as long as their chain stays configured.
func (s *Service) Reconfigure(settings Settings) error {
	if s == nil {
		return errors.New("cryptopay: no service")
	}
	var drivers []Driver
	if settings.Enabled {
		if s.driverFactory == nil {
			return errors.New("cryptopay: no driver factory, settings cannot change at runtime")
		}
		var err error
		if drivers, err = s.driverFactory(settings); err != nil {
			return err
		}
	}
	st, err := s.newState(settings, drivers)
	if err != nil {
		return err
	}
	s.cur.Store(st)
	select {
	case s.reload <- struct{}{}:
	default:
	}
	return nil
}

// BuildDrivers runs the driver factory for settings without applying them
// (validation and RPC probes before a settings change is saved).
func (s *Service) BuildDrivers(settings Settings) ([]Driver, error) {
	if !settings.Enabled {
		return nil, nil
	}
	if s.driverFactory == nil {
		return nil, errors.New("cryptopay: no driver factory")
	}
	return s.driverFactory(settings)
}

// Settings returns the active settings.
func (s *Service) Settings() Settings {
	if s == nil {
		return Settings{}
	}
	return s.state().settings
}

// Enabled reports whether the feature is on: the server wallet receiver
// is enabled, or app checkouts are paid through a hosted provider
// (provider.go).
func (s *Service) Enabled() bool {
	return s != nil && (s.state().settings.Enabled || s.npActive() != nil)
}

// hotEnabled reports whether the server wallet receiver (chains, coins,
// deposit addresses) is on, whatever the hosted provider does.
func (s *Service) hotEnabled() bool { return s != nil && s.state().settings.Enabled }

// Testnet reports whether payments are test payments: the NOWPayments
// sandbox when app checkouts use it, else every configured chain is a
// testnet.
func (s *Service) Testnet() bool {
	if rt := s.npActive(); rt != nil {
		return rt.sandbox
	}
	return s != nil && s.state().settings.Enabled && s.state().settings.Testnet()
}

// Packages returns the Stars packages app checkouts sell: the apps' Top Up
// and Gift Stars options, the payment form checks and the checkout all use
// this one list. While NOWPayments takes app checkouts, it is shaped by
// NOWPayments' minimum payment (npPayable: packages below it left out, a
// minimum package added), and it is NOWPayments' own list (checkoutPkg),
// whether or not the server wallet is also configured. @premiumbot sells
// this list through NOWPayments too, and WalletPackages only while the
// server wallet takes the payments.
func (s *Service) Packages() []Package {
	if s == nil {
		return nil
	}
	if rt := s.npActive(); rt != nil {
		return s.npPayable(append([]Package(nil), rt.packages...))
	}
	if st := s.state(); st.settings.Enabled {
		return append([]Package(nil), st.settings.Packages...)
	}
	return nil
}

// WalletPackages returns the Stars packages sold for the server wallet's own
// coins (Quote, CreateInvoice: @premiumbot's "Buy Stars"): the configured
// packages as they are. NOWPayments' minimum payment does not apply there.
func (s *Service) WalletPackages() []Package {
	if s == nil {
		return nil
	}
	if st := s.state(); st.settings.Enabled {
		return append([]Package(nil), st.settings.Packages...)
	}
	return nil
}

// Coins returns the payable coins.
func (s *Service) Coins() []Coin {
	if !s.hotEnabled() {
		return nil
	}
	return append([]Coin(nil), s.state().settings.Coins...)
}

// InvoiceTTL is how long a new invoice stays payable.
func (s *Service) InvoiceTTL() time.Duration { return s.state().settings.InvoiceTTL }

// AddNotifier wires a listener (the bot, the updates pusher), constructed
// before this service.
func (s *Service) AddNotifier(n Notifier) {
	if s == nil || n == nil {
		return
	}
	s.notifyMu.Lock()
	s.notifiers = append(s.notifiers, n)
	s.notifyMu.Unlock()
}

// SetNotifier is AddNotifier (kept for existing callers).
func (s *Service) SetNotifier(n Notifier) { s.AddNotifier(n) }

// ServerWallet is the server-held wallet (hotwallet.Manager) as the
// receiver needs it: its public key, and creating it.
type ServerWallet interface {
	// XPub is the existing wallet's account xpub ("" = none yet).
	XPub(ctx context.Context) (string, error)
	// PreviewXPub checks that a wallet can be created and returns the
	// xpub of a throw-away one (dry run); the existing one's if any.
	PreviewXPub(ctx context.Context) (string, []string, error)
	// Create makes the wallet once and returns its xpub.
	Create(ctx context.Context, actor string) (string, error)
}

// SetServerWallet wires the server wallet (before LoadOverride, which
// reads its key).
func (s *Service) SetServerWallet(w ServerWallet) {
	if s == nil {
		return
	}
	s.cfgMu.Lock()
	s.serverWallet = w
	s.cfgMu.Unlock()
}

// HasServerWallet reports whether the server's own wallet is the receiving
// key.
func (s *Service) HasServerWallet() bool {
	if s == nil {
		return false
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.hotXPub != ""
}

func (st *runtimeState) pkg(stars int64) (Package, bool) {
	for _, p := range st.settings.Packages {
		if p.Stars == stars {
			return p, true
		}
	}
	return Package{}, false
}

func (st *runtimeState) coin(key string) (Coin, bool) {
	for _, c := range st.settings.Coins {
		if c.Asset.Key() == key {
			return c, true
		}
	}
	return Coin{}, false
}

// Quote is a package priced in a coin.
type Quote struct {
	Package   Package
	Coin      Coin
	Rate      *big.Rat
	AmountRaw *big.Int
}

// Amount formats the quoted amount ("0.002997").
func (q Quote) Amount() string { return FormatAmount(q.AmountRaw, q.Coin.Asset.Decimals) }

// Quote prices a package in a coin at the current rate.
func (s *Service) Quote(ctx context.Context, stars int64, coinKey string) (Quote, error) {
	if !s.hotEnabled() {
		return Quote{}, ErrDisabled
	}
	return s.quote(ctx, s.state(), stars, coinKey)
}

func (s *Service) quote(ctx context.Context, st *runtimeState, stars int64, coinKey string) (Quote, error) {
	if !st.settings.Enabled {
		return Quote{}, ErrDisabled
	}
	p, ok := st.pkg(stars)
	if !ok {
		return Quote{}, ErrUnknownPackage
	}
	c, ok := st.coin(coinKey)
	if !ok {
		return Quote{}, ErrUnknownCoin
	}
	rate, err := st.rates.USDRate(ctx, c.Asset)
	if err != nil {
		return Quote{}, err
	}
	amount, err := QuoteAmount(p.USDCents, rate, c.Asset)
	if err != nil {
		return Quote{}, err
	}
	return Quote{Package: p, Coin: c, Rate: rate, AmountRaw: amount}, nil
}

// CreateInvoice opens an invoice for one package in one coin: it locks the
// rate, allocates the next derivation index and derives the address.
//
// While NOWPayments takes the payments (CheckoutProvider) nothing is sold
// for the server wallet's coins: ErrDisabled.
func (s *Service) CreateInvoice(ctx context.Context, userID, stars int64, coinKey string) (domain.CryptoInvoice, error) {
	if s.npActive() != nil {
		return domain.CryptoInvoice{}, ErrDisabled
	}
	return s.CreateInvoiceFor(ctx, InvoiceRequest{UserID: userID, Stars: stars, CoinKey: coinKey})
}

// InvoiceRequest is a new invoice.
type InvoiceRequest struct {
	UserID int64 // the buyer
	// RecipientUserID gets the Stars of a gift (0 = the buyer).
	RecipientUserID int64
	Stars           int64
	CoinKey         string
	// CheckoutID: the app checkout the invoice is created from ("" = bot).
	CheckoutID string
}

// CreateInvoiceFor is CreateInvoice with a gift recipient and checkout.
func (s *Service) CreateInvoiceFor(ctx context.Context, req InvoiceRequest) (domain.CryptoInvoice, error) {
	if !s.hotEnabled() {
		return domain.CryptoInvoice{}, ErrDisabled
	}
	userID, stars, coinKey := req.UserID, req.Stars, req.CoinKey
	if userID <= 0 || req.RecipientUserID < 0 {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	recipient := req.RecipientUserID
	if recipient == userID {
		recipient = 0
	}
	st := s.state()
	q, err := s.quote(ctx, st, stars, coinKey)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	ch := st.chains[q.Coin.Asset.Chain]
	if ch == nil {
		return domain.CryptoInvoice{}, ErrUnknownCoin
	}
	now := s.now()
	open, err := s.store.CountOpenInvoices(ctx, userID, now)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	if open >= MaxOpenInvoicesPerUser {
		return domain.CryptoInvoice{}, ErrTooManyOpenInvoices
	}
	head, err := ch.driver.Head(ctx)
	if err != nil {
		s.log.Warn("cryptopay: chain head for a new invoice", zap.String("chain", ch.cfg.Key), zap.Error(err))
		return domain.CryptoInvoice{}, ErrChainUnavailable
	}
	var (
		index int64
		addr  string
	)
	for attempt := 0; ; attempt++ {
		index, err = s.store.AllocateDerivationIndex(ctx, st.settings.KeyID)
		if err != nil {
			return domain.CryptoInvoice{}, err
		}
		if index < 0 || index >= int64(hdkey.HardenedOffset) {
			return domain.CryptoInvoice{}, errors.New("cryptopay: derivation index space exhausted")
		}
		addr, err = ch.driver.DeriveAddress(uint32(index))
		if err == nil {
			break
		}
		if !errors.Is(err, hdkey.ErrInvalidChild) || attempt >= 3 {
			return domain.CryptoInvoice{}, err
		}
	}
	start := head - startHeightMargin
	if start < 0 {
		start = 0
	}
	inv := domain.CryptoInvoice{
		UserID:             userID,
		RecipientUserID:    recipient,
		CheckoutID:         req.CheckoutID,
		Chain:              q.Coin.Asset.Chain,
		Asset:              q.Coin.Asset.Symbol,
		AssetContract:      q.Coin.Asset.Contract,
		Decimals:           q.Coin.Asset.Decimals,
		KeyID:              st.settings.KeyID,
		DerivationIndex:    index,
		Address:            addr,
		Stars:              q.Package.Stars,
		USDCents:           q.Package.USDCents,
		RateUSD:            RateString(q.Rate),
		AmountRaw:          q.AmountRaw.String(),
		ReceivedRaw:        "0",
		ConfirmedRaw:       "0",
		SurplusRaw:         "0",
		SurplusResolvedRaw: "0",
		Confirmations:      ch.cfg.Confirmations,
		Status:             domain.CryptoInvoicePending,
		StartHeight:        start,
		TxURLTemplate:      ch.cfg.TxURLTemplate(),
		AddressURLTemplate: ch.cfg.AddressURLTemplate(),
		CreatedAt:          now,
		ExpiresAt:          now.Add(st.settings.InvoiceTTL),
		UpdatedAt:          now,
	}
	created, err := s.store.CreateInvoice(ctx, inv)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	s.log.Info("cryptopay: invoice created", zap.Int64("invoice_id", created.ID), zap.Int64("user_id", userID), zap.Int64("recipient_id", recipient),
		zap.String("coin", q.Coin.Asset.Key()), zap.Int64("stars", stars), zap.Int64("index", index))
	return created, nil
}

// Invoice loads one invoice.
func (s *Service) Invoice(ctx context.Context, id int64) (domain.CryptoInvoice, bool, error) {
	if !s.Enabled() {
		return domain.CryptoInvoice{}, false, ErrDisabled
	}
	return s.store.GetInvoice(ctx, id)
}

// SetInvoiceMessage records the bot message that shows the invoice.
func (s *Service) SetInvoiceMessage(ctx context.Context, id int64, messageID int) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	return s.store.SetInvoiceMessage(ctx, id, messageID)
}

// PaymentURI is the wallet link for an invoice's remaining amount.
func (s *Service) PaymentURI(inv domain.CryptoInvoice) string {
	ch := s.state().chains[inv.Chain]
	if ch == nil {
		return ""
	}
	amount := ParseRaw(inv.AmountRaw)
	if rem := new(big.Int).Sub(amount, ParseRaw(inv.ReceivedRaw)); rem.Sign() > 0 && rem.Cmp(amount) < 0 {
		amount = rem
	}
	return ch.driver.PaymentURI(invoiceAsset(inv), inv.Address, amount)
}

func invoiceAsset(inv domain.CryptoInvoice) Asset {
	return Asset{Chain: inv.Chain, Symbol: inv.Asset, Decimals: inv.Decimals, Contract: inv.AssetContract}
}

// InvoiceView is what the bot shows for an invoice.
type InvoiceView struct {
	Invoice    domain.CryptoInvoice
	ChainName  string
	Testnet    bool
	USD        string
	Amount     string
	Received   string
	Remaining  string // "" when nothing is missing
	Surplus    string // "" when nothing was overpaid
	PaymentURI string
	// Confirmations is the lowest depth among the counted, not yet
	// confirmed payments (the "k" of "k/N"); Required is N.
	Confirmations int64
	Required      int
	TxHash        string
	TxURL         string
}

// View builds the invoice's display data (loading its payments).
func (s *Service) View(ctx context.Context, inv domain.CryptoInvoice) (InvoiceView, error) {
	if !s.Enabled() {
		return InvoiceView{}, ErrDisabled
	}
	v := InvoiceView{
		Invoice:  inv,
		USD:      FormatUSD(inv.USDCents),
		Amount:   FormatRaw(inv.AmountRaw, inv.Decimals),
		Received: FormatRaw(inv.ReceivedRaw, inv.Decimals),
		Required: inv.Confirmations,
	}
	if ch := s.state().chains[inv.Chain]; ch != nil {
		v.ChainName, v.Testnet = ch.cfg.Name, ch.cfg.Testnet
	} else {
		v.ChainName = inv.Chain
	}
	amount, received := ParseRaw(inv.AmountRaw), ParseRaw(inv.ReceivedRaw)
	if rem := new(big.Int).Sub(amount, received); rem.Sign() > 0 && received.Sign() > 0 {
		v.Remaining = FormatAmount(rem, inv.Decimals)
	}
	if sur := ParseRaw(inv.SurplusRaw); sur.Sign() > 0 {
		v.Surplus = FormatAmount(sur, inv.Decimals)
	}
	v.PaymentURI = s.PaymentURI(inv)
	payments, err := s.store.ListPayments(ctx, []int64{inv.ID})
	if err != nil {
		return InvoiceView{}, err
	}
	v.Confirmations = -1
	var latest domain.CryptoPayment
	for _, p := range payments[inv.ID] {
		if p.Status == domain.CryptoPaymentSeen && (v.Confirmations < 0 || p.Confirmations < v.Confirmations) {
			v.Confirmations = p.Confirmations
		}
		if (p.Status == domain.CryptoPaymentSeen || p.Status == domain.CryptoPaymentConfirmed) && !p.FirstSeenAt.Before(latest.FirstSeenAt) {
			latest = p
		}
	}
	if v.Confirmations < 0 {
		v.Confirmations = 0
	}
	v.TxHash = inv.CreditTxHash
	if v.TxHash == "" {
		v.TxHash = latest.TxHash
	}
	if v.TxHash != "" && inv.TxURLTemplate != "" {
		v.TxURL = strings.ReplaceAll(inv.TxURLTemplate, "{tx}", v.TxHash)
	}
	return v, nil
}

// CheckNow runs one watcher pass for the invoice's chain right away (the
// bot's "Check payment" button; a pass that ran moments ago is reused) and
// returns the invoice as it stands afterwards.
func (s *Service) CheckNow(ctx context.Context, id int64) (domain.CryptoInvoice, error) {
	if !s.Enabled() {
		return domain.CryptoInvoice{}, ErrDisabled
	}
	inv, ok, err := s.store.GetInvoice(ctx, id)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	if !ok {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	if inv.Provider == ProviderNowPayments {
		return s.npCheckNow(ctx, inv)
	}
	st := s.state()
	ch := st.chains[inv.Chain]
	if ch == nil {
		return inv, nil
	}
	ch.mu.Lock()
	fresh := s.now().Sub(ch.lastSync) < checkNowMinInterval
	ch.mu.Unlock()
	if !fresh {
		if err := s.syncChain(ctx, st, ch); err != nil {
			s.log.Debug("cryptopay: check now", zap.String("chain", ch.cfg.Key), zap.Error(err))
		}
	}
	inv, ok, err = s.store.GetInvoice(ctx, id)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	if !ok {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	return inv, nil
}

// AdminCredit credits an invoice's Stars by hand (a stuck payment, an
// underpaid or expired invoice the operator accepts). Idempotent: an
// already credited invoice is returned unchanged with Credited=false.
func (s *Service) AdminCredit(ctx context.Context, id int64, actor, note string) (domain.CryptoCreditResult, error) {
	if !s.Enabled() {
		return domain.CryptoCreditResult{}, ErrDisabled
	}
	inv, ok, err := s.store.GetInvoice(ctx, id)
	if err != nil {
		return domain.CryptoCreditResult{}, err
	}
	if !ok {
		return domain.CryptoCreditResult{}, domain.ErrCryptoInvoiceNotFound
	}
	if inv.Status.Credited() {
		return domain.CryptoCreditResult{Invoice: inv}, nil
	}
	if inv.UserID <= 0 {
		return domain.CryptoCreditResult{}, domain.ErrCryptoInvoiceOwnerGone
	}
	payments, err := s.store.ListPayments(ctx, []int64{id})
	if err != nil {
		return domain.CryptoCreditResult{}, err
	}
	sum := sumPayments(payments[id])
	if inv.Provider != "" {
		// A hosted-provider invoice has no chain payments: the operator
		// credits the provider payment it decided on (e.g. partially paid).
		sum.lastTx = inv.ProviderPaymentID
	}
	status := domain.CryptoInvoiceCredited
	surplus := new(big.Int).Sub(sum.confirmed, ParseRaw(inv.AmountRaw))
	if surplus.Sign() > 0 {
		status = domain.CryptoInvoiceOverpaid
	} else {
		surplus.SetInt64(0)
	}
	res, err := s.store.CreditInvoice(ctx, domain.CryptoCreditRequest{
		InvoiceID:    id,
		TxHash:       sum.lastTx,
		Actor:        "admin:" + actor,
		Status:       status,
		ReceivedRaw:  sum.received.String(),
		ConfirmedRaw: sum.confirmed.String(),
		SurplusRaw:   surplus.String(),
		Late:         inv.Late,
		Title:        "Crypto purchase",
		Description:  creditDescription(inv, sum.lastTx) + " · manual",
		Note:         note,
		Date:         s.now(),
	})
	if err != nil {
		return domain.CryptoCreditResult{}, err
	}
	if res.Credited {
		s.log.Info("cryptopay: invoice credited by admin", zap.Int64("invoice_id", id), zap.String("actor", actor))
		s.emit(ctx, []event{{inv: res.Invoice, credited: true}})
	}
	return res, nil
}

// AdminResolve marks an invoice handled without crediting Stars: the surplus
// of an overpaid invoice was dealt with out of band, or the Stars were
// already given some other way.
func (s *Service) AdminResolve(ctx context.Context, id int64, actor, note string) (domain.CryptoInvoice, error) {
	if !s.Enabled() {
		return domain.CryptoInvoice{}, ErrDisabled
	}
	inv, err := s.store.ResolveInvoice(ctx, domain.CryptoResolveRequest{InvoiceID: id, Actor: "admin:" + actor, Note: note, Date: s.now()})
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	s.emit(ctx, []event{{inv: inv}})
	return inv, nil
}

func creditDescription(inv domain.CryptoInvoice, tx string) string {
	d := fmt.Sprintf("%d Stars · %s %s (%s) · invoice #%d", inv.Stars, FormatRaw(inv.AmountRaw, inv.Decimals), inv.Asset, inv.Chain, inv.ID)
	if tx != "" {
		d += " · tx " + tx
	}
	return d
}

// emit hands events to the notifier: through the Run loop's dispatcher when
// it is running (never under a caller's lock), synchronously otherwise.
func (s *Service) emit(ctx context.Context, evs []event) {
	if len(evs) == 0 {
		return
	}
	if s.running.Load() {
		for _, e := range evs {
			select {
			case s.events <- e:
			case <-ctx.Done():
				return
			}
		}
		return
	}
	s.dispatch(ctx, evs)
}

func (s *Service) dispatch(ctx context.Context, evs []event) {
	s.notifyMu.RLock()
	ns := append([]Notifier(nil), s.notifiers...)
	s.notifyMu.RUnlock()
	for _, e := range evs {
		for _, n := range ns {
			if e.credited {
				n.CryptoInvoiceCredited(ctx, e.inv)
			} else {
				n.CryptoInvoiceChanged(ctx, e.inv)
			}
		}
	}
}
