package wallet_test

import (
	"context"
	"encoding/hex"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/evm"
	"telesrv/internal/app/cryptopay/hdkey"
	"telesrv/internal/app/cryptopay/hotwallet"
	"telesrv/internal/app/cryptopay/wallet"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type fakeRPC struct {
	mu       sync.Mutex
	balances map[string]*big.Int
	nonces   map[string]uint64
	sent     []evm.SignedTx
}

func (f *fakeRPC) ChainID(context.Context) (uint64, error) { return 11155111, nil }
func (f *fakeRPC) GasPrice(context.Context) (*big.Int, error) {
	return big.NewInt(1_000_000_000), nil
}
func (f *fakeRPC) NonceAt(_ context.Context, a string) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nonces[strings.ToLower(a)], nil
}
func (f *fakeRPC) Balance(_ context.Context, a string) (*big.Int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b := f.balances[strings.ToLower(a)]; b != nil {
		return new(big.Int).Set(b), nil
	}
	return new(big.Int), nil
}
func (f *fakeRPC) TokenBalance(context.Context, string, string) (*big.Int, error) {
	return new(big.Int), nil
}
func (f *fakeRPC) EstimateGas(context.Context, string, string, string) (uint64, error) {
	return 60000, nil
}
func (f *fakeRPC) SendRawTransaction(_ context.Context, raw string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := hex.DecodeString(strings.TrimPrefix(raw, "0x"))
	if err != nil {
		return "", err
	}
	tx, err := evm.DecodeSigned(b)
	if err != nil {
		return "", err
	}
	f.sent = append(f.sent, tx)
	// The coins leave the address.
	delete(f.balances, strings.ToLower(tx.From))
	return tx.Hash, nil
}

type offlineDriver struct{ *evm.Driver }

func (offlineDriver) Head(context.Context) (int64, error) { return 1000, nil }

func drivers(s cryptopay.Settings) ([]cryptopay.Driver, error) {
	var out []cryptopay.Driver
	for _, c := range s.Chains {
		out = append(out, offlineDriver{evm.New(c, s.KeyRoot)})
	}
	return out, nil
}

// legacyXPub is the watch-only key prod used before the server wallet: the
// "test test ... junk" account 0 (cryptopay testdata vectors).
const legacyXPub = "xpub6Ce9NcJvTk36xtLSrJLZqE7wtgA5deCeYs7rSQtreh4cj6ByPtrg9sD7V2FNFLPnf8heNP3FGkeV9qwfzvZNSd54JoNXVsXFYSYwHsnJxqP"

