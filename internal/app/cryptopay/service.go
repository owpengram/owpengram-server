// Package cryptopay sells Stars for crypto through NOWPayments, a hosted
// payment processor (provider.go): the apps' Top Up and Gift Stars screens
// open the server's checkout page (checkout.go), which hands the buyer to
// NOWPayments' invoice page; @premiumbot sells the same packages. The
// server credits an invoice's Stars through the Stars ledger exactly once,
// when NOWPayments reports a finished payment for its full USD price (signed
// IPN, the buyer's return URL, or the poller).
//
// There are no user crypto balances, withdrawals or transfers, and the
// server holds no coins: NOWPayments pays out to the operator's own wallet.
// Everything is configured in the admin panel (Economy > Payments).
//
// The server's self-hosted receiver (its own wallet, deposit addresses and
// chain watchers) was removed. Its invoices stay in the database: they are
// listed in the admin panel, render as closed, and can still be credited or
// resolved by hand there.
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

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// MaxOpenInvoicesPerUser bounds how many unpaid, unexpired invoices one
// account may hold.
const MaxOpenInvoicesPerUser = 3

var (
	ErrDisabled            = errors.New("crypto payments are disabled")
	ErrUnknownPackage      = errors.New("unknown Stars package")
	ErrUnknownCoin         = errors.New("unknown coin")
	ErrTooManyOpenInvoices = errors.New("too many open crypto invoices")
)

