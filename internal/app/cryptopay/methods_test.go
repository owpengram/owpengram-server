package cryptopay_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/domain"
)

func findProvider(t *testing.T, list []cryptopay.ProviderSummary, id string) cryptopay.ProviderSummary {
	t.Helper()
	for _, p := range list {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("provider %q not listed in %+v", id, list)
	return cryptopay.ProviderSummary{}
}

// The admin panel's provider cards: one per registered provider, switched
// on and off on its own, its settings kept while it is off, and never a
// credential in the card.
func TestPaymentProvidersSwitchIndependently(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()

	ov, err := h.svc.PaymentsOverview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	np := findProvider(t, ov.Providers, cryptopay.ProviderNowPayments)
	if ov.Available || len(ov.Methods) != 0 || np.State != cryptopay.ProviderStateNotConfigured || np.Enabled || np.Configured ||
		np.Kind != cryptopay.ProviderKindCrypto || np.Name != "NOWPayments" || len(np.Setup) == 0 || ov.Pricing.Currency != "USD" ||
		len(ov.Pricing.PackageRows) == 0 {
		t.Fatalf("fresh overview: %+v", ov)
	}
	if _, err := h.svc.SetProviderEnabled(ctx, cryptopay.ProviderNowPayments, true, np.SettingsVersion, "ops", false); err == nil {
		t.Fatal("switched on without credentials")
	}
	if _, err := h.svc.SetProviderEnabled(ctx, "paypal", true, np.SettingsVersion, "ops", true); !errors.Is(err, cryptopay.ErrUnknownProvider) {
		t.Fatalf("unknown provider: %v", err)
	}

	h.selectNowPayments(t)
	ov, _ = h.svc.PaymentsOverview(ctx)
	np = findProvider(t, ov.Providers, cryptopay.ProviderNowPayments)
	if !ov.Available || len(ov.Methods) != 1 || ov.Methods[0].ID != cryptopay.ProviderNowPayments || ov.Methods[0].Title != "Crypto" ||
		!ov.Methods[0].TestMode || np.State != cryptopay.ProviderStateEnabled || !np.Ready || !np.Configured || !np.TestMode {
		t.Fatalf("enabled overview: %+v", ov)
	}
	raw, _ := json.Marshal(ov)
	for _, secret := range []string{npTestKey, npTestSecret} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("a credential in the overview: %s", raw)
		}
	}

	// Dry run: validated, nothing changes.
	if _, err := h.svc.SetProviderEnabled(ctx, cryptopay.ProviderNowPayments, false, np.SettingsVersion, "ops", true); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Enabled() {
		t.Fatal("a dry run switched the provider off")
	}
	// Off: no method, no packages, the settings stay.
	if _, err := h.svc.SetProviderEnabled(ctx, cryptopay.ProviderNowPayments, false, np.SettingsVersion+1, "ops", false); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("stale version: %v", err)
	}
	if _, err := h.svc.SetProviderEnabled(ctx, cryptopay.ProviderNowPayments, false, np.SettingsVersion, "ops", false); err != nil {
		t.Fatal(err)
	}
	ov, _ = h.svc.PaymentsOverview(ctx)
	np = findProvider(t, ov.Providers, cryptopay.ProviderNowPayments)
	if ov.Available || len(ov.Methods) != 0 || h.svc.Enabled() || len(h.svc.Packages()) != 0 || h.svc.CheckoutProvider() != "" ||
		np.State != cryptopay.ProviderStateDisabled || np.Enabled || !np.Configured {
		t.Fatalf("disabled overview: %+v", ov)
	}
	if v, _ := h.svc.ProviderView(ctx); !v.APIKeySet || !v.IPNSecretSet || !v.Sandbox || v.Enabled || v.Provider != cryptopay.ProviderOff {
		t.Fatalf("settings lost while off: %+v", v)
	}
	if _, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 100, FormID: 9}); !errors.Is(err, cryptopay.ErrDisabled) {
		t.Fatalf("checkout while every provider is off: %v", err)
	}
	// On again with the stored settings: nothing to re-enter.
	if _, err := h.svc.SetProviderEnabled(ctx, cryptopay.ProviderNowPayments, true, np.SettingsVersion, "ops", false); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Enabled() || h.svc.CheckoutProvider() != cryptopay.ProviderNowPayments {
		t.Fatal("not back on")
	}
}

