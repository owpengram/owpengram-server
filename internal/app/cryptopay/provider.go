package cryptopay

// The payment processor: NOWPayments.
//
// Every crypto payment goes through NOWPayments' hosted invoice page: the
// buyer picks the coin there and NOWPayments pays out to the operator's own
// wallet. The admin panel turns it on and off (Economy > Payments);
// the NOWPayments API key and IPN secret are sealed with the credentials
// key (package credkey, TELESRV_CRYPTOPAY_WALLET_KEY).
//
//	checkout page /pay/<token>  --POST /invoice {"coin":"nowpayments"}-->
//	  our invoice (Provider nowpayments, amount in USD cents)
//	  + POST /v1/invoice at NOWPayments (order_id "owpg-<our id>",
//	    ipn_callback_url <checkout base>/pay/nowpayments/ipn,
//	    success/cancel/partially_paid URL back to /pay/<token>)
//	  --> the page navigates to the invoice_url; the buyer picks any coin
//	NOWPayments --POST signed IPN--> /pay/nowpayments/ipn
//	  verify x-nowpayments-sig, map order_id + invoice_id to our invoice,
//	  record the payment, read it back with GET /v1/payment/{id}, and credit
//	  the Stars exactly once (store CreditInvoice, through the ledger) when
//	  a full (non-repeated) payment is "finished" for the invoice's USD price
//	the buyer's return to /pay/<token>/done?NP_id=<payment id> (NOWPayments
//	  appends the id to the success/cancel/partially_paid URL): the payment
//	  is read with GET /v1/payment/{id}, must carry the order id of one of
//	  the checkout's invoices, and is recorded and settled like a read-back
//	  IPN (CheckoutProviderReturn)
//	a poller re-reads every known, unsettled payment (a missed IPN loses
//	  nothing once NOWPayments told us the payment id), and expires
//	  invoices nobody paid
//
// The payment id is learnt only from the IPN, the return URL, or the admin's
// "Check NOWPayments payment" (ReconcileProviderPayment, id from the
// NOWPayments dashboard). The poller cannot discover a payment of an invoice
// on its own: the API's only payment list (GET /v1/payment/?invoiceId=...)
// needs a JWT from POST /v1/auth with the account's email and password,
// which the server deliberately does not hold; there is no API-key-only
// lookup by invoice or order id.
//
// Only "finished" credits. confirming/confirmed/sending are in progress
// (NOWPayments can still end them as partially_paid or failed);
// partially_paid (after NOWPayments' own payment covering) and repeated
// deposits are left to the operator (status underpaid/paid: "needs
// attention" in the admin list, credited by hand).
//
// A configuration problem never stops the server: crypto payments are then
// off, with an ERROR log line and the reason in the admin panel.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay/nowpayments"
	"telesrv/internal/branding"
	"telesrv/internal/domain"
	"telesrv/internal/links"
	"telesrv/internal/store"
)

// ProviderNowPayments is NOWPayments' provider id (CryptoPayProviderSettings
// .Provider lists the enabled ones). ProviderOff is the legacy "everything
// off" value of ProviderChange.Provider and of ProviderView.Provider. (A
// stored "hotwallet", the removed server wallet, is ignored.)
const (
	ProviderNowPayments = domain.CryptoProviderNowPayments
	ProviderOff         = "off"
)

// CheckoutCoinNowPayments is the checkout method id of NOWPayments (the
// "coin" the checkout page asks for; the buyer picks the real coin on its
// page). Every method id is its provider's id.
const CheckoutCoinNowPayments = "nowpayments"

// NowPaymentsIPNPath is the IPN callback path on the checkout origin.
const NowPaymentsIPNPath = "/pay/nowpayments/ipn"

const (
	npKeyID             = "nowpayments"
	npSecretAPIKey      = "nowpayments-api-key"
	npSecretIPN         = "nowpayments-ipn-secret"
	npOrderPrefix       = "owpg-"
	npPollInterval      = time.Minute
	npPollIdleInterval  = 10 * time.Minute // payments untouched for an hour
	npPollWindow        = 8 * 24 * time.Hour
	npPollBatch         = 200
	npCheckNowMin       = 10 * time.Second
	npActorIPN          = "nowpayments"
	npInvoiceTTL        = 24 * time.Hour
	npDescriptionMaxLen = 100
)

var (
	// ErrProviderUnavailable: the payment provider could not be reached or
	// refused the request.
	ErrProviderUnavailable = errors.New("the payment provider is not reachable right now")
	// ErrIPNNotConfigured: an IPN arrived but no IPN secret is configured.
	ErrIPNNotConfigured = errors.New("NOWPayments IPN: not configured on this server")
)

// SecretSealer seals the provider's credentials with the credentials key
// (credkey.Vault).
type SecretSealer interface {
	SealSecret(label, plaintext string) ([]byte, string, error)
	OpenSecret(label string, sealed []byte, keyCheck string) (string, error)
}

// npRuntime is one immutable NOWPayments configuration.
type npRuntime struct {
	selected   bool // app checkouts are paid through NOWPayments
	apiKey     string
	ipnSecret  string
	sandbox    bool
	client     *nowpayments.Client
	packages   []Package
	invoiceTTL time.Duration
	base       string // checkout origin
	// feePaidByUser: invoices ask the buyer to pay NOWPayments' fees
	// (is_fee_paid_by_user), and the minimum is measured that way.
	feePaidByUser bool
	payout        string // the payout currency setting ("" = npDefaultPayout)
}

// payoutCurrency is the payout currency the minimum payment is measured for.
func (r *npRuntime) payoutCurrency() string {
	if r == nil || r.payout == "" {
		return npDefaultPayout
	}
	return r.payout
}

func (r *npRuntime) usable() bool {
	return r != nil && r.apiKey != "" && r.ipnSecret != ""
}

// WithNowPaymentsAPI points the NOWPayments client at baseURL with hc
// (tests: an httptest server; "" = production or sandbox by the setting).
func WithNowPaymentsAPI(baseURL string, hc *http.Client) Option {
	return func(s *Service) {
		s.npBaseURL = strings.TrimSpace(baseURL)
		s.npHTTP = hc
	}
}

// SetCheckoutBaseURL sets the origin of the checkout page (the IPN callback
// and the provider's return URLs are built on it). Call before LoadOverride.
func (s *Service) SetCheckoutBaseURL(base string) {
	if s == nil {
		return
	}
	s.cfgMu.Lock()
	s.checkoutBase = strings.TrimRight(strings.TrimSpace(base), "/")
	s.cfgMu.Unlock()
}

// SetSecretSealer wires the sealer of the provider credentials (before
// LoadOverride).
func (s *Service) SetSecretSealer(sealer SecretSealer) {
	if s == nil {
		return
	}
	s.cfgMu.Lock()
	s.sealer = sealer
	s.cfgMu.Unlock()
}

func (s *Service) providerStore() store.CryptoPayProviderStore {
	if s == nil || s.store == nil {
		return nil
	}
	ps, _ := s.store.(store.CryptoPayProviderStore)
	return ps
}

func (s *Service) npClientFor(rt *npRuntime, sandbox bool) *nowpayments.Client {
	if rt == nil {
		return nil
	}
	if sandbox == rt.sandbox && rt.client != nil {
		return rt.client
	}
	return nowpayments.NewClient(s.npBase(sandbox), rt.apiKey, s.npHTTP)
}

func (s *Service) npBase(sandbox bool) string {
	if s.npBaseURL != "" {
		return s.npBaseURL
	}
	if sandbox {
		return nowpayments.SandboxBaseURL
	}
	return nowpayments.ProductionBaseURL
}

// npActive is the NOWPayments configuration when app checkouts use it and
// it can take payments, else nil.
func (s *Service) npActive() *npRuntime {
	if s == nil {
		return nil
	}
	rt := s.np.Load()
	if rt == nil || !rt.selected || !rt.usable() || len(rt.packages) == 0 || rt.base == "" {
		return nil
	}
	return rt
}

// CheckoutProvider names the default checkout method: the first enabled
// provider that can take payments ("" = payments are not available).
func (s *Service) CheckoutProvider() string {
	if m := s.CheckoutMethods(); len(m) > 0 {
		return m[0].ID
	}
	return ""
}

// CoinsLabel describes what the checkout accepts, for the payment form's
// and @premiumbot's text ("" = payments are not available). It names the
// ways to pay, not the companies behind them.
func (s *Service) CoinsLabel() string {
	methods := s.CheckoutMethods()
	if len(methods) == 0 {
		return ""
	}
	if len(methods) > 1 {
		parts := make([]string, 0, len(methods))
		for _, m := range methods {
			parts = append(parts, strings.ToLower(m.Title))
		}
		return strings.Join(parts, " or ")
	}
	label := methods[0].Hint
	if label == "" {
		label = methods[0].Title
	}
	return label
}

func (s *Service) checkoutPkg(stars int64) (Package, bool) {
	if rt := s.npActive(); rt != nil {
		for _, p := range s.npPayable(rt.packages) {
			if p.Stars == stars {
				return p, true
			}
		}
	}
	return Package{}, false
}