// legacyInvoice stores an open invoice of the retired watch-only key, as
// prod's database still has them.
func legacyInvoice(t *testing.T, st *memory.CryptoPayStore, now time.Time) domain.CryptoInvoice {
	t.Helper()
	pub, err := hdkey.Parse(legacyXPub)
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := hdkey.ExternalChain(pub)
	if err != nil {
		t.Fatal(err)
	}
	c0, err := root.Child(0)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := st.CreateInvoice(context.Background(), domain.CryptoInvoice{UserID: 7, Chain: "sepolia", Asset: "ETH", Decimals: 18,
		KeyID: "evm:" + root.ID(), DerivationIndex: 0, Address: hdkey.EthereumAddress(c0.PublicKey()),
		Stars: 100, USDCents: 199, RateUSD: "3000", AmountRaw: "663333333333334", ReceivedRaw: "0", ConfirmedRaw: "0", SurplusRaw: "0",
		SurplusResolvedRaw: "0", Confirmations: 3, Status: domain.CryptoInvoicePending, CreatedAt: now, ExpiresAt: now.Add(time.Hour), UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// The one-button flow end to end: "Enable crypto payments" creates the
// server wallet and writes its key to .env, with nothing configured but
// the built-in defaults (and an RPC URL); invoices use the server wallet;
// an open invoice of the retired watch-only key breaks nothing and is
// listed as another key; the withdrawal signs and sends only from the
// server wallet's addresses; the recovery phrase opens.
func TestServerWalletEnableReceiveWithdraw(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st := memory.NewCryptoPayStore(memory.NewStarsStore())

	rpcURL := "http://rpc.invalid"
	if _, err := st.SaveSettingsOverride(ctx, domain.CryptoPaySettingsOverride{RPCURL: &rpcURL}, 0); err != nil {
		t.Fatal(err)
	}
	legacyInv := legacyInvoice(t, st, now)
	cp, err := cryptopay.NewService(cryptopay.Settings{}, st, nil, cryptopay.WithDriverFactory(drivers), cryptopay.WithClock(clock))
	if err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(envFile, []byte("TELESRV_LISTEN=0.0.0.0:2398\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hot := hotwallet.NewManager(st, "", envFile, nil)
	cp.SetServerWallet(hot)
	if err := cp.LoadOverride(ctx); err != nil {
		t.Fatalf("does not load: %v", err)
	}
	if cp.Enabled() || cp.HasServerWallet() {
		t.Fatal("enabled without the server wallet")
	}

	rpc := &fakeRPC{balances: map[string]*big.Int{}, nonces: map[string]uint64{}}
	w := wallet.New(cp, st, wallet.WithServerWallet(hot), wallet.WithClock(clock), wallet.WithRPC(func(string) evm.SweepRPC { return rpc }))

	view, _ := cp.SettingsView(ctx)
	// Dry run: nothing created, nothing written.
	check, err := w.Enable(ctx, view.Version, "owner", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(check.Warnings) == 0 || cp.HasServerWallet() {
		t.Fatalf("dry run: %+v", check.Warnings)
	}
	if b, _ := os.ReadFile(envFile); strings.Contains(string(b), hotwallet.WalletKeyEnv) {
		t.Fatal("dry run wrote the wallet key")
	}

	if _, err := w.Enable(ctx, view.Version, "owner", false); err != nil {
		t.Fatal(err)
	}
	if !cp.HasServerWallet() || !cp.Enabled() {
		t.Fatal("not enabled with the server wallet")
	}
	info, err := w.ServerWalletInfo(ctx)
	if err != nil || !info.Exists || !info.KeyReady || cp.Settings().KeyID != info.KeyID {
		t.Fatalf("info = %+v err=%v key=%s", info, err, cp.Settings().KeyID)
	}
	if b, _ := os.ReadFile(envFile); !strings.Contains(string(b), hotwallet.WalletKeyEnv+"=") {
		t.Fatal("wallet key not written to .env")
	}
	sv, _ := cp.SettingsView(ctx)
	if !sv.ServerWallet || sv.KeyID != info.KeyID || len(sv.OpenInvoices) != 1 || sv.OpenInvoices[0].CurrentKey {
		t.Fatalf("settings view: server=%v key=%q open=%+v", sv.ServerWallet, sv.KeyID, sv.OpenInvoices)
	}

	// New invoices use the server wallet; the old one keeps its key.
	newInv, err := cp.CreateInvoice(ctx, 8, 100, "sepolia:ETH")
	if err != nil {
		t.Fatal(err)
	}
	if newInv.KeyID != info.KeyID || legacyInv.KeyID == info.KeyID || newInv.DerivationIndex != 0 {
		t.Fatalf("keys: new=%s legacy=%s", newInv.KeyID, legacyInv.KeyID)
	}
	pub, _ := hdkey.Parse(info.XPub)
	root, _, _ := hdkey.ExternalChain(pub)
	c0, _ := root.Child(0)
	if !strings.EqualFold(newInv.Address, hdkey.EthereumAddress(c0.PublicKey())) {
		t.Fatal("new invoice address is not the server wallet's #0")
	}

	// A restart: the wallet key comes from .env now; everything loads.
	b, _ := os.ReadFile(envFile)
	line := string(b)[strings.Index(string(b), hotwallet.WalletKeyEnv+"="):]
	keyText := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(line, "\n", 2)[0], hotwallet.WalletKeyEnv+"="))
	cp2, _ := cryptopay.NewService(cryptopay.Settings{}, st, nil, cryptopay.WithDriverFactory(drivers), cryptopay.WithClock(clock))
	hot2 := hotwallet.NewManager(st, keyText, envFile, nil)
	cp2.SetServerWallet(hot2)
	if err := cp2.LoadOverride(ctx); err != nil || !cp2.Enabled() || cp2.Settings().KeyID != info.KeyID {
		t.Fatalf("restart: %v enabled=%v", err, cp2.Enabled())
	}
	w2 := wallet.New(cp2, st, wallet.WithServerWallet(hot2), wallet.WithClock(clock), wallet.WithRPC(func(string) evm.SweepRPC { return rpc }))

	// Funds on both keys; only the server wallet's are withdrawn.
	rpc.balances[strings.ToLower(newInv.Address)] = big.NewInt(20_000_000_000_000_000)
	rpc.balances[strings.ToLower(legacyInv.Address)] = big.NewInt(30_000_000_000_000_000)
	dest := "0x000000000000000000000000000000000000dEaD"
	if _, err := w2.HotWithdraw(ctx, wallet.HotWithdrawRequest{Chain: "sepolia", To: newInv.Address}, "owner", wallet.SweepManual, true); err == nil {
		t.Fatal("withdrawal to an own deposit address")
	}
	if _, err := w2.HotWithdraw(ctx, wallet.HotWithdrawRequest{Chain: "sepolia", To: "0x000000000000000000000000000000000000dead0"}, "owner", wallet.SweepManual, true); err == nil {
		t.Fatal("bad destination accepted")
	}
	dry, err := w2.HotWithdraw(ctx, wallet.HotWithdrawRequest{Chain: "sepolia", To: dest}, "owner", wallet.SweepManual, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(dry.Transactions) != 1 || len(rpc.sent) != 0 || !strings.EqualFold(dry.Transactions[0].From, newInv.Address) {
		t.Fatalf("dry run = %+v sent=%d", dry, len(rpc.sent))
	}
	res, err := w2.HotWithdraw(ctx, wallet.HotWithdrawRequest{Chain: "sepolia", To: dest}, "owner", wallet.SweepManual, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Sent != 1 || len(rpc.sent) != 1 || !strings.EqualFold(rpc.sent[0].From, newInv.Address) || rpc.sent[0].ChainID != 11155111 ||
		hex.EncodeToString(rpc.sent[0].Tx.To) != strings.ToLower(dest[2:]) {
		t.Fatalf("withdraw = %+v sent=%+v", res, rpc.sent)
	}
	v, err := w2.View(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Sweeps) != 1 || v.Sweeps[0].Kind != wallet.SweepManual || v.Sweeps[0].Actor != "owner" || len(v.Sweeps[0].TxHashes) != 1 ||
		v.ServerWallet == nil || !v.ServerWallet.KeyReady {
		t.Fatalf("view sweeps = %+v wallet=%+v", v.Sweeps, v.ServerWallet)
	}
	// The legacy address is listed (not sweepable here).
	legacySeen := false
	for _, a := range v.Chains[0].Addresses {
		if strings.EqualFold(a.Address, legacyInv.Address) {
			legacySeen = !a.CurrentKey
		}
	}
	if !legacySeen {
		t.Fatal("legacy address not listed as another key")
	}
	if tot := v.Chains[0].Totals; len(tot) == 0 || tot[0].Raw != "30000000000000000" {
		t.Fatalf("totals = %+v (the other key's coins stay where they are)", tot)
	}

	phrase, err := w2.RecoveryPhrase(ctx)
	if err != nil || len(strings.Fields(phrase)) != 24 || hotwallet.ValidateMnemonic(phrase) != nil {
		t.Fatalf("recovery phrase: %v", err)
	}

	// Without the key: receiving works, withdrawing does not.
	cp3, _ := cryptopay.NewService(cryptopay.Settings{}, st, nil, cryptopay.WithDriverFactory(drivers), cryptopay.WithClock(clock))
	hot3 := hotwallet.NewManager(st, "", "", nil)
	cp3.SetServerWallet(hot3)
	if err := cp3.LoadOverride(ctx); err != nil || !cp3.Enabled() {
		t.Fatalf("without the key: %v", err)
	}
	w3 := wallet.New(cp3, st, wallet.WithServerWallet(hot3), wallet.WithRPC(func(string) evm.SweepRPC { return rpc }))
	rpc.balances[strings.ToLower(newInv.Address)] = big.NewInt(20_000_000_000_000_000)
	if _, err := w3.HotWithdraw(ctx, wallet.HotWithdrawRequest{Chain: "sepolia", To: dest}, "owner", wallet.SweepManual, true); err == nil ||
		!strings.Contains(err.Error(), hotwallet.WalletKeyEnv) {
		t.Fatalf("withdrawal without the key: %v", err)
	}
}

func TestAutoSweep(t *testing.T) {
	ctx := context.Background()
	st := memory.NewCryptoPayStore(memory.NewStarsStore())
	key, _ := hotwallet.GenerateWalletKey()
	hot := hotwallet.NewManager(st, key, "", nil)
	rpcURL := "http://rpc.invalid"
	if _, err := st.SaveSettingsOverride(ctx, domain.CryptoPaySettingsOverride{RPCURL: &rpcURL}, 0); err != nil {
		t.Fatal(err)
	}
	cp, _ := cryptopay.NewService(cryptopay.Settings{}, st, nil, cryptopay.WithDriverFactory(drivers))
	cp.SetServerWallet(hot)
	if err := cp.LoadOverride(ctx); err != nil {
		t.Fatal(err)
	}
	rpc := &fakeRPC{balances: map[string]*big.Int{}, nonces: map[string]uint64{}}
	w := wallet.New(cp, st, wallet.WithServerWallet(hot), wallet.WithRPC(func(string) evm.SweepRPC { return rpc }))
	if _, err := w.Enable(ctx, 1, "owner", false); err != nil {
		t.Fatal(err)
	}
	cold := "0x1111111111111111111111111111111111111111"
	set := func(v string) cryptopay.FieldChange {
		return cryptopay.FieldChange{Mode: cryptopay.ChangeSet, Value: v}
	}
	if _, err := w.ApplySettings(ctx, cryptopay.SettingsChange{AutoSweepTo: set("0x123"), ExpectedVersion: 2}, "owner"); err == nil {
		t.Fatal("bad auto-sweep address accepted")
	}
	if _, err := w.ApplySettings(ctx, cryptopay.SettingsChange{AutoSweepTo: set(cold), AutoSweepMin: set("0.05"), ExpectedVersion: 2}, "owner"); err != nil {
		t.Fatal(err)
	}
	inv, err := cp.CreateInvoice(ctx, 7, 100, "sepolia:ETH")
	if err != nil {
		t.Fatal(err)
	}
	// Below the threshold: nothing.
	rpc.balances[strings.ToLower(inv.Address)] = big.NewInt(40_000_000_000_000_000)
	w.AutoSweepOnce(ctx)
	if len(rpc.sent) != 0 {
		t.Fatal("swept below the threshold")
	}
	rpc.balances[strings.ToLower(inv.Address)] = big.NewInt(60_000_000_000_000_000)
	w.AutoSweepOnce(ctx)
	if len(rpc.sent) != 1 || hex.EncodeToString(rpc.sent[0].Tx.To) != strings.TrimPrefix(cold, "0x") {
		t.Fatalf("auto-sweep sent %+v", rpc.sent)
	}
	sweeps, _ := st.ListSweeps(ctx, 10)
	if len(sweeps) != 1 || sweeps[0].Kind != wallet.SweepAuto {
		t.Fatalf("sweeps = %+v", sweeps)
	}
}
