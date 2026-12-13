package main

import (
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/evm"
	"telesrv/internal/app/cryptopay/wallet"
	"telesrv/internal/store/memory"
)

// The admin wallet end to end for a watch-only xpub, with the private half
// played by this tool's signer: the server lists the deposit addresses and
// plans the sweep from the xpub only; this tool signs; the server checks and
// broadcasts -- and refuses anything that is not a sweep to the chosen
// destination by a deposit address of the configured key. (The server
// wallet signs with internal/app/cryptopay/hotwallet and goes through the
// same checks.)

const e2eUSDC = "0x1c7d4b196cb0c7b01d743fbc6116a902379c7238"

type walletRPC struct {
	mu       sync.Mutex
	chainID  uint64
	balances map[string]*big.Int
	tokens   map[string]*big.Int // contract|addr
	nonces   map[string]uint64
	sent     []string
	failCall int // 1-based SendRawTransaction call that fails (0 = none)
	calls    int
}

func (f *walletRPC) ChainID(context.Context) (uint64, error) { return f.chainID, nil }
func (f *walletRPC) GasPrice(context.Context) (*big.Int, error) {
	return big.NewInt(1_000_000_000), nil
}
func (f *walletRPC) NonceAt(_ context.Context, a string) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nonces[strings.ToLower(a)], nil
}
func (f *walletRPC) Balance(_ context.Context, a string) (*big.Int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b := f.balances[strings.ToLower(a)]; b != nil {
		return new(big.Int).Set(b), nil
	}
	return new(big.Int), nil
}
func (f *walletRPC) TokenBalance(_ context.Context, c, a string) (*big.Int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b := f.tokens[strings.ToLower(c)+"|"+strings.ToLower(a)]; b != nil {
		return new(big.Int).Set(b), nil
	}
	return new(big.Int), nil
}
func (f *walletRPC) EstimateGas(context.Context, string, string, string) (uint64, error) {
	return 60000, nil
}
func (f *walletRPC) SendRawTransaction(_ context.Context, raw string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.calls == f.failCall {
		return "", errors.New("nonce too low")
	}
	f.sent = append(f.sent, raw)
	b, err := hex.DecodeString(strings.TrimPrefix(raw, "0x"))
	if err != nil {
		return "", err
	}
	tx, err := evm.DecodeSigned(b)
	if err != nil {
		return "", err
	}
	return tx.Hash, nil
}

// offlineDriver is the real EVM driver (address derivation) with a fixed
// chain head instead of an RPC call.
type offlineDriver struct{ *evm.Driver }

func (offlineDriver) Head(context.Context) (int64, error) { return 1000, nil }

type walletHarness struct {
	cp     *cryptopay.Service
	store  *memory.CryptoPayStore
	rpc    *walletRPC
	wallet *wallet.Service
	ext    *xprv
	addrs  []string
}