// Switching a provider off stops new payments through it, but a payment the
// buyer already started there still completes: the IPN, "check now" and the
// credit work exactly as while it was on (same Stars, same amount).
func TestDisabledProviderStillCompletesStartedPayments(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t)
	token, inv := h.checkout(t)
	if inv.USDCents != 51 || inv.Stars != 100 {
		t.Fatalf("invoice %+v", inv)
	}
	v, _ := h.svc.ProviderView(ctx)
	if _, err := h.svc.SetProviderEnabled(ctx, cryptopay.ProviderNowPayments, false, v.Version, "ops", false); err != nil {
		t.Fatal(err)
	}
	// New payments: refused.
	if _, err := h.svc.CheckoutInvoice(ctx, token, cryptopay.CheckoutCoinNowPayments); !errors.Is(err, cryptopay.ErrDisabled) {
		t.Fatalf("new invoice while off: %v", err)
	}
	if _, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 100, FormID: 8}); !errors.Is(err, cryptopay.ErrDisabled) {
		t.Fatalf("new checkout while off: %v", err)
	}
	// The started payment: in progress, then finished.
	p := npPayment(inv, "confirming")
	p["payment_id"] = json.Number("7001")
	if err := h.ipn(t, p); err != nil {
		t.Fatal(err)
	}
	if got, err := h.svc.CheckoutCheckNow(ctx, token); err != nil || got.Status != domain.CryptoInvoiceSeen {
		t.Fatalf("check now while off: %+v %v", got, err)
	}
	h.api.setPayment("7001", npPayment(inv, "finished"))
	p = npPayment(inv, "finished")
	p["payment_id"] = json.Number("7001")
	if err := h.ipn(t, p); err != nil {
		t.Fatal(err)
	}
	got := h.invoice(t, inv.ID)
	if got.Status != domain.CryptoInvoiceCredited || got.StarsCredited != 100 || got.CreditTxHash != "7001" || h.balance(t) != 100 {
		t.Fatalf("after finished while off: %+v balance %d", got, h.balance(t))
	}
	// The app's receipt still works.
	if r, err := h.svc.PaidCheckout(ctx, token, userID, 7); err != nil || r.Invoice.ID != inv.ID {
		t.Fatalf("receipt while off: %+v %v", r, err)
	}
	// Repeated: still once.
	if err := h.ipn(t, p); err != nil || h.balance(t) != 100 {
		t.Fatalf("repeat: %v balance %d", err, h.balance(t))
	}
}

// An unknown or switched-off method is refused by name, not as "off".
func TestCheckoutMethodMustBeEnabled(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t)
	token, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 100, FormID: 7})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.CheckoutInvoice(ctx, token, "card-provider-that-does-not-exist"); !errors.Is(err, cryptopay.ErrUnknownCoin) {
		t.Fatalf("unknown method: %v", err)
	}
	if got := cryptopay.ProviderName(cryptopay.ProviderNowPayments); got != "NOWPayments" {
		t.Fatalf("name %q", got)
	}
	if infos := cryptopay.ProviderInfos(); len(infos) == 0 || infos[0].MethodTitle == "" {
		t.Fatalf("infos %+v", infos)
	}
}

// A provider list saved by an older server (one id, or the removed
// "hotwallet") keeps working: "nowpayments" is NOWPayments on, anything
// unknown is dropped on the next save.
func TestStoredProviderListCompatibility(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t) // stores "nowpayments", exactly what production holds
	st, _ := h.store.GetProviderSettings(ctx)
	if st.Provider != "nowpayments" {
		t.Fatalf("stored %q", st.Provider)
	}
	st.Provider = "hotwallet,nowpayments"
	saved, err := h.store.SaveProviderSettings(ctx, st, st.Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.svc.LoadOverride(ctx); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Enabled() {
		t.Fatal("NOWPayments off after an unknown id joined the list")
	}
	if _, err := h.svc.SetProviderEnabled(ctx, cryptopay.ProviderNowPayments, true, saved.Version, "ops", false); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.store.GetProviderSettings(ctx); st.Provider != "nowpayments" {
		t.Fatalf("not normalised: %q", st.Provider)
	}
	// The older panel's switch still works.
	v, _ := h.svc.ProviderView(ctx)
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{Provider: cryptopay.ProviderOff, ExpectedVersion: v.Version}, "ops"); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.store.GetProviderSettings(ctx); st.Provider != "" || h.svc.Enabled() {
		t.Fatalf("legacy off: %q", st.Provider)
	}
}
