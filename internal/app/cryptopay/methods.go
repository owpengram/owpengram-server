package cryptopay

// Payment providers. Every way a buyer can pay for Stars (crypto through
// NOWPayments today; a card merchant-of-record or anything else later) is a
// paymentProvider module in the registry below. The admin panel lists the
// registry as provider cards (each switched on and off on its own, each with
// its own settings), and the checkout offers the providers that are switched
// on and able to take payments as "methods": one goes straight to it, two or
// more let the buyer choose.
//
// Adding a provider = one module (its settings, its hosted page or API, its
// webhook) implementing paymentProvider, one entry in paymentProviders, and
// its settings panel in the admin UI. The checkout, the apps' Top Up form and
// the enable switches need nothing more.
//
// Switching a provider off only stops NEW payments through it: payments
// already started there keep being followed (IPN, return URL, poller,
// "check now") and credit as usual.

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"telesrv/internal/domain"
)

// Provider kinds (ProviderInfo.Kind).
const (
	ProviderKindCrypto = "crypto"
	ProviderKindCard   = "card"
	ProviderKindOther  = "other"
)

// Provider states (ProviderSummary.State).
const (
	// ProviderStateEnabled: switched on and taking payments.
	ProviderStateEnabled = "enabled"
	// ProviderStateDisabled: set up, switched off.
	ProviderStateDisabled = "disabled"
	// ProviderStateNotConfigured: not set up yet (and off).
	ProviderStateNotConfigured = "not_configured"
	// ProviderStateProblem: switched on, but it cannot take payments.
	ProviderStateProblem = "problem"
)

// ErrMethodUnavailable: the checkout asked for a payment method that is not
// switched on (or cannot take payments right now).
var ErrMethodUnavailable = errors.New("this payment method is not available on this server right now")

// ErrUnknownProvider: no provider has that id.
var ErrUnknownProvider = errors.New("unknown payment provider")

// ProviderInfo is what a provider is, for the admin panel (plain language
// for operators who are not payment experts) and the checkout.
type ProviderInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is ProviderKindCrypto, ProviderKindCard or ProviderKindOther;
	// KindLabel says it in words ("Crypto").
	Kind      string `json:"kind"`
	KindLabel string `json:"kind_label"`
	// Summary: one or two sentences on what it is and how buyers pay.
	Summary string `json:"summary"`
	// Website and Dashboard are the provider's public site and the
	// operator's account (where keys are made).
	Website   string `json:"website,omitempty"`
	Dashboard string `json:"dashboard,omitempty"`
	// Setup: the steps to connect it, in order.
	Setup []string `json:"setup"`
	// Fees: who pays what, as far as known ("" = unknown).
	Fees string `json:"fees,omitempty"`
	// MethodTitle and MethodHint are what the buyer sees on the checkout
	// ("Crypto", "BTC, ETH, USDT and many more coins").
	MethodTitle string `json:"method_title"`
	MethodHint  string `json:"method_hint,omitempty"`
	// SupportsConnectionTest: the panel offers "Test connection".
	// SupportsTestMode: the provider has a test (sandbox) mode.
	SupportsConnectionTest bool `json:"supports_connection_test"`
	SupportsTestMode       bool `json:"supports_test_mode"`
}

// ProviderSummary is one provider card of the admin panel. It never holds
// credentials, not even masked ones (the provider's own settings view has
// the masked hints).
type ProviderSummary struct {
	ProviderInfo
	// Enabled: switched on in the panel. Configured: its credentials are
	// set. Ready: it takes new payments right now.
	Enabled    bool `json:"enabled"`
	Configured bool `json:"configured"`
	Ready      bool `json:"ready"`
	// TestMode: payments through it are test payments.
	TestMode bool `json:"test_mode"`
	// State is one of the ProviderState* values; StateText says it in a
	// short sentence.
	State     string `json:"state"`
	StateText string `json:"state_text"`
	// Problems keep it from taking payments (when enabled) or are worth
	// knowing (when not).
	Problems []string `json:"problems"`
	// OpenInvoices and NeedsAttention count its recent invoices.
	OpenInvoices   int        `json:"open_invoices"`
	NeedsAttention int        `json:"needs_attention"`
	UpdatedBy      string     `json:"updated_by,omitempty"`
	UpdatedAt      *time.Time `json:"updated_at,omitempty"`
	// SettingsVersion is the version to send back as expected_version
	// when switching it on or off.
	SettingsVersion int64 `json:"settings_version"`
}

