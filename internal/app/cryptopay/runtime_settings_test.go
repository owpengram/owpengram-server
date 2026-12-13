package cryptopay_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/hdkey"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// otherAccountXPub is a second, different depth-3 xpub.
func otherAccountXPub(t *testing.T) string {
	t.Helper()
	master, err := hdkey.Parse("xpub661MyMwAqRbcFW31YEwpkMuc5THy2PSt5bDMsktWQcFF8syAmRUapSCGu8ED9W6oDMSgv6Zz8idoc4a6mr8BDzTJY47LJhkJ8UB7WEGuduB")
	if err != nil {
		t.Fatal(err)
	}
	c, err := master.Child(7)
	if err != nil {
		t.Fatal(err)
	}
	return hdkey.New(hdkey.MainnetVersion(), 3, [4]byte{9, 9, 9, 9}, hdkey.HardenedOffset, c.ChainCode, c.PublicKey()).String()
}

type runtimeHarness struct {
	store   *memory.CryptoPayStore
	svc     *cryptopay.Service
	env     cryptopay.RawSettings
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

func newRuntimeHarness(t *testing.T, env cryptopay.RawSettings, st *memory.CryptoPayStore) *runtimeHarness {
	t.Helper()
	h := &runtimeHarness{store: st, env: env, now: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)}
	if h.store == nil {
		h.store = memory.NewCryptoPayStore(memory.NewStarsStore())
	}
	settings, err := cryptopay.ParseSettings(env)
	if err != nil {
		t.Fatal(err)
	}
	drivers, _ := h.drivers(settings)
	h.svc, err = cryptopay.NewService(settings, h.store, drivers,
		cryptopay.WithClock(func() time.Time { return h.now }), cryptopay.WithDriverFactory(h.drivers))
	if err != nil {
		t.Fatal(err)
	}
	h.svc.SetEnvSettings(env)
	return h
}

func set(v string) cryptopay.FieldChange {
	return cryptopay.FieldChange{Mode: cryptopay.ChangeSet, Value: v}
}

func TestRuntimeSettingsPrecedenceAndInProcessApply(t *testing.T) {
	ctx := context.Background()
	env := baseRaw(t)
	env.Enabled = false
	h := newRuntimeHarness(t, env, nil)
	if err := h.svc.LoadOverride(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := h.svc.SettingsView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v.Active || v.Enabled.Source != "env" || v.Enabled.Value != "false" || v.RPCURL.Source != "default" || v.Version != 0 {
		t.Fatalf("initial view = %+v", v)
	}
	// The wallet works with the configured key while the receiver is off.
	if !v.WalletReady || v.Account != 0 || !strings.HasPrefix(v.KeyID, "evm:") || v.Address0 == "" {
		t.Fatalf("wallet while disabled = %+v", v)
	}
	if strings.Contains(v.XPub.Value, accountXPub(t)) || !strings.Contains(v.XPub.Value, "…") {
		t.Fatalf("xpub not masked: %q", v.XPub.Value)
	}

	// Dry run: nothing saved, nothing applied.
	check, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{Enabled: set("true"), Confirmations: set("sepolia=5")})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(check.Changed, ",") != "enabled,confirmations" || h.svc.Enabled() {
		t.Fatalf("check = %+v enabled=%v", check, h.svc.Enabled())
	}
	if o, _ := h.store.GetSettingsOverride(ctx); o.Version != 0 {
		t.Fatalf("dry run saved version %d", o.Version)
	}

	// Apply: saved as version 1 and running without a restart.
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Enabled: set("true"), Confirmations: set("sepolia=5")}, "ops"); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Enabled() || h.svc.Settings().Chains[0].Confirmations != 5 {
		t.Fatalf("not applied: enabled=%v settings=%+v", h.svc.Enabled(), h.svc.Settings().Chains)
	}
	v, _ = h.svc.SettingsView(ctx)
	if !v.Active || v.Enabled.Source != "panel" || v.Enabled.EnvValue != "false" || v.Confirmations.Source != "panel" || v.Version != 1 || v.UpdatedBy != "ops" {
		t.Fatalf("view after apply = %+v", v)
	}
	// Invoices work on the new configuration.
	if _, err := h.svc.CreateInvoice(ctx, userID, 100, "sepolia:ETH"); err != nil {
		t.Fatal(err)
	}

	// Optimistic locking: a stale panel cannot overwrite.
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Enabled: set("false")}, "ops"); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("stale version: %v", err)
	}

	// "Use .env" drops the override.
	if _, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{Confirmations: cryptopay.FieldChange{Mode: cryptopay.ChangeEnv}, ExpectedVersion: 1}, "ops"); err != nil {
		t.Fatal(err)
	}
	v, _ = h.svc.SettingsView(ctx)
	if v.Confirmations.Source != "default" || v.Version != 2 || h.svc.Settings().Chains[0].Confirmations == 5 {
		t.Fatalf("env fallback = %+v", v)
	}

	// A restart applies the saved settings on top of .env.
	h2 := newRuntimeHarness(t, env, h.store)
	if h2.svc.Enabled() {
		t.Fatal("enabled before LoadOverride")
	}
	if err := h2.svc.LoadOverride(ctx); err != nil {
		t.Fatal(err)
	}
	if !h2.svc.Enabled() {
		t.Fatal("saved settings not applied on restart")
	}
}