// loadProviderLocked reads the provider settings at startup (cfgMu held).
// It never fails: problems turn the provider off and are reported.
func (s *Service) loadProviderLocked(ctx context.Context) (notes []string) {
	defer func() {
		if r := recover(); r != nil {
			// Never take the messenger down over the payment provider.
			s.npKey, s.npSecret = "", ""
			s.np.Store(&npRuntime{})
			s.providerErr = fmt.Sprintf("the payment provider settings could not be loaded: %v", r)
			s.log.Error("cryptopay: NOWPayments is off: " + s.providerErr)
			notes = []string{s.providerErr}
		}
	}()
	s.npKey, s.npSecret, s.npOpenErrs = "", "", nil
	s.provider = domain.CryptoPayProviderSettings{}
	ps := s.providerStore()
	if ps == nil {
		s.rebuildProviderLocked()
		return nil
	}
	o, err := ps.GetProviderSettings(ctx)
	if err != nil {
		s.npOpenErrs = []string{"cannot read the payment provider settings: " + err.Error()}
	} else {
		s.provider = o
		key, secret, problems := s.openProviderSecretsLocked(o)
		s.npKey, s.npSecret, s.npOpenErrs = key, secret, problems
	}
	notes = s.rebuildProviderLocked()
	for _, n := range notes {
		s.log.Error("cryptopay: NOWPayments is off: " + n + "; the messenger keeps running. Fix it in the admin panel (Economy > Payments)")
	}
	return notes
}

func (s *Service) secretSealerLocked() SecretSealer { return s.sealer }

// openProviderSecretsLocked opens the stored NOWPayments credentials.
func (s *Service) openProviderSecretsLocked(o domain.CryptoPayProviderSettings) (string, string, []string) {
	if len(o.NowPaymentsAPIKeySealed) == 0 && len(o.NowPaymentsIPNSecretSealed) == 0 {
		return "", "", nil
	}
	sealer := s.secretSealerLocked()
	if sealer == nil {
		return "", "", []string{"the credentials key (TELESRV_CRYPTOPAY_WALLET_KEY) is not available, so the NOWPayments credentials cannot be opened"}
	}
	var problems []string
	open := func(label string, sealed []byte, what string) string {
		if len(sealed) == 0 {
			return ""
		}
		v, err := sealer.OpenSecret(label, sealed, o.NowPaymentsKeyCheck)
		if err != nil {
			problems = append(problems, "the stored NOWPayments "+what+" cannot be opened ("+err.Error()+"): enter it again")
			return ""
		}
		return v
	}
	key := open(npSecretAPIKey, o.NowPaymentsAPIKeySealed, "API key")
	secret := open(npSecretIPN, o.NowPaymentsIPNSecretSealed, "IPN secret")
	return key, secret, problems
}

// rebuildProviderLocked applies the current provider settings, credentials
// and Stars packages (cfgMu held) and returns what keeps NOWPayments from
// taking payments when it is selected.
func (s *Service) rebuildProviderLocked() []string {
	o := s.provider
	rt := &npRuntime{selected: o.ProviderEnabled(ProviderNowPayments), apiKey: s.npKey, ipnSecret: s.npSecret,
		sandbox: o.NowPaymentsSandbox, base: s.checkoutBase,
		feePaidByUser: !o.NowPaymentsMerchantPaysFee, payout: o.NowPaymentsPayoutCurrency}
	rt.client = nowpayments.NewClient(s.npBase(rt.sandbox), rt.apiKey, s.npHTTP)
	problems := append([]string(nil), s.npOpenErrs...)
	pkgs, err := ParsePackages(orDefault(packagesRaw(s.override), DefaultPackages))
	if err != nil {
		problems = append(problems, err.Error())
	}
	rt.packages = pkgs
	// A NOWPayments invoice is priced in USD and the buyer may take a while
	// on its page, so ours stays open a day (a payment arriving later still
	// credits: the poller follows invoices for npPollWindow).
	rt.invoiceTTL = npInvoiceTTL
	if rt.selected {
		if rt.apiKey == "" {
			problems = append(problems, "NOWPayments is turned on but its API key is not set")
		}
		if rt.ipnSecret == "" {
			problems = append(problems, "NOWPayments is turned on but its IPN secret is not set")
		}
		if rt.base == "" {
			problems = append(problems, "the checkout page has no base URL (TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL), so NOWPayments cannot call back")
		}
	}
	s.np.Store(rt)
	s.providerErr = strings.Join(problems, "; ")
	select {
	case s.npWake <- struct{}{}:
	default:
	}
	return problems
}

// --- checkout ----------------------------------------------------------------

func npOrderID(invoiceID int64) string { return npOrderPrefix + strconv.FormatInt(invoiceID, 10) }

func parseNPOrderID(v string) (int64, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(v), npOrderPrefix)
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil && id > 0
}

