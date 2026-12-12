package cryptopay_test

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// fakeChain is an in-memory chain: transfers sit in blocks, a reorg removes
// them, head moves by hand.
type fakeChain struct {
	mu        sync.Mutex
	cfg       cryptopay.ChainConfig
	head      int64
	transfers []cryptopay.Transfer
	failed    map[string]bool
	err       error
	scans     int
}

func newFakeChain() *fakeChain {
	native := cryptopay.Asset{Chain: "sepolia", Symbol: "ETH", Decimals: 18}
	return &fakeChain{
		cfg: cryptopay.ChainConfig{
			Key: "sepolia", Kind: "evm", Name: "Sepolia", NetworkID: 11155111, Testnet: true,
			Confirmations: 3, ExplorerURL: "https://sepolia.etherscan.io", Native: native,
		},
		head:   100,
		failed: map[string]bool{},
	}
}

func (f *fakeChain) Chain() cryptopay.ChainConfig { return f.cfg }

func (f *fakeChain) DeriveAddress(i uint32) (string, error) {
	return fmt.Sprintf("0x%040X", uint64(i)+0xA0), nil
}

func (f *fakeChain) NormalizeAddress(a string) string { return strings.ToLower(a) }

func (f *fakeChain) Head(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return 0, f.err
	}
	return f.head, nil
}

func (f *fakeChain) Scan(_ context.Context, _ []byte, watches []cryptopay.Watch) (cryptopay.ScanResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scans++
	if f.err != nil {
		return cryptopay.ScanResult{}, f.err
	}
	want := map[string]bool{}
	for _, w := range watches {
		want[strings.ToLower(w.Address)+"|"+w.Asset.Key()] = true
	}
	var out []cryptopay.Transfer
	for _, t := range f.transfers {
		if t.Height <= f.head && want[strings.ToLower(t.Address)+"|"+t.Asset.Key()] {
			out = append(out, t)
		}
	}
	return cryptopay.ScanResult{Cursor: []byte(fmt.Sprint(f.head)), Head: f.head, ScannedTo: f.head, Transfers: out}, nil
}

func (f *fakeChain) Check(_ context.Context, head int64, refs []cryptopay.TransferRef) ([]cryptopay.TransferState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	out := make([]cryptopay.TransferState, len(refs))
	for i, r := range refs {
		for _, t := range f.transfers {
			if t.TxHash == r.TxHash && t.TxIndex == r.TxIndex && t.Height <= f.head {
				out[i] = cryptopay.TransferState{Found: true, Failed: f.failed[t.TxHash], Height: t.Height, BlockHash: t.BlockHash,
					Confirmations: head - t.Height + 1, Amount: new(big.Int).Set(t.Amount)}
			}
		}
	}
	return out, nil
}

func (f *fakeChain) PaymentURI(_ cryptopay.Asset, addr string, amount *big.Int) string {
	return fmt.Sprintf("ethereum:%s@%d?value=%s", addr, f.cfg.NetworkID, amount)
}

// pay puts a transfer of amount wei into block height.
func (f *fakeChain) pay(addr, tx string, height int64, amount *big.Int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.transfers = append(f.transfers, cryptopay.Transfer{
		Address: strings.ToLower(addr), Asset: f.cfg.Native, TxHash: tx, LogIndex: -1,
		Amount: amount, Height: height, BlockHash: fmt.Sprintf("0xb%d", height),
	})
}

func (f *fakeChain) reorgOut(tx string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kept := f.transfers[:0]
	for _, t := range f.transfers {
		if t.TxHash != tx {
			kept = append(kept, t)
		}
	}
	f.transfers = kept
}

func (f *fakeChain) setHead(h int64) {
	f.mu.Lock()
	f.head = h
	f.mu.Unlock()
}

type recorder struct {
	mu       sync.Mutex
	changed  []domain.CryptoInvoice
	credited []domain.CryptoInvoice
}