// CheckoutMethod is one way to pay on the checkout: a provider that is
// switched on and can take payments.
type CheckoutMethod struct {
	// ID is the provider id; the checkout sends it back to pay with it.
	ID       string `json:"id"`
	Title    string `json:"title"`
	Hint     string `json:"hint,omitempty"`
	Kind     string `json:"kind"`
	Provider string `json:"provider"` // the provider's name ("processed by …")
	TestMode bool   `json:"test_mode"`
}

// PricingView is the general (provider-independent) part of the payments
// settings: the currency and the Stars packages on sale.
type PricingView struct {
	Currency string `json:"currency"`
	// PackagesSetting is the package list setting and SettingsVersion its
	// version (SettingsChange.ExpectedVersion).
	PackagesSetting SettingValue `json:"packages_setting"`
	SettingsVersion int64        `json:"settings_version"`
	PackageRows     []PackageRow `json:"package_rows"`
	// MinimumUSD and MinimumNote: the smallest payment the enabled
	// providers accept, which hides cheaper packages ("" = none).
	MinimumUSD  string `json:"minimum_usd,omitempty"`
	MinimumNote string `json:"minimum_note,omitempty"`
	// ApplyError: the saved settings could not be applied at startup.
	ApplyError string `json:"apply_error,omitempty"`
}

// PaymentsOverview is the admin panel's Payments section.
type PaymentsOverview struct {
	// Available: at least one provider takes payments (the apps' Top Up
	// works); Methods are the ones the checkout offers, in order.
	Available bool              `json:"available"`
	Methods   []CheckoutMethod  `json:"methods"`
	Providers []ProviderSummary `json:"providers"`
	Pricing   PricingView       `json:"pricing"`
}

// paymentProvider is one provider module.
type paymentProvider interface {
	Info() ProviderInfo
	// ready: switched on and able to take a new payment now.
	ready(s *Service) bool
	// testMode: its payments are test payments.
	testMode(s *Service) bool
	// summary is its admin card.
	summary(ctx context.Context, s *Service) ProviderSummary
	// checkoutInvoice opens (or reuses) the checkout's invoice through it;
	// invs are the checkout's invoices so far, none credited.
	checkoutInvoice(ctx context.Context, s *Service, token string, c domain.CryptoCheckout, invs []domain.CryptoInvoice) (domain.CryptoInvoice, error)
	// checkNow re-reads one of its invoices now ("I have paid").
	checkNow(ctx context.Context, s *Service, inv domain.CryptoInvoice) (domain.CryptoInvoice, error)
	// setEnabled switches it on or off (dryRun: only validates).
	setEnabled(ctx context.Context, s *Service, on bool, expectedVersion int64, actor string, dryRun bool) (ProviderCheck, error)
}

// paymentProviders is the registry, ordered by name (no provider comes
// first because of who it is).
var paymentProviders = sortProviders([]paymentProvider{nowPaymentsProvider{}})

func sortProviders(ps []paymentProvider) []paymentProvider {
	sort.SliceStable(ps, func(i, j int) bool {
		return strings.ToLower(ps[i].Info().Name) < strings.ToLower(ps[j].Info().Name)
	})
	return ps
}

func providerByID(id string) (paymentProvider, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range paymentProviders {
		if p.Info().ID == id {
			return p, true
		}
	}
	return nil, false
}

// normProviderList keeps the registered provider ids of a stored list, in
// registry order (an unknown one, like the removed "hotwallet", is dropped).
func normProviderList(list string) string {
	var out []string
	for _, p := range paymentProviders {
		if id := p.Info().ID; domain.CryptoProviderEnabled(list, id) {
			out = append(out, id)
		}
	}
	return strings.Join(out, ",")
}

