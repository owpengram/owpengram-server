package cryptopay_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func set(v string) cryptopay.FieldChange {
	return cryptopay.FieldChange{Mode: cryptopay.ChangeSet, Value: v}
}

func starsOf(pkgs []cryptopay.Package) []int64 {
	out := make([]int64, 0, len(pkgs))
	for _, p := range pkgs {
		out = append(out, p.Stars)
	}
	return out
}

// The Stars packages: validated by the dry run, saved and applied without a
// restart, version-checked, and back to the built-in default.
func TestPackagesSettingDryRunApplyAndDefault(t *testing.T) {
	ctx := context.Background()
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	h.selectNowPayments(t)
	v, err := h.svc.ProviderView(ctx)
	if err != nil || v.PackagesSetting.Source != "default" || v.PackagesSetting.Value != cryptopay.DefaultPackages || v.SettingsVersion != 0 {
		t.Fatalf("initial view: %+v %v", v, err)
	}
	def, _ := cryptopay.ParsePackages(cryptopay.DefaultPackages)
	if len(h.svc.Packages()) != len(def) {
		t.Fatalf("default packages: %v", starsOf(h.svc.Packages()))
	}

	change := cryptopay.SettingsChange{Packages: set("100:1.99, 500:8.99")}
	check, err := h.svc.CheckSettings(ctx, change)
	if err != nil || strings.Join(check.Changed, ",") != "packages" || len(check.Packages) != 2 {
		t.Fatalf("check: %+v %v", check, err)
	}
	if o, _ := h.store.GetSettingsOverride(ctx); o.Version != 0 {
		t.Fatalf("dry run saved version %d", o.Version)
	}
	if _, err := h.svc.ApplySettings(ctx, change, "ops"); err != nil {
		t.Fatal(err)
	}
	if got := starsOf(h.svc.Packages()); len(got) != 2 || got[0] != 100 || got[1] != 500 {
		t.Fatalf("packages after apply: %v", got)
	}
	v, _ = h.svc.ProviderView(ctx)
	if v.PackagesSetting.Source != "panel" || v.SettingsVersion != 1 || len(v.PackageRows) != 2 || v.PackageRows[0].USD != "$1.99" || !v.PackageRows[0].Offered {
		t.Fatalf("view after apply: %+v", v)
	}

	// A stale version and a bad list are refused.
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Packages: set("100:1")}, "ops"); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("stale version: %v", err)
	}
	for _, bad := range []string{"100", "0:1", "100:-1", "abc"} {
		if _, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{Packages: set(bad), ExpectedVersion: 1}); err == nil {
			t.Fatalf("packages %q accepted", bad)
		}
	}
	if _, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{Packages: cryptopay.FieldChange{Mode: "bogus"}, ExpectedVersion: 1}); err == nil {
		t.Fatal("unknown mode accepted")
	}

	// A restart reads the saved list back.
	h2 := newNPHarness(t, fakeSealer{}, h.store, h.api)
	cryptopay.RefreshNowPaymentsMinimum(ctx, h2.svc)
	if got := starsOf(h2.svc.Packages()); len(got) != 2 {
		t.Fatalf("packages after restart: %v", got)
	}

	// Default (and the legacy "env") clears the panel value.
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Packages: cryptopay.FieldChange{Mode: "env"}, ExpectedVersion: 1}, "ops"); err != nil {
		t.Fatal(err)
	}
	if v, _ := h.svc.ProviderView(ctx); v.PackagesSetting.Source != "default" || v.SettingsVersion != 2 || len(h.svc.Packages()) != len(def) {
		t.Fatalf("after default: %+v", v)
	}
}

// Settings that cannot be used never stop the server: crypto payments stay
// off and the reason is shown.
func TestStoredPackagesInvalidTurnPaymentsOff(t *testing.T) {
	ctx := context.Background()
	st := memory.NewCryptoPayStore(memory.NewStarsStore())
	bad := "not packages"
	if _, err := st.SaveSettingsOverride(ctx, domain.CryptoPaySettingsOverride{Packages: &bad}, 0); err != nil {
		t.Fatal(err)
	}
	h := newNPHarness(t, fakeSealer{}, st, nil)
	v, err := h.svc.ProviderView(ctx)
	if err != nil || len(v.Problems) == 0 {
		t.Fatalf("problem not shown: %+v %v", v, err)
	}
	// Turning crypto payments on is refused until the packages are fixed.
	sb := true
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{Provider: "nowpayments",
		APIKey: npTestKey, IPNSecret: npTestSecret, Sandbox: &sb, ExpectedVersion: v.Version}, "ops"); err == nil || h.svc.Enabled() {
		t.Fatalf("turned on with invalid packages: %v", err)
	}
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Packages: cryptopay.FieldChange{Mode: cryptopay.ChangeDefault}, ExpectedVersion: 1}, "ops"); err != nil {
		t.Fatal(err)
	}
	h.selectNowPayments(t)
	if !h.svc.Enabled() {
		t.Fatal("not on after the packages were fixed")
	}
}

// Startup problems are shown and never fatal.
func TestStartupProblemsShown(t *testing.T) {
	ctx := context.Background()
	svc := cryptopay.NewService(memory.NewCryptoPayStore(memory.NewStarsStore()))
	svc.SetStartupProblems("TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL is not a URL")
	if err := svc.LoadOverride(ctx); err == nil {
		t.Fatal("startup problem not reported")
	}
	if v, err := svc.ProviderView(ctx); err != nil || !strings.Contains(v.ApplyError, "CHECKOUT_BASE_URL") || v.Provider != cryptopay.ProviderOff || svc.Enabled() {
		t.Fatalf("view: %+v %v", v, err)
	}
}