func TestRuntimeSettingsRefusals(t *testing.T) {
	ctx := context.Background()
	h := newRuntimeHarness(t, baseRaw(t), nil)

	// Private material is refused and never echoed.
	secret := "xprv9s21ZrQH143K3QTDL4LXw2F7HEK3wJUD2nW2nRk4stbPy6cq3jPPqjiChkVvvNKmPGJxWUtg6LnF5kejMRNNU3TGtRBeJgk33yuGBxrMPHi"
	_, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{XPub: set(secret)})
	if !errors.Is(err, hdkey.ErrPrivateMaterial) || strings.Contains(err.Error(), secret[:20]) {
		t.Fatalf("private key: %v", err)
	}
	if _, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{XPub: set("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about")}); err == nil {
		t.Fatal("seed phrase accepted as xpub")
	}
	if _, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{XPub: set("xpub-garbage")}); err == nil {
		t.Fatal("garbage xpub accepted")
	}

	// An xpub change is refused while invoices of the current key are open.
	inv, err := h.svc.CreateInvoice(ctx, userID, 100, "sepolia:ETH")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{XPub: set(otherAccountXPub(t))}); err == nil || !strings.Contains(err.Error(), "open") {
		t.Fatalf("xpub change with an open invoice: %v", err)
	}
	// ... and allowed once they expired; old invoices keep their key.
	h.now = inv.ExpiresAt.Add(time.Minute)
	check, err := h.svc.ApplySettings(ctx, cryptopay.SettingsChange{XPub: set(otherAccountXPub(t))}, "ops")
	if err != nil {
		t.Fatal(err)
	}
	if !check.KeyChanged || check.KeyID == inv.KeyID || h.svc.Settings().KeyID != check.KeyID {
		t.Fatalf("key change = %+v", check)
	}
	if got := h.invoiceKey(t, inv.ID); got != inv.KeyID {
		t.Fatalf("old invoice key changed to %s", got)
	}

	// An RPC endpoint serving another chain is refused; an unreachable one
	// is a warning.
	h.headErr = cryptopay.ErrChainMismatch
	if _, err := h.svc.CheckSettings(ctx, cryptopay.SettingsChange{RPCURL: set("https://rpc.example/abc"), ExpectedVersion: 1}); !errors.Is(err, cryptopay.ErrChainMismatch) {
		t.Fatalf("chain mismatch: %v", err)
	}
	h.headErr = errors.New("connection refused")
	check, err = h.svc.CheckSettings(ctx, cryptopay.SettingsChange{RPCURL: set("https://rpc.example/abc"), ExpectedVersion: 1})
	if err != nil || len(check.Warnings) == 0 {
		t.Fatalf("unreachable RPC: %v %+v", err, check.Warnings)
	}
}

func (h *runtimeHarness) invoiceKey(t *testing.T, id int64) string {
	t.Helper()
	inv, ok, err := h.store.GetInvoice(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("invoice %d: %v", id, err)
	}
	return inv.KeyID
}

func TestRuntimeSettingsInvalidStoredOverrideKeepsEnv(t *testing.T) {
	ctx := context.Background()
	st := memory.NewCryptoPayStore(memory.NewStarsStore())
	bad := "not-a-chain!"
	if _, err := st.SaveSettingsOverride(ctx, domain.CryptoPaySettingsOverride{Chains: &bad}, 0); err != nil {
		t.Fatal(err)
	}
	h := newRuntimeHarness(t, baseRaw(t), st)
	if err := h.svc.LoadOverride(ctx); err == nil {
		t.Fatal("invalid stored settings applied")
	}
	if !h.svc.Enabled() {
		t.Fatal(".env settings dropped")
	}
	v, _ := h.svc.SettingsView(ctx)
	if v.ApplyError == "" {
		t.Fatal("apply error not shown")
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
	x := accountXPub(t)
	if m := cryptopay.MaskXPub(x); strings.Contains(m, x[8:len(x)-6]) {
		t.Fatalf("MaskXPub = %q", m)
	}
}