func newWalletHarness(t *testing.T) *walletHarness {
	t.Helper()
	seed, err := mnemonicSeed(hardhatMnemonic, "")
	if err != nil {
		t.Fatal(err)
	}
	acct, err := accountKey(seed, 0)
	if err != nil {
		t.Fatal(err)
	}
	ext, err := acct.childKey(0)
	if err != nil {
		t.Fatal(err)
	}
	raw := cryptopay.RawSettings{
		Enabled: true, Chains: "sepolia", RPCURL: "http://rpc.invalid/key123", XPub: acct.neuter().String(),
		Tokens: "sepolia:USDC:" + e2eUSDC + ":6", Packages: cryptopay.DefaultPackages, Rates: "ETH:3000,USDC:1",
		InvoiceTTL: time.Hour, PollInterval: 5 * time.Second, LateWindow: 72 * time.Hour,
	}
	settings, err := cryptopay.ParseSettings(raw)
	if err != nil {
		t.Fatal(err)
	}
	drivers := func(s cryptopay.Settings) ([]cryptopay.Driver, error) {
		var out []cryptopay.Driver
		for _, c := range s.Chains {
			out = append(out, offlineDriver{evm.New(c, s.KeyRoot)})
		}
		return out, nil
	}
	initial, _ := drivers(settings)
	st := memory.NewCryptoPayStore(memory.NewStarsStore())
	cp, err := cryptopay.NewService(settings, st, initial, cryptopay.WithDriverFactory(drivers))
	if err != nil {
		t.Fatal(err)
	}
	cp.SetEnvSettings(raw)
	h := &walletHarness{cp: cp, store: st, ext: ext,
		rpc: &walletRPC{chainID: 11155111, balances: map[string]*big.Int{}, tokens: map[string]*big.Int{}, nonces: map[string]uint64{}}}
	h.wallet = wallet.New(cp, st, wallet.WithRPC(func(url string) evm.SweepRPC {
		if url != "http://rpc.invalid/key123" {
			t.Errorf("wallet used RPC %q", url)
		}
		return h.rpc
	}))
	// Three invoices (two users), so deposit addresses 0..2 exist.
	ctx := context.Background()
	for i, user := range []int64{7, 7, 8} {
		inv, err := cp.CreateInvoice(ctx, user, 100, []string{"sepolia:ETH", "sepolia:USDC", "sepolia:ETH"}[i])
		if err != nil {
			t.Fatal(err)
		}
		h.addrs = append(h.addrs, inv.Address)
	}
	for i, a := range h.addrs {
		k, _ := ext.childKey(uint32(i))
		if !strings.EqualFold(k.address(), a) {
			t.Fatalf("invoice address %d = %s, signer derives %s", i, a, k.address())
		}
	}
	return h
}

func (h *walletHarness) sign(t *testing.T, plan wallet.PlanView) []wallet.SignedInput {
	t.Helper()
	var out []wallet.SignedInput
	for _, ptx := range plan.Transactions {
		k, err := h.ext.childKey(uint32(ptx.Index))
		if err != nil {
			t.Fatal(err)
		}
		if k.address() != ptx.From {
			t.Fatalf("plan from %s, key %s", ptx.From, k.address())
		}
		to, _ := evm.AddressBytes(ptx.To)
		data, _ := hex.DecodeString(strings.TrimPrefix(ptx.Data, "0x"))
		gp, _ := new(big.Int).SetString(ptx.GasPrice, 10)
		val, _ := new(big.Int).SetString(ptx.Value, 10)
		raw, _ := signTx(evm.LegacyTx{Nonce: ptx.Nonce, GasPrice: gp, Gas: ptx.Gas, To: to, Value: val, Data: data}, k.key, plan.NetworkID)
		out = append(out, wallet.SignedInput{Index: ptx.Index, Raw: "0x" + hex.EncodeToString(raw)})
	}
	return out
}

