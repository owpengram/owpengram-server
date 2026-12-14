package cryptopay_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// fakeServerWallet stands in for hotwallet.Manager: xpub is the existing
// wallet's key ("" = none yet); Create makes it the account xpub.
type fakeServerWallet struct {
	xpub    string
	create  string
	created int
}

func (w *fakeServerWallet) XPub(context.Context) (string, error) { return w.xpub, nil }

func (w *fakeServerWallet) PreviewXPub(context.Context) (string, []string, error) {
	if w.xpub != "" {
		return w.xpub, nil, nil
	}
	return w.create, []string{"preview"}, nil
}

func (w *fakeServerWallet) Create(context.Context, string) (string, error) {
	if w.xpub == "" {
		w.xpub = w.create
		w.created++
	}
	return w.xpub, nil
}

type runtimeHarness struct {
	store   *memory.CryptoPayStore
	svc     *cryptopay.Service
	wallet  *fakeServerWallet
	now     time.Time
	headErr error
	builds  int
}

func (h *runtimeHarness) drivers(s cryptopay.Settings) ([]cryptopay.Driver, error) {
	h.builds++
	var out []cryptopay.Driver
	for _, c := range s.Chains {
		f := newFakeChain()
		f.cfg = c
		f.err = h.headErr
		out = append(out, f)
	}
	return out, nil
}

// newRuntimeHarness builds a disabled service over st (a restart when st is
// shared) with a server wallet whose key is xpub ("" = not created yet).
func newRuntimeHarness(t *testing.T, xpub string, st *memory.CryptoPayStore) *runtimeHarness {
	t.Helper()
	h := &runtimeHarness{store: st, now: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC),
		wallet: &fakeServerWallet{xpub: xpub, create: accountXPub(t)}}
	if h.store == nil {
		h.store = memory.NewCryptoPayStore(memory.NewStarsStore())
	}
	var err error
	h.svc, err = cryptopay.NewService(cryptopay.Settings{}, h.store, nil,
		cryptopay.WithClock(func() time.Time { return h.now }), cryptopay.WithDriverFactory(h.drivers))
	if err != nil {
		t.Fatal(err)
	}
	h.svc.SetServerWallet(h.wallet)
	return h
}

func set(v string) cryptopay.FieldChange {
	return cryptopay.FieldChange{Mode: cryptopay.ChangeSet, Value: v}
}