func (r *recorder) CryptoInvoiceChanged(_ context.Context, inv domain.CryptoInvoice) {
	r.mu.Lock()
	r.changed = append(r.changed, inv)
	r.mu.Unlock()
}

func (r *recorder) CryptoInvoiceCredited(_ context.Context, inv domain.CryptoInvoice) {
	r.mu.Lock()
	r.credited = append(r.credited, inv)
	r.mu.Unlock()
}

type harness struct {
	svc    *cryptopay.Service
	store  *memory.CryptoPayStore
	stars  *memory.StarsStore
	chain  *fakeChain
	notify *recorder
	now    time.Time
}

func testSettings(chain cryptopay.ChainConfig) cryptopay.Settings {
	return cryptopay.Settings{
		Enabled:      true,
		Chains:       []cryptopay.ChainConfig{chain},
		KeyID:        "evm:test",
		KeyPath:      "m/44'/coin'/0'/0",
		Packages:     []cryptopay.Package{{Stars: 100, USDCents: 199}, {Stars: 500, USDCents: 899}},
		Coins:        []cryptopay.Coin{{Asset: chain.Native, Chain: chain, RateUSD: big.NewRat(3000, 1)}},
		InvoiceTTL:   time.Hour,
		PollInterval: time.Second,
		LateWindow:   72 * time.Hour,
	}
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{chain: newFakeChain(), stars: memory.NewStarsStore(), notify: &recorder{}, now: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)}
	h.store = memory.NewCryptoPayStore(h.stars)
	h.svc = h.newService(t)
	return h
}

// newService builds a Service over the harness's store and chain, as a
// restart would.
func (h *harness) newService(t *testing.T) *cryptopay.Service {
	t.Helper()
	svc, err := cryptopay.NewService(testSettings(h.chain.cfg), h.store, []cryptopay.Driver{h.chain},
		cryptopay.WithClock(func() time.Time { return h.now }))
	if err != nil {
		t.Fatal(err)
	}
	svc.SetNotifier(h.notify)
	return svc
}

func (h *harness) sync(t *testing.T) {
	t.Helper()
	if err := h.svc.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) invoice(t *testing.T, id int64) domain.CryptoInvoice {
	t.Helper()
	inv, ok, err := h.store.GetInvoice(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("invoice %d: ok=%v err=%v", id, ok, err)
	}
	return inv
}

func (h *harness) balance(t *testing.T, userID int64) int64 {
	t.Helper()
	b, err := h.stars.GetBalance(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return b.Balance
}

func wei(s string) *big.Int {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		panic(s)
	}
	return n
}

const userID = 42

func TestQuoteRoundsUpToDisplayPrecision(t *testing.T) {
	eth := cryptopay.Asset{Chain: "sepolia", Symbol: "ETH", Decimals: 18}
	// $8.99 at $3000/ETH = 0.0029966666... ETH -> 0.002997 ETH.
	got, err := cryptopay.QuoteAmount(899, big.NewRat(3000, 1), eth)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "2997000000000000" {
		t.Fatalf("amount = %s", got)
	}
	if s := cryptopay.FormatAmount(got, 18); s != "0.002997" {
		t.Fatalf("formatted = %s", s)
	}
	usdc := cryptopay.Asset{Chain: "sepolia", Symbol: "USDC", Decimals: 6, Contract: "0x1"}
	got, _ = cryptopay.QuoteAmount(199, big.NewRat(1, 1), usdc)
	if got.String() != "1990000" || cryptopay.FormatAmount(got, 6) != "1.99" {
		t.Fatalf("usdc amount = %s", got)
	}
	// Never rounds to zero or down.
	got, _ = cryptopay.QuoteAmount(1, big.NewRat(1_000_000_000, 1), eth)
	if got.Sign() <= 0 {
		t.Fatalf("tiny quote = %s", got)
	}
	if cryptopay.FormatUSD(899) != "$8.99" || cryptopay.FormatUSD(4000) != "$40.00" {
		t.Fatal("FormatUSD")
	}
}

