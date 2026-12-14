package postgres

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// TestCryptoPayStorePostgres runs crypto payment persistence against a real
// PG: derivation indexes, invoice round trip, the transfers recorded for an
// invoice of the removed server wallet, the credit going through the real
// Stars ledger exactly once (even under concurrent callers), resolve and
// account-deletion anonymisation.
func TestCryptoPayStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	st := NewCryptoPayStore(pool)
	stars := NewStarsStore(pool)
	users := NewUserStore(pool)
	suffix := randomSuffix(t)
	keyID := "evm:test-" + suffix
	chain := "test-" + suffix

	buyer, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "+1667" + suffix + "01", FirstName: "CryptoBuyer"})
	if err != nil {
		t.Fatalf("create buyer: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_credits WHERE invoice_id IN (SELECT id FROM cryptopay_invoices WHERE key_id = $1)", keyID)
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_invoices WHERE key_id = $1", keyID)
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_derivation_indexes WHERE key_id = $1", keyID)
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_payments WHERE invoice_id IN (SELECT id FROM cryptopay_invoices WHERE key_id = $1)", keyID)
		_, _ = pool.Exec(ctx, "DELETE FROM stars_transactions WHERE user_id = $1", buyer.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM stars_balances WHERE user_id = $1", buyer.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", buyer.ID)
	})

	for want := int64(0); want < 3; want++ {
		got, err := st.AllocateDerivationIndex(ctx, keyID)
		if err != nil || got != want {
			t.Fatalf("index %d: got %d err %v", want, got, err)
		}
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	newInvoice := func(index int64, expires time.Time) domain.CryptoInvoice {
		inv, err := st.CreateInvoice(ctx, domain.CryptoInvoice{
			UserID: buyer.ID, Chain: chain, Asset: "ETH", Decimals: 18, KeyID: keyID, DerivationIndex: index,
			Address: "0xAbC000000000000000000000000000000000000" + string(rune('0'+index)), Stars: 500, USDCents: 899,
			RateUSD: "3000", AmountRaw: "2997000000000000", Confirmations: 3, Status: domain.CryptoInvoicePending,
			StartHeight: 98, TxURLTemplate: "https://sepolia.etherscan.io/tx/{tx}", CreatedAt: now, ExpiresAt: expires, UpdatedAt: now,
		})
		if err != nil {
			t.Fatalf("create invoice %d: %v", index, err)
		}
		return inv
	}
	inv := newInvoice(0, now.Add(time.Hour))
	if inv.ID == 0 || inv.AmountRaw != "2997000000000000" || inv.ReceivedRaw != "0" || !inv.ExpiresAt.Equal(now.Add(time.Hour)) || inv.Status != domain.CryptoInvoicePending {
		t.Fatalf("created = %+v", inv)
	}
	if _, err := st.CreateInvoice(ctx, inv); err == nil {
		t.Fatal("duplicate (key, index) accepted")
	}
	got, found, err := st.GetInvoice(ctx, inv.ID)
	if err != nil || !found || got.Address != inv.Address || got.TxURLTemplate != inv.TxURLTemplate {
		t.Fatalf("get = %+v found=%v err=%v", got, found, err)
	}
	if n, err := st.CountOpenInvoices(ctx, buyer.ID, now); err != nil || n != 1 {
		t.Fatalf("open count = %d err=%v", n, err)
	}

	// Transfers recorded by the removed watcher stay readable.
	if _, err := pool.Exec(ctx, `INSERT INTO cryptopay_payments (invoice_id, tx_hash, tx_index, log_index, amount_raw, height, block_hash,
	confirmations, status, first_seen_at, updated_at) VALUES ($1, '0xaa', 0, -1, 2997000000000000, 101, '0xb1', 3, 'confirmed', $2, $2)`, inv.ID, now); err != nil {
		t.Fatal(err)
	}
	ps, err := st.ListPayments(ctx, []int64{inv.ID})
	if err != nil || len(ps[inv.ID]) != 1 || ps[inv.ID][0].AmountRaw != "2997000000000000" || ps[inv.ID][0].Status != domain.CryptoPaymentConfirmed {
		t.Fatalf("payments = %+v err=%v", ps, err)
	}
	later := now.Add(time.Minute)

	// Concurrent credits: exactly one ledger credit.
	var wg sync.WaitGroup
	results := make([]domain.CryptoCreditResult, 4)
	errs := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = st.CreditInvoice(ctx, domain.CryptoCreditRequest{
				InvoiceID: inv.ID, TxHash: "0xaa", Actor: "watcher", Status: domain.CryptoInvoiceCredited,
				ReceivedRaw: "2997000000000000", ConfirmedRaw: "2997000000000000", SurplusRaw: "0",
				Title: "Crypto purchase", Description: "500 Stars · tx 0xaa", Date: later,
			})
		}(i)
	}
	wg.Wait()
	credited := 0
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("credit %d: %v", i, errs[i])
		}
		if results[i].Credited {
			credited++
		}
	}
	bal, err := stars.GetBalance(ctx, buyer.ID)
	if err != nil || credited != 1 || bal.Balance != 500 {
		t.Fatalf("credited %d times, balance %d err=%v", credited, bal.Balance, err)
	}
	page, err := stars.ListTransactions(ctx, buyer.ID, domain.StarsTransactionQuery{Limit: 10})
	if err != nil || len(page.Transactions) != 1 || page.Transactions[0].Reason != domain.StarsReasonCryptoPurchase || page.Transactions[0].Amount != 500 {
		t.Fatalf("ledger = %+v err=%v", page.Transactions, err)
	}
	got, _, _ = st.GetInvoice(ctx, inv.ID)
	if got.Status != domain.CryptoInvoiceCredited || got.StarsCredited != 500 || got.CreditTxHash != "0xaa" || got.CreditedBy != "watcher" || got.CreditedAt.IsZero() {
		t.Fatalf("credited invoice = %+v", got)
	}
	res, err := st.ResolveInvoice(ctx, domain.CryptoResolveRequest{InvoiceID: inv.ID, Actor: "admin:root", Note: "refunded", Date: later})
	if err != nil || res.Status != domain.CryptoInvoiceCredited || res.CreditedBy != "watcher" || res.Note != "refunded" {
		t.Fatalf("resolve = %+v err=%v", res, err)
	}

	open := newInvoice(2, now.Add(time.Hour))
	if err := st.SetInvoiceMessage(ctx, open.ID, 77); err != nil {
		t.Fatal(err)
	}
	if g, _, _ := st.GetInvoice(ctx, open.ID); g.BotMessageID != 77 {
		t.Fatalf("message = %+v", g)
	}

	// Account deletion: invoices kept, detached, open ones expired, never credited.
	if err := st.AnonymizeUser(ctx, buyer.ID, later); err != nil {
		t.Fatal(err)
	}
	g, _, _ := st.GetInvoice(ctx, open.ID)
	if g.UserID != 0 || g.BotMessageID != 0 || g.Status != domain.CryptoInvoiceExpired {
		t.Fatalf("anonymised open invoice = %+v", g)
	}
	if g, _, _ := st.GetInvoice(ctx, inv.ID); g.UserID != 0 || g.StarsCredited != 500 {
		t.Fatalf("anonymised credited invoice = %+v", g)
	}
	if _, err := st.CreditInvoice(ctx, domain.CryptoCreditRequest{InvoiceID: open.ID, Actor: "watcher", Status: domain.CryptoInvoiceCredited, Date: later}); !errors.Is(err, domain.ErrCryptoInvoiceOwnerGone) {
		t.Fatalf("credit anonymised: %v", err)
	}
	var creditUser int64
	if err := pool.QueryRow(ctx, `SELECT user_id FROM cryptopay_credits WHERE invoice_id = $1`, inv.ID).Scan(&creditUser); err != nil || creditUser != 0 {
		t.Fatalf("credit receipt user = %d err=%v", creditUser, err)
	}
}