func TestRuntimeSettingsDefaultsAndInProcessApply(t *testing.T) {
	ctx := context.Background()
	h := newRuntimeHarness(t, accountXPub(t), nil)
	if err := h.svc.LoadOverride(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := h.svc.SettingsView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v.Active || v.Enabled.Source != "default" || v.Enabled.Value != "false" || v.RPCURL.Source != "default" || v.Version != 0 ||
		v.Chains.Value != cryptopay.DefaultChains || v.Packages.Value != cryptopay.DefaultPackages || v.Rates.Value != cryptopay.DefaultRates ||
		v.InvoiceTTL.Value != cryptopay.DefaultInvoiceTTL || v.InvoiceTTL.Default != cryptopay.DefaultInvoiceTTL || !v.ServerWallet {
		t.Fatalf("initial view = %+v", v)
	}
	// The wallet works with the server wallet's key while the receiver is off.
	if !v.WalletReady || v.Account != 0 || !strings.HasPrefix(v.KeyID, "evm:") || v.Address0 == "" || len(v.EnableProblems) != 0 {
		t.Fatalf("wallet while disabled = %+v", v)
	}

	// Dry run: nothing saved, nothing applied.
	change := cryptopay.SettingsChange{Enabled: set("true"), Confirmations: set("sepolia=5"), InvoiceTTL: set("30m"),
		Tokens: set("sepolia:USDC:0x1c7D4B196Cb0C7B01d743Fbc6116a902379C7238:6"), Rates: set("ETH:2500,USDC:1"),
		ExplorerURL: set("https://explorer.example")}
	check, err := h.svc.CheckSettings(ctx, change)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(check.Changed, ",") != "enabled,confirmations,explorer_url,tokens,rates,invoice_ttl" || h.svc.Enabled() {
		t.Fatalf("check = %+v enabled=%v", check, h.svc.Enabled())
	}
	if o, _ := h.store.GetSettingsOverride(ctx); o.Version != 0 {
		t.Fatalf("dry run saved version %d", o.Version)
	}

	// Apply: saved as version 1 and running without a restart.
	if _, err := h.svc.ApplySettings(ctx, change, "ops"); err != nil {
		t.Fatal(err)
	}
	s := h.svc.Settings()
	if !h.svc.Enabled() || s.Chains[0].Confirmations != 5 || s.InvoiceTTL != 30*time.Minute || len(s.Chains[0].Tokens) != 1 ||
		len(s.Coins) != 2 || s.Chains[0].ExplorerURL != "https://explorer.example" {
		t.Fatalf("not applied: enabled=%v settings=%+v", h.svc.Enabled(), s)
	}
	v, _ = h.svc.SettingsView(ctx)
	if !v.Active || v.Enabled.Source != "panel" || v.Confirmations.Source != "panel" || v.Tokens.Source != "panel" || v.Version != 1 || v.UpdatedBy != "ops" {
		t.Fatalf("view after apply = %+v", v)
	}
	// Invoices work on the new configuration.
	inv, err := h.svc.CreateInvoice(ctx, userID, 100, "sepolia:ETH")
	if err != nil {
		t.Fatal(err)
	}
	if inv.KeyID != v.KeyID || inv.ExpiresAt.Sub(inv.CreatedAt) != 30*time.Minute {
		t.Fatalf("invoice = %+v", inv)
	}

	// Optimistic locking: a stale panel cannot overwrite.
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Enabled: set("false")}, "ops"); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("stale version: %v", err)
	}

	// "Default" clears the field; "env" (sent by older panels) is the same.
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Confirmations: cryptopay.FieldChange{Mode: cryptopay.ChangeDefault},
		InvoiceTTL: cryptopay.FieldChange{Mode: "env"}, ExpectedVersion: 1}, "ops"); err != nil {
		t.Fatal(err)
	}
	v, _ = h.svc.SettingsView(ctx)
	if v.Confirmations.Source != "default" || v.InvoiceTTL.Source != "default" || v.Version != 2 ||
		h.svc.Settings().Chains[0].Confirmations != 3 || h.svc.Settings().InvoiceTTL != time.Hour {
		t.Fatalf("default fallback = %+v", v)
	}

	// A restart applies the saved settings.
	h2 := newRuntimeHarness(t, accountXPub(t), h.store)
	if h2.svc.Enabled() {
		t.Fatal("enabled before LoadOverride")
	}
	if err := h2.svc.LoadOverride(ctx); err != nil {
		t.Fatal(err)
	}
	if !h2.svc.Enabled() || len(h2.svc.Settings().Coins) != 2 {
		t.Fatal("saved settings not applied on restart")
	}
}

// "Enable crypto payments" creates the server wallet (the dry run creates
// nothing) and turns crypto payments on with the built-in testnet defaults.
func TestEnableWithServerWalletUsesBuiltInDefaults(t *testing.T) {
	ctx := context.Background()
	h := newRuntimeHarness(t, "", nil)
	if err := h.svc.LoadOverride(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ := h.svc.SettingsView(ctx)
	if v.ServerWallet || v.WalletReady || len(v.EnableProblems) != 0 {
		t.Fatalf("before enable = %+v", v)
	}
	if _, err := h.svc.EnableWithServerWallet(ctx, 0, "ops", true); err != nil || h.wallet.created != 0 || h.svc.Enabled() {
		t.Fatalf("dry run: err=%v created=%d enabled=%v", err, h.wallet.created, h.svc.Enabled())
	}
	check, err := h.svc.EnableWithServerWallet(ctx, 0, "ops", false)
	if err != nil {
		t.Fatal(err)
	}
	s := h.svc.Settings()
	if h.wallet.created != 1 || !s.Enabled || !s.Testnet() || s.Chains[0].Key != "sepolia" || len(s.Packages) != 15 || len(check.Warnings) == 0 {
		t.Fatalf("enabled: created=%d settings=%+v warnings=%v", h.wallet.created, s, check.Warnings)
	}
	if check.KeyID == "" || check.KeyID != s.KeyID || !h.svc.HasServerWallet() {
		t.Fatalf("key: check=%q settings=%q", check.KeyID, s.KeyID)
	}
}

func TestRuntimeSettingsRefusals(t *testing.T) {
	ctx := context.Background()
	h := newRuntimeHarness(t, accountXPub(t), nil)
	if err := h.svc.LoadOverride(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Enabled: set("true")}, "ops"); err != nil {
		t.Fatal(err)
	}

	// An RPC endpoint serving another chain is refused; an unreachable one
	// is a warning.
	h.headErr = cryptopay.ErrChainMismatch
	if _, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{RPCURL: set("https://rpc.example/abc"), ExpectedVersion: 1}); !errors.Is(err, cryptopay.ErrChainMismatch) {
		t.Fatalf("chain mismatch: %v", err)
	}
	h.headErr = errors.New("connection refused")
	check, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{RPCURL: set("https://rpc.example/abc"), ExpectedVersion: 1})
	if err != nil || len(check.Warnings) == 0 {
		t.Fatalf("unreachable RPC: %v %+v", err, check.Warnings)
	}
	h.headErr = nil

	for name, ch := range map[string]cryptopay.SettingsChange{
		"bad ttl":     {InvoiceTTL: set("2m")},
		"bad poll":    {PollInterval: set("soon")},
		"bad tokens":  {Tokens: set("sepolia:USDC:nothex:6")},
		"bad mode":    {Tokens: cryptopay.FieldChange{Mode: "maybe"}},
		"http explor": {ExplorerURL: set("http://sepolia.etherscan.io")},
	} {
		ch.ExpectedVersion = 1
		if _, err := h.svc.CheckSettings(ctx, ch); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Timing is validated even while crypto payments are off.
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Enabled: set("false"), ExpectedVersion: 1}, "ops"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{LateWindow: set("2000h"), ExpectedVersion: 2}); err == nil {
		t.Fatal("bad late window accepted while off")
	}
}