func TestInvoiceCreatesDistinctAddressesAndLimitsOpenInvoices(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	seen := map[string]bool{}
	for i := 0; i < cryptopay.MaxOpenInvoicesPerUser; i++ {
		inv, err := h.svc.CreateInvoice(ctx, userID, 500, "sepolia:ETH")
		if err != nil {
			t.Fatal(err)
		}
		if seen[inv.Address] || inv.DerivationIndex != int64(i) {
			t.Fatalf("invoice %d: address %s index %d", i, inv.Address, inv.DerivationIndex)
		}
		seen[inv.Address] = true
		if inv.AmountRaw != "2997000000000000" || inv.Status != domain.CryptoInvoicePending || inv.StartHeight != 98 ||
			!inv.ExpiresAt.Equal(h.now.Add(time.Hour)) || inv.Confirmations != 3 {
			t.Fatalf("invoice = %+v", inv)
		}
	}
	if _, err := h.svc.CreateInvoice(ctx, userID, 500, "sepolia:ETH"); !errors.Is(err, cryptopay.ErrTooManyOpenInvoices) {
		t.Fatalf("4th open invoice: %v", err)
	}
	if _, err := h.svc.CreateInvoice(ctx, userID+1, 123, "sepolia:ETH"); !errors.Is(err, cryptopay.ErrUnknownPackage) {
		t.Fatalf("unknown package: %v", err)
	}
	if _, err := h.svc.CreateInvoice(ctx, userID+1, 100, "sepolia:BTC"); !errors.Is(err, cryptopay.ErrUnknownCoin) {
		t.Fatalf("unknown coin: %v", err)
	}
	h.chain.err = errors.New("rpc down")
	if _, err := h.svc.CreateInvoice(ctx, userID+1, 100, "sepolia:ETH"); !errors.Is(err, cryptopay.ErrChainUnavailable) {
		t.Fatalf("rpc down: %v", err)
	}
}

func TestExactPaymentGoesSeenThenCreditedOnce(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	inv, err := h.svc.CreateInvoice(ctx, userID, 500, "sepolia:ETH")
	if err != nil {
		t.Fatal(err)
	}
	h.chain.pay(inv.Address, "0xaaa", 101, wei(inv.AmountRaw))
	h.chain.setHead(101)
	h.sync(t)
	got := h.invoice(t, inv.ID)
	if got.Status != domain.CryptoInvoiceSeen || got.ReceivedRaw != inv.AmountRaw || got.ConfirmedRaw != "0" {
		t.Fatalf("after 1 conf: %+v", got)
	}
	v, err := h.svc.View(ctx, got)
	if err != nil || v.Confirmations != 1 || v.Required != 3 || v.TxHash != "0xaaa" || v.TxURL != "https://sepolia.etherscan.io/tx/0xaaa" {
		t.Fatalf("view = %+v err=%v", v, err)
	}
	if h.balance(t, userID) != 0 || len(h.notify.changed) == 0 {
		t.Fatalf("credited too early or not notified: %d %d", h.balance(t, userID), len(h.notify.changed))
	}
	h.chain.setHead(103)
	h.sync(t)
	got = h.invoice(t, inv.ID)
	if got.Status != domain.CryptoInvoiceCredited || got.StarsCredited != 500 || got.CreditTxHash != "0xaaa" || got.CreditedBy != "watcher" || got.Late {
		t.Fatalf("after 3 confs: %+v", got)
	}
	if h.balance(t, userID) != 500 || len(h.notify.credited) != 1 {
		t.Fatalf("balance %d credited events %d", h.balance(t, userID), len(h.notify.credited))
	}
	// More passes (and a restart) never credit again.
	h.chain.setHead(110)
	h.sync(t)
	h.svc = h.newService(t)
	h.sync(t)
	if h.balance(t, userID) != 500 || len(h.notify.credited) != 1 {
		t.Fatalf("double credit: balance %d events %d", h.balance(t, userID), len(h.notify.credited))
	}
	page, err := h.stars.ListTransactions(ctx, userID, domain.StarsTransactionQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Transactions) != 1 || page.Transactions[0].Reason != domain.StarsReasonCryptoPurchase ||
		!strings.Contains(page.Transactions[0].Description, "tx 0xaaa") {
		t.Fatalf("ledger = %+v", page.Transactions)
	}
}