func TestAdminWalletViewPlanSignWithdraw(t *testing.T) {
	h := newWalletHarness(t)
	ctx := context.Background()
	a0, a1, a2 := strings.ToLower(h.addrs[0]), strings.ToLower(h.addrs[1]), strings.ToLower(h.addrs[2])
	h.rpc.balances[a0] = big.NewInt(3_000_000_000_000_000) // 0.003 ETH
	h.rpc.tokens[e2eUSDC+"|"+a1] = big.NewInt(1_990_000)   // 1.99 USDC, no gas
	h.rpc.balances[a2] = big.NewInt(10_000_000_000_000_000)
	h.rpc.tokens[e2eUSDC+"|"+a2] = big.NewInt(500_000)
	h.rpc.nonces[a2] = 3

	view, err := h.wallet.View(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if !view.Ready || !view.Testnet || len(view.Chains) != 1 || view.Account != 0 {
		t.Fatalf("view = %+v", view)
	}
	cw := view.Chains[0]
	if cw.Error != "" || len(cw.Addresses) != 3 || strings.Contains(cw.Chain.RPCURL, "key123") {
		t.Fatalf("chain wallet = %+v", cw)
	}
	totals := map[string]string{}
	for _, b := range cw.Totals {
		totals[b.Symbol] = b.Raw
	}
	if totals["ETH"] != "13000000000000000" || totals["USDC"] != "2490000" {
		t.Fatalf("totals = %v", totals)
	}

	dest := "0x000000000000000000000000000000000000dEaD"
	if _, err := h.wallet.Plan(ctx, "sepolia", h.addrs[1]); err == nil {
		t.Fatal("sweep to an own deposit address accepted")
	}
	plan, err := h.wallet.Plan(ctx, "sepolia", dest)
	if err != nil {
		t.Fatal(err)
	}
	// a0: native; a1: USDC only, but no ETH for gas -> nothing (note);
	// a2: USDC then native.
	var kinds []string
	for _, tx := range plan.Transactions {
		kinds = append(kinds, tx.Kind+":"+tx.Symbol)
	}
	if strings.Join(kinds, ",") != "native:ETH,token:USDC,native:ETH" || len(plan.Notes) == 0 || plan.KeyID != view.KeyID {
		t.Fatalf("plan kinds=%v notes=%v key=%s", kinds, plan.Notes, plan.KeyID)
	}
	if plan.Transactions[1].Nonce != 3 || plan.Transactions[2].Nonce != 4 {
		t.Fatalf("nonces = %d,%d", plan.Transactions[1].Nonce, plan.Transactions[2].Nonce)
	}
	signed := h.sign(t, plan)

	// Dry run checks without sending.
	checked, _, _, err := h.wallet.Check(ctx, wallet.WithdrawRequest{Chain: "sepolia", To: dest, Transactions: signed})
	if err != nil {
		t.Fatal(err)
	}
	if len(checked.Transactions) != 3 || len(h.rpc.sent) != 0 || !checked.Testnet {
		t.Fatalf("checked = %+v sent=%d", checked, len(h.rpc.sent))
	}

	// Tampering: another destination, a foreign key, a wrong index, a
	// duplicate nonce, a foreign chain -- each refused, nothing sent.
	other := "0x1111111111111111111111111111111111111111"
	if _, err := h.wallet.Broadcast(ctx, wallet.WithdrawRequest{Chain: "sepolia", To: other, Transactions: signed}); err == nil {
		t.Fatal("transactions to another destination accepted")
	}
	wrongIndex := append([]wallet.SignedInput(nil), signed...)
	wrongIndex[0].Index = 1
	if _, err := h.wallet.Broadcast(ctx, wallet.WithdrawRequest{Chain: "sepolia", To: dest, Transactions: wrongIndex}); err == nil {
		t.Fatal("transaction attributed to another deposit address accepted")
	}
	dup := append(append([]wallet.SignedInput(nil), signed...), signed[0])
	if _, err := h.wallet.Broadcast(ctx, wallet.WithdrawRequest{Chain: "sepolia", To: dest, Transactions: dup}); err == nil {
		t.Fatal("duplicate nonce accepted")
	}
	seed2, _ := mnemonicSeed("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", "")
	acct2, _ := accountKey(seed2, 0)
	k2, _ := acct2.path(0, 0)
	to, _ := evm.AddressBytes(dest)
	rawForeign, _ := signTx(evm.LegacyTx{Nonce: 0, GasPrice: big.NewInt(1e9), Gas: 21000, To: to, Value: big.NewInt(1)}, k2.key, 11155111)
	if _, err := h.wallet.Broadcast(ctx, wallet.WithdrawRequest{Chain: "sepolia", To: dest,
		Transactions: []wallet.SignedInput{{Index: 0, Raw: "0x" + hex.EncodeToString(rawForeign)}}}); err == nil {
		t.Fatal("transaction from a foreign key accepted")
	}
	k0, _ := h.ext.childKey(0)
	rawMainnet, _ := signTx(evm.LegacyTx{Nonce: 0, GasPrice: big.NewInt(1e9), Gas: 21000, To: to, Value: big.NewInt(1)}, k0.key, 1)
	if _, err := h.wallet.Broadcast(ctx, wallet.WithdrawRequest{Chain: "sepolia", To: dest,
		Transactions: []wallet.SignedInput{{Index: 0, Raw: "0x" + hex.EncodeToString(rawMainnet)}}}); err == nil {
		t.Fatal("transaction for another chain accepted")
	}
	// A token transfer to anyone but the destination is refused even when
	// the outer transaction goes to the configured token contract.
	usdcTo, _ := evm.AddressBytes(e2eUSDC)
	otherTo, _ := evm.AddressBytes(other)
	rawToken, _ := signTx(evm.LegacyTx{Nonce: 0, GasPrice: big.NewInt(1e9), Gas: 60000, To: usdcTo, Value: new(big.Int),
		Data: evm.ERC20TransferData(otherTo, big.NewInt(5))}, k0.key, 11155111)
	if _, err := h.wallet.Broadcast(ctx, wallet.WithdrawRequest{Chain: "sepolia", To: dest,
		Transactions: []wallet.SignedInput{{Index: 0, Raw: "0x" + hex.EncodeToString(rawToken)}}}); err == nil {
		t.Fatal("token transfer to a third party accepted")
	}
	if len(h.rpc.sent) != 0 {
		t.Fatalf("%d transactions sent by refused requests", len(h.rpc.sent))
	}

	res, err := h.wallet.Broadcast(ctx, wallet.WithdrawRequest{Chain: "sepolia", To: dest, Transactions: signed})
	if err != nil {
		t.Fatal(err)
	}
	if res.Sent != 3 || res.Failed != 0 || len(h.rpc.sent) != 3 {
		t.Fatalf("withdraw = %+v sent=%d", res, len(h.rpc.sent))
	}
	for i, tx := range res.Transactions {
		if !tx.Sent || tx.Error != "" || tx.Hash == "" || h.rpc.sent[i] != signed[i].Raw {
			t.Fatalf("tx %d = %+v", i, tx)
		}
	}
}

func TestAdminWalletNoLongerTakesAnXPub(t *testing.T) {
	h := newWalletHarness(t)
	ctx := context.Background()
	seed2, _ := mnemonicSeed("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", "")
	acct2, _ := accountKey(seed2, 0)
	_, err := h.wallet.CheckSettings(ctx, cryptopay.SettingsChange{XPub: cryptopay.FieldChange{Mode: cryptopay.ChangeSet, Value: acct2.neuter().String()}})
	if err == nil || !strings.Contains(err.Error(), "Enable crypto payments") {
		t.Fatalf("xpub set in the panel: %v", err)
	}
	// The server wallet needs one: none is wired here.
	if _, err := h.wallet.HotWithdraw(ctx, wallet.HotWithdrawRequest{Chain: "sepolia", To: "0x000000000000000000000000000000000000dEaD"}, "ops", wallet.SweepManual, true); err == nil {
		t.Fatal("withdrawal without a server wallet")
	}
}

func TestAdminWalletStopsAnAddressAfterAFailedBroadcast(t *testing.T) {
	h := newWalletHarness(t)
	ctx := context.Background()
	a0, a2 := strings.ToLower(h.addrs[0]), strings.ToLower(h.addrs[2])
	h.rpc.balances[a0] = big.NewInt(3_000_000_000_000_000)
	h.rpc.balances[a2] = big.NewInt(10_000_000_000_000_000)
	h.rpc.tokens[e2eUSDC+"|"+a2] = big.NewInt(500_000)
	dest := "0x000000000000000000000000000000000000dEaD"
	plan, err := h.wallet.Plan(ctx, "sepolia", dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Transactions) != 3 || plan.Transactions[1].Index != 2 || plan.Transactions[1].Kind != "token" {
		t.Fatalf("plan = %+v", plan.Transactions)
	}
	h.rpc.failCall = 2 // a2's token transfer
	res, err := h.wallet.Broadcast(ctx, wallet.WithdrawRequest{Chain: "sepolia", To: dest, Transactions: h.sign(t, plan)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Sent != 1 || res.Failed != 2 || !res.Transactions[0].Sent || res.Transactions[1].Sent || res.Transactions[2].Sent ||
		!strings.Contains(res.Transactions[2].Error, "earlier transaction") || h.rpc.calls != 2 {
		t.Fatalf("withdraw = %+v calls=%d", res, h.rpc.calls)
	}
}