// ProviderName is a provider's display name (the id when it is unknown, ""
// for the removed server wallet's invoices).
func ProviderName(id string) string {
	if p, ok := providerByID(id); ok {
		return p.Info().Name
	}
	return id
}

// ProviderInfos lists every provider the server has, in registry order.
func ProviderInfos() []ProviderInfo {
	out := make([]ProviderInfo, 0, len(paymentProviders))
	for _, p := range paymentProviders {
		out = append(out, p.Info())
	}
	return out
}

// CheckoutMethods are the methods the checkout offers now: the providers
// that are switched on and can take payments, in registry order. Empty =
// payments are not available on this server.
func (s *Service) CheckoutMethods() []CheckoutMethod {
	if s == nil {
		return nil
	}
	var out []CheckoutMethod
	for _, p := range paymentProviders {
		if !p.ready(s) {
			continue
		}
		info := p.Info()
		out = append(out, CheckoutMethod{ID: info.ID, Title: info.MethodTitle, Hint: info.MethodHint, Kind: info.Kind,
			Provider: info.Name, TestMode: p.testMode(s)})
	}
	return out
}

// checkoutMethod is the ready provider of method id.
func (s *Service) checkoutMethod(id string) (paymentProvider, error) {
	p, ok := providerByID(id)
	if !ok {
		return nil, ErrUnknownCoin
	}
	if !p.ready(s) {
		return nil, ErrMethodUnavailable
	}
	return p, nil
}

// Providers lists the admin panel's provider cards, in registry order.
func (s *Service) Providers(ctx context.Context) []ProviderSummary {
	out := make([]ProviderSummary, 0, len(paymentProviders))
	for _, p := range paymentProviders {
		sum := p.summary(ctx, s)
		if sum.Problems == nil {
			sum.Problems = []string{}
		}
		if sum.Setup == nil {
			sum.Setup = []string{}
		}
		out = append(out, sum)
	}
	return out
}

// PaymentsOverview is the admin panel's Payments section: the providers,
// the methods the checkout offers and the general pricing.
func (s *Service) PaymentsOverview(ctx context.Context) (PaymentsOverview, error) {
	if s == nil {
		return PaymentsOverview{}, errors.New("payments are not wired")
	}
	methods := s.CheckoutMethods()
	if methods == nil {
		methods = []CheckoutMethod{}
	}
	return PaymentsOverview{Available: len(methods) > 0, Methods: methods, Providers: s.Providers(ctx), Pricing: s.pricing()}, nil
}

// SetProviderEnabled switches one provider on or off without touching its
// settings or the other providers. dryRun only validates. Switching on
// needs the provider set up; switching off stops new payments through it
// only (see the file comment).
func (s *Service) SetProviderEnabled(ctx context.Context, id string, on bool, expectedVersion int64, actor string, dryRun bool) (ProviderCheck, error) {
	if s == nil {
		return ProviderCheck{}, errors.New("payments are not wired")
	}
	p, ok := providerByID(id)
	if !ok {
		return ProviderCheck{}, ErrUnknownProvider
	}
	return p.setEnabled(ctx, s, on, expectedVersion, actor, dryRun)
}

// pricing is the general pricing view.
func (s *Service) pricing() PricingView {
	var v ProviderView
	s.cfgMu.Lock()
	v.PackagesSetting, v.SettingsVersion, v.ApplyError = s.packagesSettingLocked(), s.override.Version, s.applyErr
	s.cfgMu.Unlock()
	v.PackageRows, v.Packages = []PackageRow{}, []string{}
	s.fillPackages(&v)
	return PricingView{Currency: "USD", PackagesSetting: v.PackagesSetting, SettingsVersion: v.SettingsVersion,
		PackageRows: v.PackageRows, MinimumUSD: v.MinimumUSD, MinimumNote: v.MinimumNote, ApplyError: v.ApplyError}
}

// --- NOWPayments ---------------------------------------------------------------