func TestUnderpaidThenTopUpCredits(t *testing.T) {
	h := newHarness(t)
	inv, _ := h.svc.CreateInvoice(context.Background(), userID, 100, "sepolia:ETH")
	amount := wei(inv.AmountRaw)
	half := new(big.Int).Div(amount, big.NewInt(2))
	h.chain.pay(inv.Address, "0x01", 101, half)
	h.chain.setHead(105)
	h.sync(t)
	got := h.invoice(t, inv.ID)
	if got.Status != domain.CryptoInvoiceUnderpaid || got.ConfirmedRaw != half.String() {
		t.Fatalf("underpaid: %+v", got)
	}
	v, _ := h.svc.View(context.Background(), got)
	rest := new(big.Int).Sub(amount, half)
	if v.Remaining != cryptopay.FormatAmount(rest, 18) || !strings.Contains(v.PaymentURI, "value="+rest.String()) {
		t.Fatalf("remaining %q uri %q", v.Remaining, v.PaymentURI)
	}
	h.now = h.now.Add(10 * time.Minute)
	h.chain.pay(inv.Address, "0x02", 106, rest)
	h.chain.setHead(108)
	h.sync(t)
	got = h.invoice(t, inv.ID)
	if got.Status != domain.CryptoInvoiceCredited || h.balance(t, userID) != 100 {
		t.Fatalf("after top-up: %+v balance %d", got, h.balance(t, userID))
	}
}

func TestOverpaidCreditsPackageAndRecordsSurplus(t *testing.T) {
	h := newHarness(t)
	inv, _ := h.svc.CreateInvoice(context.Background(), userID, 100, "sepolia:ETH")
	paid := new(big.Int).Mul(wei(inv.AmountRaw), big.NewInt(2))
	h.chain.pay(inv.Address, "0x01", 101, paid)
	h.chain.setHead(103)
	h.sync(t)
	got := h.invoice(t, inv.ID)
	if got.Status != domain.CryptoInvoiceOverpaid || got.SurplusRaw != inv.AmountRaw || h.balance(t, userID) != 100 {
		t.Fatalf("overpaid: %+v balance %d", got, h.balance(t, userID))
	}
	// The operator settles the surplus: status becomes credited, no Stars.
	res, err := h.svc.AdminResolve(context.Background(), inv.ID, "root", "refunded 0x.. by hand")
	if err != nil || res.Status != domain.CryptoInvoiceCredited || res.SurplusResolvedRaw != res.SurplusRaw {
		t.Fatalf("resolve: %+v %v", res, err)
	}
	h.sync(t)
	if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoiceCredited || h.balance(t, userID) != 100 {
		t.Fatalf("after resolve: %+v", got)
	}
	// A further payment after the credit is surplus again, never Stars.
	h.chain.pay(inv.Address, "0x02", 104, big.NewInt(1000))
	h.chain.setHead(110)
	h.sync(t)
	if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoiceOverpaid || h.balance(t, userID) != 100 {
		t.Fatalf("extra after credit: %+v balance %d", got, h.balance(t, userID))
	}
}