// usdDecimal is cents as a plain decimal ("4.99").
func usdDecimal(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

// npPriceMatches: the payment is priced at exactly cents USD.
func npPriceMatches(amount, currency string, cents int64) bool {
	if !strings.EqualFold(strings.TrimSpace(currency), "usd") {
		return false
	}
	r, ok := new(big.Rat).SetString(strings.TrimSpace(amount))
	return ok && r.Cmp(new(big.Rat).SetFrac64(cents, 100)) == 0
}

func asciiOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x80 && unicode.IsPrint(r) {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func npInvoiceReusable(inv domain.CryptoInvoice, now time.Time) bool {
	switch inv.Status {
	case domain.CryptoInvoicePending:
		return now.Before(inv.ExpiresAt)
	case domain.CryptoInvoiceSeen, domain.CryptoInvoiceUnderpaid, domain.CryptoInvoicePaid:
		return true
	}
	return false
}

// npCheckoutInvoice is CheckoutInvoice for NOWPayments: the checkout's open
// NOWPayments invoice, or a new one (ours first, then NOWPayments', so the
// order id is known).
func (s *Service) npCheckoutInvoice(ctx context.Context, rt *npRuntime, token string, c domain.CryptoCheckout, invs []domain.CryptoInvoice) (domain.CryptoInvoice, error) {
	now := s.now()
	for i := len(invs) - 1; i >= 0; i-- {
		inv := invs[i]
		if inv.Provider != ProviderNowPayments || inv.ProviderSandbox != rt.sandbox || !npInvoiceReusable(inv, now) {
			continue
		}
		if inv.ProviderInvoiceID == "" {
			return s.npCreateRemote(ctx, rt, token, inv)
		}
		return inv, nil
	}
	if len(invs) >= MaxCheckoutInvoices {
		return domain.CryptoInvoice{}, ErrTooManyOpenInvoices
	}
	p, ok := s.checkoutPkg(c.Stars)
	if !ok || p.USDCents != c.USDCents {
		return domain.CryptoInvoice{}, ErrCheckoutPackageGone
	}
	open, err := s.store.CountOpenInvoices(ctx, c.UserID, now)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	if open >= MaxOpenInvoicesPerUser {
		return domain.CryptoInvoice{}, ErrTooManyOpenInvoices
	}
	index, err := s.store.AllocateDerivationIndex(ctx, npKeyID)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	inv := domain.CryptoInvoice{
		UserID: c.UserID, RecipientUserID: c.RecipientUserID, CheckoutID: c.ID,
		Chain: ProviderNowPayments, Asset: "USD", Decimals: 2, KeyID: npKeyID, DerivationIndex: index,
		Address: ProviderNowPayments + ":" + strconv.FormatInt(index, 10),
		Stars:   p.Stars, USDCents: p.USDCents, RateUSD: "1", AmountRaw: strconv.FormatInt(p.USDCents, 10),
		ReceivedRaw: "0", ConfirmedRaw: "0", SurplusRaw: "0", SurplusResolvedRaw: "0",
		Status: domain.CryptoInvoicePending, CreatedAt: now, ExpiresAt: now.Add(rt.invoiceTTL), UpdatedAt: now,
		Provider: ProviderNowPayments, ProviderSandbox: rt.sandbox,
	}
	created, err := s.store.CreateInvoice(ctx, inv)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	if _, err := s.store.AttachCheckoutInvoice(ctx, c.ID, created.ID, created.ExpiresAt.Add(checkoutKeepAfterInvoice), MaxCheckoutInvoices); err != nil {
		return domain.CryptoInvoice{}, err
	}
	s.log.Info("cryptopay: NOWPayments invoice created", zap.Int64("invoice_id", created.ID), zap.Int64("user_id", c.UserID),
		zap.Int64("recipient_id", c.RecipientUserID), zap.Int64("stars", p.Stars), zap.Bool("sandbox", rt.sandbox))
	return s.npCreateRemote(ctx, rt, token, created)
}

// npCreateRemote creates the NOWPayments invoice of our invoice inv.
func (s *Service) npCreateRemote(ctx context.Context, rt *npRuntime, token string, inv domain.CryptoInvoice) (domain.CryptoInvoice, error) {
	ps := s.providerStore()
	if ps == nil {
		return domain.CryptoInvoice{}, errors.New("cryptopay: the store has no provider support")
	}
	// NOWPayments' page is the app's payment verification page; it returns
	// to the checkout's done page, which waits for the credit and tells
	// the app (checkout package).
	back := links.Build(rt.base, "pay/"+token+"/done", nil)
	stars := asciiOnly(branding.StarsName())
	if stars == "" {
		stars = "Stars"
	}
	desc := fmt.Sprintf("%d %s, order %d", inv.Stars, stars, inv.ID)
	if app := asciiOnly(branding.ProductName()); app != "" {
		desc = app + ": " + desc
	}
	if len(desc) > npDescriptionMaxLen {
		desc = desc[:npDescriptionMaxLen]
	}
	req := nowpayments.InvoiceRequest{
		PriceAmount:      json.Number(usdDecimal(inv.USDCents)),
		PriceCurrency:    "usd",
		OrderID:          npOrderID(inv.ID),
		OrderDescription: desc,
		IPNCallbackURL:   rt.base + NowPaymentsIPNPath,
		SuccessURL:       back,
		CancelURL:        back,
		PartiallyPaidURL: back,
		IsFeePaidByUser:  rt.feePaidByUser,
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	remote, err := s.npClientFor(rt, inv.ProviderSandbox).CreateInvoice(cctx, req)
	if err != nil {
		if nowpayments.IsBelowMinimum(err) {
			s.log.Warn("cryptopay: NOWPayments refused the invoice: below its minimum payment", zap.Int64("invoice_id", inv.ID),
				zap.String("usd", FormatUSD(inv.USDCents)), zap.Error(err))
			return domain.CryptoInvoice{}, ErrBelowProviderMinimum
		}
		s.log.Warn("cryptopay: NOWPayments invoice could not be created", zap.Int64("invoice_id", inv.ID), zap.Error(err))
		return domain.CryptoInvoice{}, ErrProviderUnavailable
	}
	if remote.OrderID != "" && remote.OrderID.String() != req.OrderID {
		s.log.Warn("cryptopay: NOWPayments answered another order id", zap.Int64("invoice_id", inv.ID), zap.String("order_id", remote.OrderID.String()))
		return domain.CryptoInvoice{}, ErrProviderUnavailable
	}
	updated, err := ps.SetInvoiceProvider(ctx, inv.ID, remote.ID.String(), remote.InvoiceURL.String())
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	// The callback and return URLs as sent (the token, a bearer key, left
	// out), so a missing IPN can be told apart from a wrong URL in the logs.
	s.log.Info("cryptopay: NOWPayments invoice opened", zap.Int64("invoice_id", inv.ID), zap.String("np_invoice_id", remote.ID.String()),
		zap.String("order_id", req.OrderID), zap.Bool("sandbox", inv.ProviderSandbox), zap.String("api", s.npClientFor(rt, inv.ProviderSandbox).BaseURL()),
		zap.String("ipn_callback_url", req.IPNCallbackURL), zap.Bool("fee_paid_by_user", req.IsFeePaidByUser), zap.String("return_url", strings.Replace(back, token, "<token>", 1)))
	return updated, nil
}

// --- payments: IPN, poll, reconcile -----------------------------------------

// HandleNowPaymentsIPN processes one IPN POST: body as received and the
// x-nowpayments-sig header. nowpayments.ErrBadSignature means it is
// rejected; nil means it was taken (or is not about one of our invoices).
func (s *Service) HandleNowPaymentsIPN(ctx context.Context, body []byte, signature string) error {
	if s == nil {
		return ErrIPNNotConfigured
	}
	rt := s.np.Load()
	if rt == nil || rt.ipnSecret == "" {
		return ErrIPNNotConfigured
	}
	if err := nowpayments.Verify(body, signature, rt.ipnSecret); err != nil {
		s.log.Warn("cryptopay: NOWPayments IPN rejected: bad signature")
		return nowpayments.ErrBadSignature
	}
	p, err := nowpayments.ParsePayment(body)
	if err != nil {
		s.log.Info("cryptopay: NOWPayments IPN ignored (not a payment)", zap.Error(err))
		return nil
	}
	inv, ok, err := s.npInvoiceOf(ctx, p)
	if err != nil || !ok {
		return err
	}
	s.log.Info("cryptopay: NOWPayments IPN", zap.Int64("invoice_id", inv.ID), zap.String("payment_id", p.PaymentID.String()),
		zap.String("status", p.PaymentStatus.String()))
	_, err = s.npApplyPayment(ctx, rt, inv, p, false)
	return err
}

// npInvoiceOf maps a payment to our invoice: order_id "owpg-<id>" of a
// NOWPayments invoice whose NOWPayments invoice id (when both are known)
// is the payment's.
func (s *Service) npInvoiceOf(ctx context.Context, p nowpayments.Payment) (domain.CryptoInvoice, bool, error) {
	id, ok := parseNPOrderID(p.OrderID.String())
	if !ok {
		s.log.Info("cryptopay: NOWPayments payment is not one of ours", zap.String("payment_id", p.PaymentID.String()), zap.String("order_id", p.OrderID.String()))
		return domain.CryptoInvoice{}, false, nil
	}
	inv, found, err := s.store.GetInvoice(ctx, id)
	if err != nil {
		return domain.CryptoInvoice{}, false, err
	}
	if !found || inv.Provider != ProviderNowPayments {
		s.log.Warn("cryptopay: NOWPayments payment for an unknown invoice", zap.String("payment_id", p.PaymentID.String()), zap.Int64("invoice_id", id))
		return domain.CryptoInvoice{}, false, nil
	}
	if inv.ProviderInvoiceID != "" && p.InvoiceID != "" && p.InvoiceID.String() != inv.ProviderInvoiceID {
		s.log.Warn("cryptopay: NOWPayments payment's invoice id does not match ours", zap.Int64("invoice_id", id),
			zap.String("payment_id", p.PaymentID.String()), zap.String("np_invoice_id", p.InvoiceID.String()), zap.String("ours", inv.ProviderInvoiceID))
		return domain.CryptoInvoice{}, false, nil
	}
	return inv, true, nil
}

// npApplyPayment records a payment (from an IPN, or read from the API when
// verified) and settles the invoice. A finished payment is read back from
// the API before it can credit.
func (s *Service) npApplyPayment(ctx context.Context, rt *npRuntime, inv domain.CryptoInvoice, p nowpayments.Payment, verified bool) (domain.CryptoInvoice, error) {
	ps := s.providerStore()
	if ps == nil {
		return inv, errors.New("cryptopay: the store has no provider support")
	}
	if !verified && nowpayments.StageOf(p.PaymentStatus.String()) == nowpayments.StageFinished {
		fresh, err := s.npFetch(ctx, rt, inv, p.PaymentID.String())
		if err != nil {
			// Recorded unverified; the poller reads it back later.
			s.log.Warn("cryptopay: NOWPayments payment could not be read back; retrying later", zap.Int64("invoice_id", inv.ID),
				zap.String("payment_id", p.PaymentID.String()), zap.Error(err))
		} else {
			p, verified = fresh, true
		}
	}
	if _, err := s.npRecord(ctx, inv, p, verified); err != nil {
		return inv, err
	}
	if inv.ProviderInvoiceID == "" && verified && p.InvoiceID != "" {
		if updated, err := ps.SetInvoiceProvider(ctx, inv.ID, p.InvoiceID.String(), inv.ProviderURL); err == nil {
			inv = updated
		}
	}
	return s.npSettle(ctx, inv)
}

// npFetch reads a payment from the API and checks it belongs to inv.
func (s *Service) npFetch(ctx context.Context, rt *npRuntime, inv domain.CryptoInvoice, paymentID string) (nowpayments.Payment, error) {
	if rt == nil || rt.apiKey == "" {
		return nowpayments.Payment{}, errors.New("no NOWPayments API key")
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p, err := s.npClientFor(rt, inv.ProviderSandbox).GetPayment(cctx, paymentID)
	if err != nil {
		return nowpayments.Payment{}, err
	}
	if err := npPaymentOf(inv, p, paymentID); err != nil {
		return nowpayments.Payment{}, err
	}
	return p, nil
}

// npPaymentOf checks that p, read from the API as payment paymentID,
// belongs to inv: its order id is inv's and its NOWPayments invoice id (when
// both are known) is inv's.
func npPaymentOf(inv domain.CryptoInvoice, p nowpayments.Payment, paymentID string) error {
	if p.PaymentID.String() != paymentID {
		return fmt.Errorf("asked for payment %s, got %s", paymentID, p.PaymentID.String())
	}
	if id, ok := parseNPOrderID(p.OrderID.String()); !ok || id != inv.ID {
		return fmt.Errorf("payment %s belongs to order %q, not to invoice %d", paymentID, p.OrderID.String(), inv.ID)
	}
	if inv.ProviderInvoiceID != "" && p.InvoiceID != "" && p.InvoiceID.String() != inv.ProviderInvoiceID {
		return fmt.Errorf("payment %s belongs to NOWPayments invoice %s, not %s", paymentID, p.InvoiceID.String(), inv.ProviderInvoiceID)
	}
	return nil
}

// ErrForeignProviderPayment: the payment id the provider's return URL
// carried (NP_id) is not a payment of one of the checkout's invoices.
var ErrForeignProviderPayment = errors.New("the payment does not belong to this checkout")

// validNPPaymentID: NOWPayments payment ids are decimal numbers.
func validNPPaymentID(v string) bool {
	if v == "" || len(v) > 32 {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// CheckoutProviderReturn takes the payment id NOWPayments appends to the
// return URLs it was given (success/cancel/partially_paid URL
// /pay/<token>/done?NP_id=<payment id>). The id is never trusted as such: the
// payment is read with GET /v1/payment/{id} (the API key), must carry the
// order id of one of this checkout's NOWPayments invoices (and that
// invoice's NOWPayments invoice id when both are known), and is then
// recorded as verified and settled exactly like a read-back IPN. Once
// recorded, the poller follows it like any other known payment.
//
// This matters because NOWPayments offers no API-key-only way to list an
// invoice's payments (GET /v1/payment/ needs a JWT from the account's email
// and password, which the server does not hold), so a payment whose IPN
// never arrives is only known through this return URL or the admin's
// "Check NOWPayments payment" (ReconcileProviderPayment) with its id.
//
// A payment already recorded as verified and final costs no API call;
// otherwise a checkout reads the API at most every npCheckNowMin (a throttled
// call returns the current invoice and no error).
func (s *Service) CheckoutProviderReturn(ctx context.Context, token, paymentID string) (domain.CryptoInvoice, error) {
	paymentID = strings.TrimSpace(paymentID)
	if !validNPPaymentID(paymentID) {
		return domain.CryptoInvoice{}, ErrForeignProviderPayment
	}
	ps := s.providerStore()
	if ps == nil {
		return domain.CryptoInvoice{}, errors.New("cryptopay: the store has no provider support")
	}
	// Any age: a buyer coming back late from a real payment still counts.
	c, err := s.checkoutByToken(ctx, token, true)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	all, err := s.CheckoutInvoices(ctx, c)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	var invs []domain.CryptoInvoice
	for _, inv := range all {
		if inv.Provider == ProviderNowPayments {
			invs = append(invs, inv)
		}
	}
	if len(invs) == 0 {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	latest := invs[len(invs)-1]
	// Known already (IPN, poller or an earlier return): settle from the
	// record, no API call.
	for _, inv := range invs {
		known, err := ps.ListProviderPayments(ctx, inv.ID)
		if err != nil {
			return inv, err
		}
		for _, k := range known {
			if k.PaymentID == paymentID && k.Verified && nowpayments.Final(k.Status) {
				return s.npSettle(ctx, inv)
			}
		}
	}
	s.npCheckMu.Lock()
	if s.npLastReturn == nil {
		s.npLastReturn = map[string]time.Time{}
	}
	now := s.now()
	throttled := now.Sub(s.npLastReturn[c.ID]) < npCheckNowMin
	if !throttled {
		s.npLastReturn[c.ID] = now
		for id, t := range s.npLastReturn {
			if now.Sub(t) > time.Hour {
				delete(s.npLastReturn, id)
			}
		}
	}
	s.npCheckMu.Unlock()
	if throttled {
		return latest, nil
	}
	rt := s.np.Load()
	if rt == nil || rt.apiKey == "" {
		return latest, errors.New("no NOWPayments API key")
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p, err := s.npClientFor(rt, latest.ProviderSandbox).GetPayment(cctx, paymentID)
	if err != nil {
		var apiErr *nowpayments.APIError
		if errors.As(err, &apiErr) && apiErr.NotFound() {
			s.log.Warn("cryptopay: NOWPayments return URL names an unknown payment", zap.String("checkout_id", c.ID), zap.String("payment_id", paymentID))
			return latest, ErrForeignProviderPayment
		}
		s.log.Warn("cryptopay: NOWPayments return URL: the payment could not be read", zap.String("checkout_id", c.ID),
			zap.String("payment_id", paymentID), zap.Error(err))
		return latest, ErrProviderUnavailable
	}
	id, _ := parseNPOrderID(p.OrderID.String())
	for _, inv := range invs {
		if inv.ID != id {
			continue
		}
		if err := npPaymentOf(inv, p, paymentID); err != nil {
			break
		}
		s.log.Info("cryptopay: NOWPayments payment found through the return URL", zap.Int64("invoice_id", inv.ID),
			zap.String("payment_id", paymentID), zap.String("status", p.PaymentStatus.String()))
		return s.npApplyPayment(ctx, rt, inv, p, true)
	}
	s.log.Warn("cryptopay: NOWPayments return URL names a payment of another order (ignored)", zap.String("checkout_id", c.ID),
		zap.String("payment_id", paymentID), zap.String("order_id", p.OrderID.String()), zap.String("np_invoice_id", p.InvoiceID.String()))
	return latest, ErrForeignProviderPayment
}

func (s *Service) npRecord(ctx context.Context, inv domain.CryptoInvoice, p nowpayments.Payment, verified bool) (domain.CryptoProviderPayment, error) {
	now := s.now()
	row := domain.CryptoProviderPayment{
		Provider: ProviderNowPayments, PaymentID: p.PaymentID.String(), InvoiceID: inv.ID,
		ParentPaymentID: p.ParentPaymentID.String(), Status: strings.ToLower(p.PaymentStatus.String()),
		PayCurrency: p.PayCurrency.String(), PayAmount: p.PayAmount.String(), ActuallyPaid: p.ActuallyPaid.String(),
		PriceAmount: p.PriceAmount.String(), PriceCurrency: p.PriceCurrency.String(),
		OutcomeAmount: p.OutcomeAmount.String(), OutcomeCurrency: p.OutcomeCurrency.String(),
		Verified: verified, CreatedAt: now, UpdatedAt: now,
	}
	if row.ParentPaymentID == "0" {
		row.ParentPaymentID = ""
	}
	if verified {
		row.CheckedAt = now
	} else {
		// A late notification never takes a payment back from a final
		// status that was read from the API.
		known, err := s.providerStore().ListProviderPayments(ctx, inv.ID)
		if err != nil {
			return domain.CryptoProviderPayment{}, err
		}
		for _, k := range known {
			if k.PaymentID == row.PaymentID && k.Verified && nowpayments.Final(k.Status) {
				return k, nil
			}
		}
	}
	saved, err := s.providerStore().UpsertProviderPayment(ctx, row)
	if errors.Is(err, domain.ErrCryptoProviderPaymentConflict) {
		s.log.Warn("cryptopay: NOWPayments payment already belongs to another invoice", zap.Int64("invoice_id", inv.ID), zap.String("payment_id", row.PaymentID))
	}
	return saved, err
}

// npCreditable: a verified, finished, original (not repeated-deposit)
// payment for exactly the invoice's USD price.
func npCreditable(inv domain.CryptoInvoice, p domain.CryptoProviderPayment) bool {
	return p.Verified && nowpayments.StageOf(p.Status) == nowpayments.StageFinished && p.ParentPaymentID == "" &&
		npPriceMatches(p.PriceAmount, p.PriceCurrency, inv.USDCents)
}

// npInvoiceStatus is the invoice status its payments add up to, and the
// payment that decides it (nil = none).
func npInvoiceStatus(inv domain.CryptoInvoice, payments []domain.CryptoProviderPayment, now time.Time) (domain.CryptoInvoiceStatus, *domain.CryptoProviderPayment) {
	rank := func(p domain.CryptoProviderPayment) (int, domain.CryptoInvoiceStatus) {
		switch nowpayments.StageOf(p.Status) {
		case nowpayments.StageFinished:
			if !p.Verified {
				return 5, domain.CryptoInvoiceSeen // being read back
			}
			return 6, domain.CryptoInvoicePaid // finished but not creditable automatically
		case nowpayments.StagePartial:
			return 4, domain.CryptoInvoiceUnderpaid
		case nowpayments.StageInProgress:
			return 3, domain.CryptoInvoiceSeen
		case nowpayments.StageWaiting, nowpayments.StageUnknown:
			return 2, domain.CryptoInvoicePending
		}
		return 1, domain.CryptoInvoiceExpired
	}
	best, bestRank, status := -1, 0, domain.CryptoInvoicePending
	for i, p := range payments {
		r, st := rank(p)
		if r >= bestRank {
			best, bestRank, status = i, r, st
		}
	}
	if best < 0 {
		if !now.Before(inv.ExpiresAt) {
			return domain.CryptoInvoiceExpired, nil
		}
		return domain.CryptoInvoicePending, nil
	}
	return status, &payments[best]
}

// npSettle works out the invoice from its recorded payments: credits it
// once a payment is creditable, else writes its status.
func (s *Service) npSettle(ctx context.Context, inv domain.CryptoInvoice) (domain.CryptoInvoice, error) {
	ps := s.providerStore()
	payments, err := ps.ListProviderPayments(ctx, inv.ID)
	if err != nil {
		return inv, err
	}
	if inv.Status.Credited() {
		// Settled already: another finished or partial payment is the
		// buyer paying twice (or after the invoice was resolved). Never
		// credited automatically; the admin list shows it as needing
		// attention, with Credit / Resolve for that payment.
		for _, p := range payments {
			if domain.CryptoProviderPaymentIsExtra(inv, p) {
				s.log.Warn("cryptopay: NOWPayments extra payment on a settled invoice needs attention (not credited)",
					zap.Int64("invoice_id", inv.ID), zap.String("payment_id", p.PaymentID), zap.String("status", p.Status),
					zap.String("paid", strings.TrimSpace(p.ActuallyPaid+" "+p.PayCurrency)), zap.String("credited_for", inv.CreditTxHash))
			}
		}
	}
	now := s.now()
	for i := range payments {
		p := payments[i]
		if !npCreditable(inv, p) {
			continue
		}
		if inv.Status.Credited() {
			return inv, nil
		}
		return s.npCredit(ctx, inv, p)
	}
	status, decided := npInvoiceStatus(inv, payments, now)
	st := domain.CryptoProviderInvoiceState{InvoiceID: inv.ID, Status: status, UpdatedAt: now}
	if decided != nil {
		st.ProviderPaymentID, st.ProviderStatus = decided.PaymentID, decided.Status
		st.PayCurrency, st.ActuallyPaid = decided.PayCurrency, decided.ActuallyPaid
		st.OutcomeAmount, st.OutcomeCurrency = decided.OutcomeAmount, decided.OutcomeCurrency
	}
	if inv.Status.Credited() || (inv.Status == st.Status && inv.ProviderPaymentID == st.ProviderPaymentID &&
		inv.ProviderStatus == st.ProviderStatus && inv.ActuallyPaid == st.ActuallyPaid && inv.OutcomeAmount == st.OutcomeAmount) {
		return inv, nil
	}
	updated, err := ps.UpdateProviderInvoiceState(ctx, st)
	if err != nil {
		return inv, err
	}
	if status == domain.CryptoInvoicePaid || status == domain.CryptoInvoiceUnderpaid {
		s.log.Warn("cryptopay: NOWPayments invoice needs attention (not credited automatically)", zap.Int64("invoice_id", inv.ID),
			zap.String("status", string(status)), zap.String("np_status", st.ProviderStatus), zap.String("payment_id", st.ProviderPaymentID))
	}
	s.emit(ctx, []event{{inv: updated}})
	return updated, nil
}

func (s *Service) npCredit(ctx context.Context, inv domain.CryptoInvoice, p domain.CryptoProviderPayment) (domain.CryptoInvoice, error) {
	ps := s.providerStore()
	now := s.now()
	if updated, err := ps.UpdateProviderInvoiceState(ctx, domain.CryptoProviderInvoiceState{
		InvoiceID: inv.ID, Status: domain.CryptoInvoicePaid, ProviderPaymentID: p.PaymentID, ProviderStatus: p.Status,
		PayCurrency: p.PayCurrency, ActuallyPaid: p.ActuallyPaid, OutcomeAmount: p.OutcomeAmount, OutcomeCurrency: p.OutcomeCurrency,
		UpdatedAt: now,
	}); err == nil {
		inv = updated
	} else {
		return inv, err
	}
	paid := strings.TrimSpace(p.ActuallyPaid + " " + strings.ToUpper(p.PayCurrency))
	desc := fmt.Sprintf("%d Stars · %s via NOWPayments", inv.Stars, FormatUSD(inv.USDCents))
	if paid != "" {
		desc += " (" + paid + ")"
	}
	desc += fmt.Sprintf(" · invoice #%d · payment %s", inv.ID, p.PaymentID)
	if inv.ProviderSandbox {
		desc += " · sandbox"
	}
	cents := strconv.FormatInt(inv.USDCents, 10)
	res, err := s.store.CreditInvoice(ctx, domain.CryptoCreditRequest{
		InvoiceID: inv.ID, TxHash: p.PaymentID, Actor: npActorIPN, Status: domain.CryptoInvoiceCredited,
		ReceivedRaw: cents, ConfirmedRaw: cents, SurplusRaw: "0", Late: !now.Before(inv.ExpiresAt),
		Title: "Crypto purchase", Description: desc, Date: now,
	})
	if errors.Is(err, domain.ErrCryptoInvoiceOwnerGone) {
		s.log.Warn("cryptopay: NOWPayments invoice paid, but its account was deleted", zap.Int64("invoice_id", inv.ID))
		return inv, nil
	}
	if err != nil {
		return inv, err
	}
	if res.Credited {
		s.log.Info("cryptopay: NOWPayments invoice credited", zap.Int64("invoice_id", inv.ID), zap.String("payment_id", p.PaymentID),
			zap.Int64("stars", inv.Stars), zap.Bool("sandbox", inv.ProviderSandbox))
		s.emit(ctx, []event{{inv: res.Invoice, credited: true}})
	}
	return res.Invoice, nil
}

// npLoop polls NOWPayments for the unsettled payments of recent invoices
// (a missed IPN is picked up here) and expires invoices nobody paid.
func (s *Service) npLoop(ctx context.Context) {
	t := time.NewTicker(npPollInterval)
	defer t.Stop()
	for {
		s.npPoll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.npWake:
		}
	}
}

func (s *Service) npPoll(ctx context.Context) {
	ps := s.providerStore()
	if ps == nil {
		return
	}
	rt := s.np.Load()
	now := s.now()
	invs, err := ps.ListProviderInvoicesToPoll(ctx, ProviderNowPayments, now.Add(-npPollWindow), npPollBatch)
	if err != nil {
		s.log.Warn("cryptopay: NOWPayments poll", zap.Error(err))
		return
	}
	for _, inv := range invs {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.npPollInvoice(ctx, rt, inv, false); err != nil {
			s.log.Debug("cryptopay: NOWPayments poll invoice", zap.Int64("invoice_id", inv.ID), zap.Error(err))
		}
	}
}

// npPollInvoice reads the invoice's unsettled payments from the API (all of
// them when force, else those due) and settles it. An invoice with no known
// payment makes no API call (see the file comment: the API cannot list an
// invoice's payments with the API key alone); it only expires.
func (s *Service) npPollInvoice(ctx context.Context, rt *npRuntime, inv domain.CryptoInvoice, force bool) (domain.CryptoInvoice, error) {
	ps := s.providerStore()
	payments, err := ps.ListProviderPayments(ctx, inv.ID)
	if err != nil {
		return inv, err
	}
	now := s.now()
	var errs []error
	if rt != nil && rt.apiKey != "" {
		for _, p := range payments {
			if p.Verified && nowpayments.Final(p.Status) {
				continue
			}
			if !force && !p.CheckedAt.IsZero() {
				due := npPollInterval
				if now.Sub(p.UpdatedAt) > time.Hour {
					due = npPollIdleInterval
				}
				if now.Sub(p.CheckedAt) < due-time.Second {
					continue
				}
			}
			fresh, err := s.npFetch(ctx, rt, inv, p.PaymentID)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if _, err := s.npRecord(ctx, inv, fresh, true); err != nil {
				errs = append(errs, err)
			}
		}
	}
	updated, err := s.npSettle(ctx, inv)
	if err != nil {
		errs = append(errs, err)
	}
	return updated, errors.Join(errs...)
}

// npCheckNow is CheckNow for a NOWPayments invoice (the page's "I have
// paid" button): its known payments are read now, at most every few
// seconds per invoice.
func (s *Service) npCheckNow(ctx context.Context, inv domain.CryptoInvoice) (domain.CryptoInvoice, error) {
	if inv.Status.Credited() {
		return inv, nil
	}
	s.npCheckMu.Lock()
	if s.npLastCheck == nil {
		s.npLastCheck = map[int64]time.Time{}
	}
	last := s.npLastCheck[inv.ID]
	now := s.now()
	fresh := now.Sub(last) < npCheckNowMin
	if !fresh {
		s.npLastCheck[inv.ID] = now
		for id, t := range s.npLastCheck {
			if now.Sub(t) > time.Hour {
				delete(s.npLastCheck, id)
			}
		}
	}
	s.npCheckMu.Unlock()
	if fresh {
		return inv, nil
	}
	updated, err := s.npPollInvoice(ctx, s.np.Load(), inv, true)
	if err != nil {
		s.log.Debug("cryptopay: NOWPayments check now", zap.Int64("invoice_id", inv.ID), zap.Error(err))
	}
	return updated, nil
}

// --- admin -------------------------------------------------------------------

// ProviderView is the NOWPayments settings panel of the admin panel. The
// credentials are never shown, only whether they are set and a masked hint.
type ProviderView struct {
	// Provider is "nowpayments" while NOWPayments is switched on, else
	// ProviderOff (kept for older panels); Enabled says the same.
	Provider string `json:"provider"`
	Enabled  bool   `json:"enabled"`
	// Active: payments are being taken through NOWPayments right now
	// (switched on and working).
	Active           bool   `json:"active"`
	Sandbox          bool   `json:"sandbox"`
	APIBaseURL       string `json:"api_base_url"`
	APIKeySet        bool   `json:"api_key_set"`
	APIKeyHint       string `json:"api_key_hint,omitempty"`
	IPNSecretSet     bool   `json:"ipn_secret_set"`
	IPNSecretHint    string `json:"ipn_secret_hint,omitempty"`
	IPNCallbackURL   string `json:"ipn_callback_url"`
	ReturnURLExample string `json:"return_url_example"`
	// FeePaidByUser: the buyer pays NOWPayments' fees on top of the price
	// (the default). PayoutCurrency is the payout currency the minimum is
	// measured for (PayoutCurrencySet: chosen in the panel, else the
	// default).
	FeePaidByUser     bool     `json:"fee_paid_by_user"`
	PayoutCurrency    string   `json:"payout_currency"`
	PayoutCurrencySet bool     `json:"payout_currency_set"`
	Packages          []string `json:"packages"`
	// MinimumUSD is the floor of the package list ("$11.59") while
	// NOWPayments takes checkouts: MinimumCoin's minimum payment
	// (MinimumCoinUSD) times MinimumMargin, set by MinimumRule (which also
	// says when the floor is the built-in default, an earlier check's, or
	// some coins were not checked). Packages below it are not offered;
	// MinimumPackage is the first package offered (an added one is marked
	// "added"). Packages lists them all, the floor first.
	MinimumUSD     string `json:"minimum_usd,omitempty"`
	MinimumCoin    string `json:"minimum_coin,omitempty"`
	MinimumCoinUSD string `json:"minimum_coin_usd,omitempty"`
	MinimumMargin  string `json:"minimum_margin,omitempty"`
	MinimumRule    string `json:"minimum_rule,omitempty"`
	MinimumPackage string `json:"minimum_package,omitempty"`
	// MinimumNote explains the minimum payment in one short line ("" = no
	// floor in force).
	MinimumNote string `json:"minimum_note,omitempty"`
	// PackageRows is the package list as a table: every configured package
	// and the added minimum package, fewest Stars first.
	PackageRows []PackageRow `json:"package_rows"`
	// PackagesSetting is the packages setting (SettingsChange.Packages) and
	// SettingsVersion its version (its ExpectedVersion).
	PackagesSetting SettingValue `json:"packages_setting"`
	SettingsVersion int64        `json:"settings_version"`
	// ApplyError: configuration problems found at startup (the checkout
	// URL, the saved settings could not be read).
	ApplyError        string     `json:"apply_error,omitempty"`
	Problems          []string   `json:"problems"`
	Version           int64      `json:"version"`
	UpdatedBy         string     `json:"updated_by,omitempty"`
	UpdatedAt         *time.Time `json:"updated_at,omitempty"`
	OpenInvoices      int        `json:"open_invoices"`
	NeedsAttention    int        `json:"needs_attention"`
	CredentialsSealed bool       `json:"credentials_sealed"`
}

// PackageRow is one Stars package of the admin view.
type PackageRow struct {
	Stars int64  `json:"stars"`
	USD   string `json:"usd"`
	// Offered: on sale (not below the minimum payment). Added: the minimum
	// package the server adds when the minimum hides smaller ones.
	Offered bool `json:"offered"`
	Added   bool `json:"added"`
}

// ProviderChange is what the admin panel changes. Empty APIKey/IPNSecret
// keep the stored ones; Clear removes both.
type ProviderChange struct {
	// Enabled switches NOWPayments on or off (nil = keep); the other
	// providers' switches are not touched.
	Enabled *bool `json:"enabled,omitempty"`
	// Provider is the older form of the switch: "nowpayments" on, "off" (or
	// a legacy "hotwallet") off; "" = keep. Enabled wins when both are set.
	Provider     string `json:"provider,omitempty"`
	APIKey       string `json:"api_key,omitempty"`
	IPNSecret    string `json:"ipn_secret,omitempty"`
	ClearSecrets bool   `json:"clear_credentials,omitempty"`
	Sandbox      *bool  `json:"sandbox,omitempty"`
	// FeePaidByUser: the buyer pays NOWPayments' fees (nil = keep).
	FeePaidByUser *bool `json:"fee_paid_by_user,omitempty"`
	// PayoutCurrency: the account's payout currency, a NOWPayments ticker
	// ("usdtsol"); nil = keep, "" = the default.
	PayoutCurrency  *string `json:"payout_currency,omitempty"`
	ExpectedVersion int64   `json:"expected_version"`
}

// Redacted is the change without the credentials (for the audit log): a
// new value is replaced by a short fingerprint, enough to tell two changes
// apart and nothing to recover the value from.
func (c ProviderChange) Redacted() ProviderChange {
	out := c
	if v := strings.TrimSpace(c.APIKey); v != "" {
		out.APIKey = "(new, " + secretFingerprint(v) + ")"
	}
	if v := strings.TrimSpace(c.IPNSecret); v != "" {
		out.IPNSecret = "(new, " + secretFingerprint(v) + ")"
	}
	return out
}

func secretFingerprint(v string) string {
	sum := sha256.Sum256([]byte("owpengram-cryptopay-audit|" + v))
	return "sha256:" + hex.EncodeToString(sum[:4])
}

// ProviderCheck is a validated provider change.
type ProviderCheck struct {
	Settings domain.CryptoPayProviderSettings
	Changed  []string
	Warnings []string
	Test     *ProviderTestResult
	apiKey   string
	secret   string
}

// ProviderTestResult is "Test connection".
type ProviderTestResult struct {
	BaseURL     string   `json:"base_url"`
	Sandbox     bool     `json:"sandbox"`
	StatusOK    bool     `json:"status_ok"`
	StatusError string   `json:"status_error,omitempty"`
	KeyOK       bool     `json:"key_ok"`
	KeyError    string   `json:"key_error,omitempty"`
	Coins       int      `json:"coins"`
	CoinsSample []string `json:"coins_sample,omitempty"`
}

// MaskSecret shows the first and last 4 characters of a long secret.
func MaskSecret(v string) string {
	v = strings.TrimSpace(v)
	if len(v) < 12 {
		return "(set)"
	}
	return v[:4] + "…" + v[len(v)-4:]
}

// ProviderView describes the provider settings for the admin panel.
func (s *Service) ProviderView(ctx context.Context) (ProviderView, error) {
	if s == nil {
		return ProviderView{}, errors.New("crypto payments are not wired")
	}
	s.cfgMu.Lock()
	o, perr, base := s.provider, s.providerErr, s.checkoutBase
	keySet, secretSet := s.npKey != "", s.npSecret != ""
	pkgSetting, settingsVersion, applyErr := s.packagesSettingLocked(), s.override.Version, s.applyErr
	s.cfgMu.Unlock()
	v := ProviderView{Provider: o.Provider, Active: s.npActive() != nil, Sandbox: o.NowPaymentsSandbox,
		APIBaseURL: s.npBase(o.NowPaymentsSandbox), APIKeySet: keySet, IPNSecretSet: secretSet,
		APIKeyHint: o.NowPaymentsAPIKeyHint, IPNSecretHint: o.NowPaymentsIPNSecretHint,
		Version: o.Version, UpdatedBy: o.UpdatedBy, Problems: []string{}, Packages: []string{},
		CredentialsSealed: len(o.NowPaymentsAPIKeySealed) > 0 || len(o.NowPaymentsIPNSecretSealed) > 0,
		FeePaidByUser:     !o.NowPaymentsMerchantPaysFee, PayoutCurrency: npDefaultPayout,
		PayoutCurrencySet: o.NowPaymentsPayoutCurrency != "",
		PackageRows:       []PackageRow{}, PackagesSetting: pkgSetting, SettingsVersion: settingsVersion, ApplyError: applyErr}
	if v.PayoutCurrencySet {
		v.PayoutCurrency = o.NowPaymentsPayoutCurrency
	}
	v.Enabled = o.ProviderEnabled(ProviderNowPayments)
	v.Provider = ProviderOff
	if v.Enabled {
		v.Provider = ProviderNowPayments
	}
	if !o.UpdatedAt.IsZero() {
		t := o.UpdatedAt
		v.UpdatedAt = &t
	}
	if base != "" {
		v.IPNCallbackURL = base + NowPaymentsIPNPath
		v.ReturnURLExample = base + "/pay/<checkout token>"
	}
	if perr != "" {
		v.Problems = append(v.Problems, strings.Split(perr, "; ")...)
	}
	s.fillPackages(&v)
	if ps := s.providerStore(); ps != nil {
		if invs, err := ps.ListProviderInvoicesToPoll(ctx, ProviderNowPayments, s.now().Add(-npPollWindow), 1000); err == nil {
			for _, inv := range invs {
				switch inv.Status {
				case domain.CryptoInvoicePaid, domain.CryptoInvoiceUnderpaid:
					v.NeedsAttention++
				case domain.CryptoInvoicePending, domain.CryptoInvoiceSeen:
					v.OpenInvoices++
				}
			}
		}
		if extra, err := ps.ListOpenExtraProviderPayments(ctx, ProviderNowPayments, 1000); err == nil {
			v.NeedsAttention += len(extra)
		}
	}
	return v, nil
}

// fillPackages fills the package list fields of v: every configured package,
// the minimum payment NOWPayments imposes while it takes checkouts, and the
// minimum package added for it.
func (s *Service) fillPackages(v *ProviderView) {
	if rt := s.np.Load(); rt != nil {
		var min *npMinimum
		if s.npActive() == rt {
			min = s.npFloorInForce(rt)
		}
		var added *Package
		if min != nil {
			_, added = npShapePackages(rt.packages, min.cents)
			v.MinimumUSD = FormatUSD(min.cents)
			v.MinimumCoin, v.MinimumCoinUSD, v.MinimumMargin = min.coinText()
			v.MinimumRule = min.rule()
			v.MinimumPackage = npMinimumPackageText(rt.packages, min.cents, added)
			how := v.MinimumRule
			if !min.builtin {
				how = fmt.Sprintf("%s %s × %s (%s)", v.MinimumCoin, v.MinimumCoinUSD, v.MinimumMargin, v.MinimumRule)
			}
			v.Packages = append(v.Packages, fmt.Sprintf("minimum payment %s = %s; first package offered: %s",
				v.MinimumUSD, how, v.MinimumPackage))
			v.MinimumNote = npMinimumNote(min)
		}
		if added != nil {
			v.Packages = append(v.Packages, fmt.Sprintf("%d Stars = %s (added: the minimum package)", added.Stars, added.USD()))
			v.PackageRows = append(v.PackageRows, PackageRow{Stars: added.Stars, USD: added.USD(), Offered: true, Added: true})
		}
		for _, p := range rt.packages {
			line := fmt.Sprintf("%d Stars = %s", p.Stars, p.USD())
			below := min != nil && p.USDCents < min.cents
			if below {
				line += " (not offered: below the minimum payment)"
			}
			v.Packages = append(v.Packages, line)
			v.PackageRows = append(v.PackageRows, PackageRow{Stars: p.Stars, USD: p.USD(), Offered: !below})
		}
		sort.SliceStable(v.PackageRows, func(i, j int) bool {
			a, b := v.PackageRows[i], v.PackageRows[j]
			if a.Stars != b.Stars {
				return a.Stars < b.Stars
			}
			return a.Added && !b.Added
		})
	}
}

// SettleExtraProviderPayment is the operator's decision on an extra
// payment (see domain.CryptoProviderPaymentIsExtra): credit adds the
// invoice's Stars once more for that payment (exactly once per payment id),
// otherwise it is marked resolved (e.g. refunded by hand). A payment that
// already has a decision is returned unchanged (Settled false). dryRun
// only checks.
func (s *Service) SettleExtraProviderPayment(ctx context.Context, invoiceID int64, paymentID string, credit bool, actor, note string, dryRun bool) (domain.CryptoProviderPaymentSettleResult, error) {
	inv, err := s.providerInvoice(ctx, invoiceID)
	if err != nil {
		return domain.CryptoProviderPaymentSettleResult{}, err
	}
	ps := s.providerStore()
	if ps == nil {
		return domain.CryptoProviderPaymentSettleResult{}, ErrProviderUnavailable
	}
	payments, err := ps.ListProviderPayments(ctx, inv.ID)
	if err != nil {
		return domain.CryptoProviderPaymentSettleResult{}, err
	}
	paymentID = strings.TrimSpace(paymentID)
	var p *domain.CryptoProviderPayment
	for i := range payments {
		if payments[i].PaymentID == paymentID {
			p = &payments[i]
		}
	}
	if p == nil {
		return domain.CryptoProviderPaymentSettleResult{}, fmt.Errorf("invoice #%d has no NOWPayments payment %q", inv.ID, paymentID)
	}
	out := domain.CryptoProviderPaymentSettleResult{Invoice: inv, Payment: *p}
	if p.Resolution != "" {
		return out, nil
	}
	if !domain.CryptoProviderPaymentIsExtra(inv, *p) {
		return domain.CryptoProviderPaymentSettleResult{}, fmt.Errorf("payment %s is not an extra payment of invoice #%d (status %s, invoice %s): use the invoice's own Credit / Resolve",
			p.PaymentID, inv.ID, p.Status, inv.Status)
	}
	if credit && inv.UserID <= 0 {
		return domain.CryptoProviderPaymentSettleResult{}, domain.ErrCryptoInvoiceOwnerGone
	}
	if dryRun {
		return out, nil
	}
	paid := strings.TrimSpace(p.ActuallyPaid + " " + strings.ToUpper(p.PayCurrency))
	desc := fmt.Sprintf("%d Stars · extra NOWPayments payment %s", inv.Stars, p.PaymentID)
	if paid != "" {
		desc += " (" + paid + ")"
	}
	desc += fmt.Sprintf(" · invoice #%d · manual", inv.ID)
	res, err := ps.SettleProviderPayment(ctx, domain.CryptoProviderPaymentSettle{
		Provider: ProviderNowPayments, PaymentID: p.PaymentID, InvoiceID: inv.ID, Credit: credit,
		Actor: "admin:" + actor, Note: note, Title: "Crypto purchase", Description: desc, Date: s.now(),
	})
	if err != nil {
		return domain.CryptoProviderPaymentSettleResult{}, err
	}
	if res.Settled {
		s.log.Info("cryptopay: NOWPayments extra payment settled by the operator", zap.Int64("invoice_id", inv.ID),
			zap.String("payment_id", p.PaymentID), zap.String("resolution", res.Payment.Resolution), zap.String("actor", actor))
	}
	if res.Credited {
		// Pushes the new balance (and the bot's "credited" note).
		s.emit(ctx, []event{{inv: res.Invoice, credited: true}})
	}
	return res, nil
}

func normProvider(p string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "", ProviderOff, "none", "hotwallet", "wallet", "server_wallet":
		return "", nil
	case ProviderNowPayments:
		return ProviderNowPayments, nil
	}
	return "", fmt.Errorf("unknown payment provider %q (nowpayments or off)", p)
}

// CheckProviderSettings validates a change (the dry run): it tests the
// connection with the credentials the change leaves in effect.
func (s *Service) CheckProviderSettings(ctx context.Context, ch ProviderChange) (ProviderCheck, error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.checkProviderLocked(ctx, ch)
}

func (s *Service) checkProviderLocked(ctx context.Context, ch ProviderChange) (ProviderCheck, error) {
	ps := s.providerStore()
	if ps == nil {
		return ProviderCheck{}, errors.New("payment providers are not supported by this server's store")
	}
	cur, err := ps.GetProviderSettings(ctx)
	if err != nil {
		return ProviderCheck{}, err
	}
	if ch.ExpectedVersion != cur.Version {
		return ProviderCheck{}, domain.ErrCryptoPaySettingsConflict
	}
	next := cur
	out := ProviderCheck{apiKey: s.npKey, secret: s.npSecret}
	wasOn := cur.ProviderEnabled(ProviderNowPayments)
	on := wasOn
	if strings.TrimSpace(ch.Provider) != "" {
		p, err := normProvider(ch.Provider)
		if err != nil {
			return ProviderCheck{}, err
		}
		on = p == ProviderNowPayments
	}
	if ch.Enabled != nil {
		on = *ch.Enabled
	}
	if on != wasOn {
		out.Changed = append(out.Changed, "provider")
	}
	next.SetProviderEnabled(ProviderNowPayments, on)
	next.Provider = normProviderList(next.Provider)
	if ch.Sandbox != nil && *ch.Sandbox != cur.NowPaymentsSandbox {
		next.NowPaymentsSandbox = *ch.Sandbox
		out.Changed = append(out.Changed, "sandbox")
	}
	if ch.FeePaidByUser != nil && *ch.FeePaidByUser == cur.NowPaymentsMerchantPaysFee {
		next.NowPaymentsMerchantPaysFee = !*ch.FeePaidByUser
		out.Changed = append(out.Changed, "fee_paid_by_user")
	}
	if ch.PayoutCurrency != nil {
		pc, err := normPayoutCurrency(*ch.PayoutCurrency)
		if err != nil {
			return ProviderCheck{}, err
		}
		if pc != cur.NowPaymentsPayoutCurrency {
			next.NowPaymentsPayoutCurrency = pc
			out.Changed = append(out.Changed, "payout_currency")
		}
	}
	if ch.ClearSecrets {
		out.apiKey, out.secret = "", ""
		next.NowPaymentsAPIKeySealed, next.NowPaymentsIPNSecretSealed = nil, nil
		next.NowPaymentsAPIKeyHint, next.NowPaymentsIPNSecretHint, next.NowPaymentsKeyCheck = "", "", ""
		out.Changed = append(out.Changed, "credentials_cleared")
	}
	if k := strings.TrimSpace(ch.APIKey); k != "" {
		if len(k) < 8 || len(k) > 200 || strings.ContainsAny(k, " \t\r\n") {
			return ProviderCheck{}, errors.New("the API key does not look like a NOWPayments API key")
		}
		out.apiKey = k
		out.Changed = append(out.Changed, "api_key")
	}
	if sec := strings.TrimSpace(ch.IPNSecret); sec != "" {
		if len(sec) < 8 || len(sec) > 200 || strings.ContainsAny(sec, " \t\r\n") {
			return ProviderCheck{}, errors.New("the IPN secret does not look like a NOWPayments IPN secret")
		}
		out.secret = sec
		out.Changed = append(out.Changed, "ipn_secret")
	}
	if on {
		var missing []string
		if out.apiKey == "" {
			missing = append(missing, "the API key")
		}
		if out.secret == "" {
			missing = append(missing, "the IPN secret")
		}
		if len(missing) > 0 {
			return ProviderCheck{}, fmt.Errorf("NOWPayments needs %s before it can be turned on", strings.Join(missing, " and "))
		}
		if s.checkoutBase == "" {
			return ProviderCheck{}, errors.New("the checkout page has no base URL (TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL), so NOWPayments could not call back")
		}
		if u, err := url.Parse(s.checkoutBase); err != nil || u.Scheme != "https" {
			out.Warnings = append(out.Warnings, "the checkout base URL is not https: NOWPayments may refuse the IPN callback URL")
		}
		if _, err := ParsePackages(orDefault(packagesRaw(s.override), DefaultPackages)); err != nil {
			return ProviderCheck{}, err
		}
	}
	if out.apiKey != "" && (on || containsAny(out.Changed, "api_key", "sandbox")) {
		res := s.testConnection(ctx, out.apiKey, next.NowPaymentsSandbox)
		out.Test = &res
		if !res.StatusOK {
			out.Warnings = append(out.Warnings, "the NOWPayments API is not reachable right now: "+res.StatusError)
		} else if !res.KeyOK {
			if on {
				return ProviderCheck{}, fmt.Errorf("NOWPayments refused the API key (%s)%s", res.KeyError, sandboxHint(next.NowPaymentsSandbox))
			}
			out.Warnings = append(out.Warnings, "NOWPayments refused the API key: "+res.KeyError)
		}
	}
	if on && containsAny(out.Changed, "provider", "sandbox") {
		out.Warnings = append(out.Warnings, "in the NOWPayments dashboard: generate the IPN secret (Settings > Payments > Instant payment notifications) and paste it here; the server sends each invoice's IPN callback URL itself")
	}
	out.Settings = next
	return out, nil
}

// normPayoutCurrency checks a NOWPayments payout ticker ("usdtsol"; "" = the
// default).
func normPayoutCurrency(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if len(v) > 20 {
		return "", errors.New("the payout currency is not a NOWPayments ticker (like usdtsol or usdttrc20)")
	}
	for _, r := range v {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return "", errors.New("the payout currency is not a NOWPayments ticker (like usdtsol or usdttrc20)")
		}
	}
	return v, nil
}

func sandboxHint(sandbox bool) string {
	if sandbox {
		return ": a sandbox key comes from account-sandbox.nowpayments.io, not the live dashboard"
	}
	return ": a live key comes from account.nowpayments.io (sandbox keys only work with Sandbox on)"
}

// ApplyProviderSettings validates, seals the new credentials, saves and
// applies a provider change.
func (s *Service) ApplyProviderSettings(ctx context.Context, ch ProviderChange, actor string) (ProviderCheck, error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	check, err := s.checkProviderLocked(ctx, ch)
	if err != nil {
		return ProviderCheck{}, err
	}
	next := check.Settings
	newKey, newSecret := strings.TrimSpace(ch.APIKey), strings.TrimSpace(ch.IPNSecret)
	if newKey != "" || newSecret != "" {
		sealer := s.secretSealerLocked()
		if sealer == nil {
			return ProviderCheck{}, errors.New("the credentials key (TELESRV_CRYPTOPAY_WALLET_KEY) is not available to seal the credentials")
		}
		// Both are (re)sealed under the current credentials key, so they always
		// share one key check.
		key, secret := check.apiKey, check.secret
		next.NowPaymentsAPIKeySealed, next.NowPaymentsIPNSecretSealed = nil, nil
		if key != "" {
			sealed, kc, err := sealer.SealSecret(npSecretAPIKey, key)
			if err != nil {
				return ProviderCheck{}, err
			}
			next.NowPaymentsAPIKeySealed, next.NowPaymentsKeyCheck = sealed, kc
			next.NowPaymentsAPIKeyHint = MaskSecret(key)
		}
		if secret != "" {
			sealed, kc, err := sealer.SealSecret(npSecretIPN, secret)
			if err != nil {
				return ProviderCheck{}, err
			}
			next.NowPaymentsIPNSecretSealed, next.NowPaymentsKeyCheck = sealed, kc
			next.NowPaymentsIPNSecretHint = MaskSecret(secret)
		}
	}
	next.UpdatedBy, next.UpdatedAt = actor, s.now()
	saved, err := s.providerStore().SaveProviderSettings(ctx, next, ch.ExpectedVersion)
	if err != nil {
		return ProviderCheck{}, err
	}
	s.provider = saved
	s.npKey, s.npSecret = check.apiKey, check.secret
	if newKey != "" || newSecret != "" || ch.ClearSecrets {
		s.npOpenErrs = nil
	}
	check.Settings = saved
	if problems := s.rebuildProviderLocked(); len(problems) > 0 {
		check.Warnings = append(check.Warnings, problems...)
	}
	s.log.Info("cryptopay: payment provider settings changed in the admin panel", zap.String("actor", actor),
		zap.Int64("version", saved.Version), zap.Strings("changed", check.Changed), zap.String("provider", saved.Provider),
		zap.Bool("sandbox", saved.NowPaymentsSandbox), zap.Bool("fee_paid_by_user", !saved.NowPaymentsMerchantPaysFee),
		zap.String("payout_currency", saved.NowPaymentsPayoutCurrency))
	return check, nil
}

// TestProviderConnection is "Test connection": GET /v1/status and the
// authenticated GET /v1/merchant/coins with apiKey ("" = the stored key).
func (s *Service) TestProviderConnection(ctx context.Context, apiKey string, sandbox *bool) (ProviderTestResult, error) {
	if s == nil {
		return ProviderTestResult{}, errors.New("crypto payments are not wired")
	}
	s.cfgMu.Lock()
	key, sb := s.npKey, s.provider.NowPaymentsSandbox
	s.cfgMu.Unlock()
	if k := strings.TrimSpace(apiKey); k != "" {
		key = k
	}
	if sandbox != nil {
		sb = *sandbox
	}
	if key == "" {
		return ProviderTestResult{}, errors.New("no NOWPayments API key: enter one or save it first")
	}
	return s.testConnection(ctx, key, sb), nil
}

func (s *Service) testConnection(ctx context.Context, apiKey string, sandbox bool) ProviderTestResult {
	c := nowpayments.NewClient(s.npBase(sandbox), apiKey, s.npHTTP)
	res := ProviderTestResult{BaseURL: c.BaseURL(), Sandbox: sandbox}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.Status(cctx); err != nil {
		res.StatusError = err.Error()
		return res
	}
	res.StatusOK = true
	coins, err := c.MerchantCoins(cctx)
	if err != nil {
		res.KeyError = err.Error()
		return res
	}
	res.KeyOK, res.Coins = true, len(coins)
	if len(coins) > 12 {
		coins = coins[:12]
	}
	res.CoinsSample = coins
	return res
}

// ProviderInvoice loads a NOWPayments invoice for an admin action.
func (s *Service) providerInvoice(ctx context.Context, id int64) (domain.CryptoInvoice, error) {
	inv, ok, err := s.store.GetInvoice(ctx, id)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	if !ok {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	if inv.Provider != ProviderNowPayments {
		return domain.CryptoInvoice{}, fmt.Errorf("invoice #%d is not a NOWPayments invoice", id)
	}
	return inv, nil
}

// ReconcileProviderPayment is the admin's "Check NOWPayments payment": the
// payment id (from the NOWPayments dashboard) of an invoice whose IPN never
// arrived is read from the API, recorded and settled. The payment must
// carry the invoice's order id. dryRun only reads it.
func (s *Service) ReconcileProviderPayment(ctx context.Context, invoiceID int64, paymentID string, dryRun bool) (domain.CryptoInvoice, nowpayments.Payment, error) {
	inv, err := s.providerInvoice(ctx, invoiceID)
	if err != nil {
		return domain.CryptoInvoice{}, nowpayments.Payment{}, err
	}
	rt := s.np.Load()
	paymentID = strings.TrimSpace(paymentID)
	if paymentID == "" {
		// Re-read every known payment of the invoice.
		if dryRun {
			return inv, nowpayments.Payment{}, nil
		}
		updated, err := s.npPollInvoice(ctx, rt, inv, true)
		return updated, nowpayments.Payment{}, err
	}
	p, err := s.npFetch(ctx, rt, inv, paymentID)
	if err != nil {
		return inv, nowpayments.Payment{}, err
	}
	if dryRun {
		return inv, p, nil
	}
	updated, err := s.npApplyPayment(ctx, rt, inv, p, true)
	return updated, p, err
}

// SimulateSandboxPayment makes NOWPayments' sandbox pay a sandbox invoice
// (POST /v1/invoice-payment with a test case: success, partially_paid,
// failed or common), so the whole IPN/credit path can be tried without
// money. Sandbox invoices only.
func (s *Service) SimulateSandboxPayment(ctx context.Context, invoiceID int64, testCase, payCurrency string) (domain.CryptoInvoice, nowpayments.Payment, error) {
	inv, err := s.providerInvoice(ctx, invoiceID)
	if err != nil {
		return domain.CryptoInvoice{}, nowpayments.Payment{}, err
	}
	if !inv.ProviderSandbox {
		return inv, nowpayments.Payment{}, errors.New("only sandbox invoices can be paid by simulation")
	}
	if inv.ProviderInvoiceID == "" {
		return inv, nowpayments.Payment{}, errors.New("the invoice has no NOWPayments invoice yet (open the checkout page once)")
	}
	switch testCase = strings.TrimSpace(testCase); testCase {
	case "":
		testCase = "success"
	case "success", "partially_paid", "failed", "common":
	default:
		return inv, nowpayments.Payment{}, fmt.Errorf("unknown sandbox case %q (success, partially_paid, failed, common)", testCase)
	}
	payCurrency = strings.ToLower(strings.TrimSpace(payCurrency))
	if payCurrency == "" {
		payCurrency = "btc"
	}
	if _, err := strconv.ParseInt(inv.ProviderInvoiceID, 10, 64); err != nil {
		return inv, nowpayments.Payment{}, fmt.Errorf("the NOWPayments invoice id %q is not numeric", inv.ProviderInvoiceID)
	}
	rt := s.np.Load()
	if rt == nil || rt.apiKey == "" {
		return inv, nowpayments.Payment{}, errors.New("no NOWPayments API key")
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	p, err := s.npClientFor(rt, true).CreateInvoicePayment(cctx, nowpayments.InvoicePaymentRequest{
		IID: json.Number(inv.ProviderInvoiceID), PayCurrency: payCurrency, Case: testCase})
	if err != nil {
		return inv, nowpayments.Payment{}, err
	}
	if p.OrderID == "" {
		p.OrderID = nowpayments.Text(npOrderID(inv.ID))
	}
	if _, err := s.npRecord(ctx, inv, p, true); err != nil {
		return inv, p, err
	}
	updated, err := s.npSettle(ctx, inv)
	select {
	case s.npWake <- struct{}{}:
	default:
	}
	return updated, p, err
}

// ProviderPayments lists an invoice's provider payments (admin details).
func (s *Service) ProviderPayments(ctx context.Context, invoiceID int64) ([]domain.CryptoProviderPayment, error) {
	ps := s.providerStore()
	if ps == nil {
		return nil, errors.New("payment providers are not supported by this server's store")
	}
	return ps.ListProviderPayments(ctx, invoiceID)
}