// Notifier is told about invoice changes the user should see (the
// @premiumbot invoice message, the apps' balance). Calls arrive on the
// service's own goroutine, never while the service holds a lock.
type Notifier interface {
	// CryptoInvoiceChanged: the status or the payment summary changed.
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

// Service is the crypto payment service.
type Service struct {
	store store.CryptoPayStore
	log   *zap.Logger
	now   func() time.Time

	// cfgMu serialises settings changes (runtime_settings.go, provider.go).
	cfgMu sync.Mutex
	// startupProblems: configuration problems found while the server loaded
	// its configuration (shown in the admin panel).
	startupProblems []string
	// override is the admin panel's settings row (the Stars packages);
	// applyErr the problems of the last load, for the panel.
	override domain.CryptoPaySettingsOverride
	applyErr string

	notifyMu  sync.RWMutex
	notifiers []Notifier
	events    chan event
	running   atomic.Bool

	// NOWPayments (provider.go). np is the active configuration; the rest is
	// guarded by cfgMu: the provider settings row, their apply problems, the
	// opened credentials (never logged), the checkout origin and the
	// credential sealer.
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

type event struct {
	inv      domain.CryptoInvoice
	credited bool
}

// NewService wires the service. It starts off: LoadOverride applies the
// settings saved in the admin panel.
func NewService(st store.CryptoPayStore, opts ...Option) *Service {
	s := &Service{
		store:  st,
		events: make(chan event, 256),
		npWake: make(chan struct{}, 1),
		log:    zap.NewNop(),
		now:    time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	s.np.Store(&npRuntime{})
	return s
}

// Enabled reports whether payments are available: at least one provider is
// switched on and can take payments (methods.go).
func (s *Service) Enabled() bool { return len(s.CheckoutMethods()) > 0 }

// Testnet reports whether payments are test payments: every method the
// checkout offers is in its provider's test mode.
func (s *Service) Testnet() bool {
	methods := s.CheckoutMethods()
	if len(methods) == 0 {
		return false
	}
	for _, m := range methods {
		if !m.TestMode {
			return false
		}
	}
	return true
}

// Packages returns the Stars packages on sale: the apps' Top Up and Gift
// Stars options, the payment form checks, the checkout and @premiumbot all
// use this one list. It is shaped by NOWPayments' minimum payment
// (npPayable: packages below it left out, a minimum package added).
func (s *Service) Packages() []Package {
	if rt := s.npActive(); rt != nil {
		return s.npPayable(append([]Package(nil), rt.packages...))
	}
	return nil
}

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

// Invoice loads one invoice.
func (s *Service) Invoice(ctx context.Context, id int64) (domain.CryptoInvoice, bool, error) {
	if s == nil || s.store == nil {
		return domain.CryptoInvoice{}, false, ErrDisabled
	}
	return s.store.GetInvoice(ctx, id)
}

// SetInvoiceMessage records the bot message that shows the invoice.
func (s *Service) SetInvoiceMessage(ctx context.Context, id int64, messageID int) error {
	if s == nil || s.store == nil {
		return ErrDisabled
	}
	return s.store.SetInvoiceMessage(ctx, id, messageID)
}

// InvoiceView is what the bot shows for an invoice.
type InvoiceView struct {
	Invoice domain.CryptoInvoice
	// ChainName is the network of a removed server-wallet invoice (its chain
	// key); "" for a NOWPayments invoice.
	ChainName string
	USD       string
	// Amount, Received and Surplus are a server-wallet invoice's amounts in
	// its coin.
	Amount   string
	Received string
	Surplus  string // "" when nothing was overpaid
	TxHash   string
	TxURL    string
}

// Legacy reports whether the invoice was created by the removed server
// wallet (paid to a deposit address of the server).
func (v InvoiceView) Legacy() bool { return v.Invoice.Provider == "" }

// View builds the invoice's display data.
func (s *Service) View(_ context.Context, inv domain.CryptoInvoice) (InvoiceView, error) {
	v := InvoiceView{
		Invoice:  inv,
		USD:      FormatUSD(inv.USDCents),
		Amount:   FormatRaw(inv.AmountRaw, inv.Decimals),
		Received: FormatRaw(inv.ReceivedRaw, inv.Decimals),
		TxHash:   inv.CreditTxHash,
	}
	if inv.Provider == "" {
		v.ChainName = inv.Chain
	}
	if sur := ParseRaw(inv.SurplusRaw); sur.Sign() > 0 {
		v.Surplus = FormatAmount(sur, inv.Decimals)
	}
	if v.TxHash != "" && inv.TxURLTemplate != "" {
		v.TxURL = strings.ReplaceAll(inv.TxURLTemplate, "{tx}", v.TxHash)
	}
	return v, nil
}

// CheckNow reads a provider invoice's known payments right away (the bot's
// "Check payment" button and the checkout page's "I have paid"; a check
// made moments ago is reused) and returns the invoice as it stands
// afterwards. It works while the invoice's provider is switched off too: a
// payment already started there still completes. A server-wallet invoice
// is returned as it is: nothing watches the chains any more.
func (s *Service) CheckNow(ctx context.Context, id int64) (domain.CryptoInvoice, error) {
	if s == nil || s.store == nil {
		return domain.CryptoInvoice{}, ErrDisabled
	}
	inv, ok, err := s.store.GetInvoice(ctx, id)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	if !ok {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	if p, ok := providerByID(inv.Provider); ok && inv.Provider != "" {
		return p.checkNow(ctx, s, inv)
	}
	return inv, nil
}

// AdminCredit credits an invoice's Stars by hand (a stuck payment, an
// underpaid or expired invoice the operator accepts, an invoice of the
// removed server wallet). Idempotent: an already credited invoice is
// returned unchanged with Credited=false. It works while crypto payments
// are off too.
func (s *Service) AdminCredit(ctx context.Context, id int64, actor, note string) (domain.CryptoCreditResult, error) {
	if s == nil || s.store == nil {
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
	sum := paymentSums{received: new(big.Int), confirmed: new(big.Int)}
	if inv.Provider != "" {
		// A provider invoice has no chain payments: the operator credits the
		// provider payment it decided on (e.g. partially paid).
		sum.lastTx = inv.ProviderPaymentID
	} else {
		// A server-wallet invoice: the transfers its watcher recorded.
		payments, err := s.store.ListPayments(ctx, []int64{id})
		if err != nil {
			return domain.CryptoCreditResult{}, err
		}
		sum = sumPayments(payments[id])
		if len(payments[id]) == 0 {
			// None recorded: the amounts the invoice already shows.
			sum.received, sum.confirmed = ParseRaw(inv.ReceivedRaw), ParseRaw(inv.ConfirmedRaw)
		}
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
// already given some other way. It works while crypto payments are off too.
func (s *Service) AdminResolve(ctx context.Context, id int64, actor, note string) (domain.CryptoInvoice, error) {
	if s == nil || s.store == nil {
		return domain.CryptoInvoice{}, ErrDisabled
	}
	inv, err := s.store.ResolveInvoice(ctx, domain.CryptoResolveRequest{InvoiceID: id, Actor: "admin:" + actor, Note: note, Date: s.now()})
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	s.emit(ctx, []event{{inv: inv}})
	return inv, nil
}

// paymentSums adds up the transfers the removed watcher recorded for a
// server-wallet invoice.
type paymentSums struct {
	received  *big.Int // seen + confirmed
	confirmed *big.Int
	lastTx    string // the most recently first-seen confirmed payment
	lastSeen  time.Time
}

func sumPayments(ps []domain.CryptoPayment) paymentSums {
	out := paymentSums{received: new(big.Int), confirmed: new(big.Int)}
	for _, p := range ps {
		if p.Status != domain.CryptoPaymentSeen && p.Status != domain.CryptoPaymentConfirmed {
			continue
		}
		amt := ParseRaw(p.AmountRaw)
		out.received.Add(out.received, amt)
		if p.Status == domain.CryptoPaymentConfirmed {
			out.confirmed.Add(out.confirmed, amt)
			if !p.FirstSeenAt.Before(out.lastSeen) {
				out.lastSeen, out.lastTx = p.FirstSeenAt, p.TxHash
			}
		}
	}
	return out
}

func creditDescription(inv domain.CryptoInvoice, tx string) string {
	d := fmt.Sprintf("%d Stars · %s %s (%s) · invoice #%d", inv.Stars, FormatRaw(inv.AmountRaw, inv.Decimals), inv.Asset, inv.Chain, inv.ID)
	if tx != "" {
		d += " · tx " + tx
	}
	return d
}

// Run runs the NOWPayments poller, the minimum payment check and the
// notifier dispatcher until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if s == nil {
		return
	}
	s.running.Store(true)
	defer s.running.Store(false)
	go s.dispatchLoop(ctx)
	go s.npMinimumLoop(ctx)
	s.npLoop(ctx)
}

func (s *Service) dispatchLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-s.events:
			dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			s.dispatch(dctx, []event{e})
			cancel()
		}
	}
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