func TestExpiryAndLatePaymentStillCredited(t *testing.T) {
	h := newHarness(t)
	inv, _ := h.svc.CreateInvoice(context.Background(), userID, 100, "sepolia:ETH")
	h.now = h.now.Add(61 * time.Minute)
	h.sync(t)
	if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoiceExpired {
		t.Fatalf("expired: %+v", got)
	}
	// Paid two hours later: still watched within the late window.
	h.now = h.now.Add(2 * time.Hour)
	h.chain.pay(inv.Address, "0x01", 150, wei(inv.AmountRaw))
	h.chain.setHead(152)
	h.sync(t)
	got := h.invoice(t, inv.ID)
	if got.Status != domain.CryptoInvoiceCredited || !got.Late || h.balance(t, userID) != 100 {
		t.Fatalf("late: %+v balance %d", got, h.balance(t, userID))
	}
	if len(h.notify.credited) != 1 || !h.notify.credited[0].Late {
		t.Fatalf("late credit event: %+v", h.notify.credited)
	}
	// Beyond the late window an expired invoice is no longer watched.
	inv2, _ := h.svc.CreateInvoice(context.Background(), userID, 100, "sepolia:ETH")
	h.now = h.now.Add(time.Hour + 73*time.Hour)
	h.sync(t)
	h.chain.pay(inv2.Address, "0x02", 160, wei(inv2.AmountRaw))
	h.chain.setHead(170)
	h.sync(t)
	if got := h.invoice(t, inv2.ID); got.Status != domain.CryptoInvoiceExpired || h.balance(t, userID) != 100 {
		t.Fatalf("outside late window: %+v", got)
	}
}

func TestReorgDropsUnconfirmedPayment(t *testing.T) {
	h := newHarness(t)
	inv, _ := h.svc.CreateInvoice(context.Background(), userID, 100, "sepolia:ETH")
	h.chain.pay(inv.Address, "0x01", 101, wei(inv.AmountRaw))
	h.chain.setHead(102)
	h.sync(t)
	if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoiceSeen {
		t.Fatalf("seen: %+v", got)
	}
	h.chain.reorgOut("0x01")
	h.chain.setHead(103)
	h.sync(t)
	got := h.invoice(t, inv.ID)
	if got.Status != domain.CryptoInvoicePending || got.ReceivedRaw != "0" || h.balance(t, userID) != 0 {
		t.Fatalf("after reorg: %+v", got)
	}
	ps, _ := h.store.ListPayments(context.Background(), []int64{inv.ID})
	if len(ps[inv.ID]) != 1 || ps[inv.ID][0].Status != domain.CryptoPaymentDropped {
		t.Fatalf("payments: %+v", ps)
	}
	// Re-mined in a later block: counted again and credited once deep enough.
	h.chain.pay(inv.Address, "0x01", 104, wei(inv.AmountRaw))
	h.chain.setHead(106)
	h.sync(t)
	if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoiceCredited || h.balance(t, userID) != 100 {
		t.Fatalf("re-mined: %+v balance %d", got, h.balance(t, userID))
	}
}

func TestFailedTransactionIsNotCounted(t *testing.T) {
	h := newHarness(t)
	inv, _ := h.svc.CreateInvoice(context.Background(), userID, 100, "sepolia:ETH")
	h.chain.pay(inv.Address, "0x01", 101, wei(inv.AmountRaw))
	h.chain.failed["0x01"] = true
	h.chain.setHead(101)
	h.sync(t)
	h.chain.setHead(110)
	h.sync(t)
	if got := h.invoice(t, inv.ID); got.Status == domain.CryptoInvoiceCredited || h.balance(t, userID) != 0 {
		t.Fatalf("failed tx credited: %+v", got)
	}
}

func TestRestartRecoversSeenPayment(t *testing.T) {
	h := newHarness(t)
	inv, _ := h.svc.CreateInvoice(context.Background(), userID, 100, "sepolia:ETH")
	h.chain.pay(inv.Address, "0x01", 101, wei(inv.AmountRaw))
	h.chain.setHead(101)
	h.sync(t)
	// "Crash": a new service over the same store continues where it left.
	h.svc = h.newService(t)
	h.chain.setHead(103)
	h.sync(t)
	if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoiceCredited || h.balance(t, userID) != 100 {
		t.Fatalf("after restart: %+v", got)
	}
	cur, _ := h.store.GetCursor(context.Background(), "sepolia")
	if string(cur) != "103" {
		t.Fatalf("cursor = %q", cur)
	}
}