// Settings saved before the panel-only configuration (the old xpub column,
// fields that no longer exist) load fine; settings that cannot be used turn
// crypto payments off with the reason in the panel, without failing.
func TestRuntimeSettingsInvalidStoredSettingsTurnPaymentsOff(t *testing.T) {
	ctx := context.Background()
	st := memory.NewCryptoPayStore(memory.NewStarsStore())
	enabled := true
	bad := "not-a-chain!"
	if _, err := st.SaveSettingsOverride(ctx, domain.CryptoPaySettingsOverride{Enabled: &enabled, Chains: &bad}, 0); err != nil {
		t.Fatal(err)
	}
	h := newRuntimeHarness(t, accountXPub(t), st)
	if err := h.svc.LoadOverride(ctx); err == nil {
		t.Fatal("invalid stored settings applied")
	}
	if h.svc.Enabled() {
		t.Fatal("crypto payments on with invalid settings")
	}
	v, err := h.svc.SettingsView(ctx)
	if err != nil || v.ApplyError == "" || len(v.EnableProblems) == 0 {
		t.Fatalf("apply error not shown: %v %+v", err, v)
	}
}

// Open invoices of a key that is not the server wallet's (e.g. from the
// retired watch-only mode) neither break the settings view nor block a
// change; they are listed as not current.
func TestRuntimeSettingsForeignKeyInvoices(t *testing.T) {
	ctx := context.Background()
	h := newRuntimeHarness(t, accountXPub(t), nil)
	if err := h.svc.LoadOverride(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Enabled: set("true")}, "ops"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.CreateInvoice(ctx, domain.CryptoInvoice{UserID: userID, Chain: "sepolia", Asset: "ETH", Decimals: 18,
		KeyID: "evm:440cbe1ec823c2f4cac72441b23caf23", DerivationIndex: 0, Address: "0x000000000000000000000000000000000000bEEF",
		Stars: 100, USDCents: 199, RateUSD: "3000", AmountRaw: "1", ReceivedRaw: "0", ConfirmedRaw: "0", SurplusRaw: "0", SurplusResolvedRaw: "0",
		Confirmations: 3, Status: domain.CryptoInvoicePending, CreatedAt: h.now, ExpiresAt: h.now.Add(time.Hour), UpdatedAt: h.now}); err != nil {
		t.Fatal(err)
	}
	v, err := h.svc.SettingsView(ctx)
	if err != nil || len(v.OpenInvoices) != 1 || v.OpenInvoices[0].CurrentKey {
		t.Fatalf("view: %v %+v", err, v.OpenInvoices)
	}
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Packages: set("100:2.49"), ExpectedVersion: 1}, "ops"); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.SyncOnce(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestMasking(t *testing.T) {
	if got := cryptopay.MaskRPCURL("sepolia=https://eth-sepolia.g.alchemy.com/v2/SECRETKEY,base=https://user:pw@base.example/?k=1"); strings.Contains(got, "SECRET") ||
		strings.Contains(got, "pw") || got != "sepolia=https://eth-sepolia.g.alchemy.com/…,base=https://base.example/…" {
		t.Fatalf("MaskRPCURL = %q", got)
	}
	ch := cryptopay.SettingsChange{RPCURL: set("https://rpc.example/v2/SECRETKEY")}.Redacted()
	if strings.Contains(ch.RPCURL.Value, "SECRET") {
		t.Fatalf("Redacted = %+v", ch)
	}
}