// nowPaymentsProvider is the NOWPayments module (provider.go).
type nowPaymentsProvider struct{}

func (nowPaymentsProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:        ProviderNowPayments,
		Name:      "NOWPayments",
		Kind:      ProviderKindCrypto,
		KindLabel: "Crypto",
		Summary: "A crypto payment processor. Buyers pay on its hosted page with the coin they choose; " +
			"it converts the payment and sends it to the payout wallet you set in its dashboard.",
		Website:   "https://nowpayments.io",
		Dashboard: "https://account.nowpayments.io",
		Setup: []string{
			"Create an account at account.nowpayments.io (for test payments: account-sandbox.nowpayments.io) and set your payout wallet there.",
			"Create an API key under Settings › Payments › API keys.",
			"Generate the IPN secret under Settings › Payments › Instant payment notifications.",
			"Paste both here and press Test connection. The server sends its callback URL with every invoice, so nothing else needs entering in the dashboard.",
		},
		Fees: "NOWPayments charges a service fee plus the network fee of each payment. " +
			"You choose below whether the buyer pays them on top of the price or they come out of your payout.",
		MethodTitle:            "Crypto",
		MethodHint:             "BTC, ETH, USDT, USDC, LTC, TRX and many more coins",
		SupportsConnectionTest: true,
		SupportsTestMode:       true,
	}
}

func (nowPaymentsProvider) ready(s *Service) bool { return s.npActive() != nil }

func (nowPaymentsProvider) testMode(s *Service) bool {
	if rt := s.npActive(); rt != nil {
		return rt.sandbox
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.provider.NowPaymentsSandbox
}

func (p nowPaymentsProvider) summary(ctx context.Context, s *Service) ProviderSummary {
	out := ProviderSummary{ProviderInfo: p.Info(), Problems: []string{}}
	v, err := s.ProviderView(ctx)
	if err != nil {
		out.State, out.StateText = ProviderStateProblem, err.Error()
		out.Problems = append(out.Problems, err.Error())
		return out
	}
	out.Enabled, out.Ready, out.TestMode = v.Enabled, v.Active, v.Sandbox
	out.Configured = v.APIKeySet && v.IPNSecretSet
	out.Problems = append(out.Problems, v.Problems...)
	out.OpenInvoices, out.NeedsAttention = v.OpenInvoices, v.NeedsAttention
	out.UpdatedBy, out.UpdatedAt, out.SettingsVersion = v.UpdatedBy, v.UpdatedAt, v.Version
	switch {
	case out.Enabled && out.Ready:
		out.State, out.StateText = ProviderStateEnabled, "Taking payments"
		if out.TestMode {
			out.StateText = "Taking test payments (sandbox)"
		}
	case out.Enabled:
		out.State, out.StateText = ProviderStateProblem, "Turned on, but not taking payments"
	case !out.Configured:
		out.State, out.StateText = ProviderStateNotConfigured, "Not set up yet"
	default:
		out.State, out.StateText = ProviderStateDisabled, "Turned off"
	}
	return out
}

func (nowPaymentsProvider) checkoutInvoice(ctx context.Context, s *Service, token string, c domain.CryptoCheckout, invs []domain.CryptoInvoice) (domain.CryptoInvoice, error) {
	rt := s.npActive()
	if rt == nil {
		return domain.CryptoInvoice{}, ErrMethodUnavailable
	}
	return s.npCheckoutInvoice(ctx, rt, token, c, invs)
}

func (nowPaymentsProvider) checkNow(ctx context.Context, s *Service, inv domain.CryptoInvoice) (domain.CryptoInvoice, error) {
	return s.npCheckNow(ctx, inv)
}

func (nowPaymentsProvider) setEnabled(ctx context.Context, s *Service, on bool, expectedVersion int64, actor string, dryRun bool) (ProviderCheck, error) {
	ch := ProviderChange{Enabled: &on, ExpectedVersion: expectedVersion}
	if dryRun {
		return s.CheckProviderSettings(ctx, ch)
	}
	return s.ApplyProviderSettings(ctx, ch, actor)
}