func TestAdminCreditIsIdempotentAndDeletedOwnerIsNeverCredited(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	inv, _ := h.svc.CreateInvoice(ctx, userID, 100, "sepolia:ETH")
	res, err := h.svc.AdminCredit(ctx, inv.ID, "root", "paid from an exchange")
	if err != nil || !res.Credited || res.Invoice.CreditedBy != "admin:root" || res.Invoice.Note != "paid from an exchange" {
		t.Fatalf("admin credit: %+v %v", res, err)
	}
	res, err = h.svc.AdminCredit(ctx, inv.ID, "root", "again")
	if err != nil || res.Credited || h.balance(t, userID) != 100 {
		t.Fatalf("second admin credit: %+v %v balance %d", res, err, h.balance(t, userID))
	}
	// Account deleted while its invoice was open: kept, anonymised, never credited.
	inv2, _ := h.svc.CreateInvoice(ctx, userID, 100, "sepolia:ETH")
	if err := h.store.AnonymizeUser(ctx, userID, h.now); err != nil {
		t.Fatal(err)
	}
	h.chain.pay(inv2.Address, "0x09", 101, wei(inv2.AmountRaw))
	h.chain.setHead(110)
	h.sync(t)
	got := h.invoice(t, inv2.ID)
	if got.UserID != 0 || got.Status == domain.CryptoInvoiceCredited || got.ConfirmedRaw != inv2.AmountRaw {
		t.Fatalf("anonymised invoice: %+v", got)
	}
	if _, err := h.svc.AdminCredit(ctx, inv2.ID, "root", ""); !errors.Is(err, domain.ErrCryptoInvoiceOwnerGone) {
		t.Fatalf("credit deleted owner: %v", err)
	}
	if h.balance(t, userID) != 100 {
		t.Fatalf("balance = %d", h.balance(t, userID))
	}
}

func TestRunBacksOffOnRPCErrors(t *testing.T) {
	h := newHarness(t)
	inv, _ := h.svc.CreateInvoice(context.Background(), userID, 100, "sepolia:ETH")
	h.chain.mu.Lock()
	h.chain.err = errors.New("connection refused")
	h.chain.mu.Unlock()
	if err := h.svc.SyncOnce(context.Background()); err == nil {
		t.Fatal("sync with RPC down succeeded")
	}
	if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoicePending {
		t.Fatalf("invoice changed on RPC error: %+v", got)
	}
	// Run: with the RPC down, the tick backs off instead of hammering it.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.svc.Run(ctx); close(done) }()
	time.Sleep(2500 * time.Millisecond)
	cancel()
	<-done
	h.chain.mu.Lock()
	scans := h.chain.scans
	h.chain.mu.Unlock()
	// Poll 1s for 2.5s: without backoff 3-4 attempts; with backoff (1s, 2s) at most 3.
	if scans > 3 {
		t.Fatalf("scans = %d, want backoff", scans)
	}
}

func TestEvaluate(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	later, earlier := now.Add(time.Minute), now.Add(-time.Minute)
	amt := big.NewInt(100)
	cases := []struct {
		received, confirmed int64
		expires             time.Time
		want                domain.CryptoInvoiceStatus
	}{
		{0, 0, later, domain.CryptoInvoicePending},
		{50, 0, later, domain.CryptoInvoiceUnderpaid},
		{50, 50, later, domain.CryptoInvoiceUnderpaid},
		{100, 0, later, domain.CryptoInvoiceSeen},
		{100, 0, earlier, domain.CryptoInvoiceSeen},
		{100, 100, later, domain.CryptoInvoicePaid},
		{150, 150, earlier, domain.CryptoInvoicePaid},
		{50, 50, earlier, domain.CryptoInvoiceExpired},
		{0, 0, earlier, domain.CryptoInvoiceExpired},
	}
	for _, c := range cases {
		if got := cryptopay.Evaluate(amt, big.NewInt(c.received), big.NewInt(c.confirmed), c.expires, now); got != c.want {
			t.Errorf("Evaluate(%d,%d,%v) = %s, want %s", c.received, c.confirmed, c.expires.Sub(now), got, c.want)
		}
	}
}
