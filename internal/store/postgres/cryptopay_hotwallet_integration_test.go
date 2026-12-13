package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// TestCryptoPayServerWalletStorePostgres covers migration
// 20261215000000_cryptopay_hot_wallet: the single server wallet row, the
// app checkouts and their invoices, a gift credited to its recipient, the
// sweep log, and account deletion removing checkouts.
func TestCryptoPayServerWalletStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	st := NewCryptoPayStore(pool)
	stars := NewStarsStore(pool)
	users := NewUserStore(pool)
	suffix := randomSuffix(t)
	keyID := "evm:hw-" + suffix
	chain := "hw-" + suffix
	now := time.Now().UTC().Truncate(time.Microsecond)

	// Server wallet: one row, written once.
	_, hadWallet, err := st.GetHotWallet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !hadWallet {
		t.Cleanup(func() { _, _ = pool.Exec(ctx, "DELETE FROM cryptopay_wallets WHERE key_id = $1", keyID) })
		w := domain.CryptoHotWallet{KeyID: keyID, XPub: "xpub6Test" + suffix, Account: 0, SealedSeed: []byte{1, 2, 3}, KeyCheck: "kc", CreatedBy: "ops", CreatedAt: now}
		if _, err := st.CreateHotWallet(ctx, w); err != nil {
			t.Fatal(err)
		}
		got, ok, err := st.GetHotWallet(ctx)
		if err != nil || !ok || got.KeyID != keyID || got.XPub != w.XPub || string(got.SealedSeed) != string(w.SealedSeed) || got.KeyCheck != "kc" ||
			got.CreatedBy != "ops" || !got.CreatedAt.Equal(now) {
			t.Fatalf("wallet = %+v ok=%v err=%v", got, ok, err)
		}
		w.KeyID = keyID + "-2"
		if _, err := st.CreateHotWallet(ctx, w); !errors.Is(err, domain.ErrCryptoHotWalletExists) {
			t.Fatalf("second wallet: %v", err)
		}
	}

	buyer, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "+1668" + suffix + "01", FirstName: "Buyer"})
	if err != nil {
		t.Fatal(err)
	}
	friend, err := users.Create(ctx, domain.User{AccessHash: 2, Phone: "+1668" + suffix + "02", FirstName: "Friend"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_checkouts WHERE user_id IN ($1, $2)", buyer.ID, friend.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_credits WHERE invoice_id IN (SELECT id FROM cryptopay_invoices WHERE key_id = $1)", keyID)
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_invoices WHERE key_id = $1", keyID)
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_sweeps WHERE chain = $1", chain)
		for _, id := range []int64{buyer.ID, friend.ID} {
			_, _ = pool.Exec(ctx, "DELETE FROM stars_transactions WHERE user_id = $1", id)
			_, _ = pool.Exec(ctx, "DELETE FROM stars_balances WHERE user_id = $1", id)
			_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", id)
		}
	})

	// Checkout: created, read back, invoices attached up to the limit.
	c := domain.CryptoCheckout{ID: "co-" + suffix, UserID: buyer.ID, RecipientUserID: friend.ID, Stars: 500, USDCents: 899, FormID: 77,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := st.CreateCheckout(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateCheckout(ctx, c); err == nil {
		t.Fatal("duplicate checkout id accepted")
	}
	got, ok, err := st.GetCheckout(ctx, c.ID)
	if err != nil || !ok || got.UserID != buyer.ID || got.RecipientUserID != friend.ID || got.Stars != 500 || got.USDCents != 899 ||
		got.FormID != 77 || got.InvoiceID != 0 || got.Invoices != 0 || !got.ExpiresAt.Equal(c.ExpiresAt) {
		t.Fatalf("checkout = %+v ok=%v err=%v", got, ok, err)
	}
	if _, ok, err := st.GetCheckout(ctx, "nope-"+suffix); err != nil || ok {
		t.Fatalf("unknown checkout: ok=%v err=%v", ok, err)
	}

	newInvoice := func(index int64) domain.CryptoInvoice {
		inv, err := st.CreateInvoice(ctx, domain.CryptoInvoice{
			UserID: buyer.ID, RecipientUserID: friend.ID, CheckoutID: c.ID, Chain: chain, Asset: "ETH", Decimals: 18, KeyID: keyID,
			DerivationIndex: index, Address: "0xAbC100000000000000000000000000000000000" + string(rune('0'+index)), Stars: 500, USDCents: 899,
			RateUSD: "3000", AmountRaw: "2997000000000000", Confirmations: 3, Status: domain.CryptoInvoicePending,
			CreatedAt: now, ExpiresAt: now.Add(time.Hour), UpdatedAt: now,
		})
		if err != nil {
			t.Fatalf("create invoice %d: %v", index, err)
		}
		return inv
	}
	first := newInvoice(0)
	if first.RecipientUserID != friend.ID || first.CheckoutID != c.ID {
		t.Fatalf("invoice = %+v", first)
	}
	later := now.Add(3 * time.Hour)
	att, err := st.AttachCheckoutInvoice(ctx, c.ID, first.ID, later, 2)
	if err != nil || att.InvoiceID != first.ID || att.Invoices != 1 || !att.ExpiresAt.Equal(later) {
		t.Fatalf("attach 1 = %+v err=%v", att, err)
	}
	second := newInvoice(1)
	att, err = st.AttachCheckoutInvoice(ctx, c.ID, second.ID, now, 2) // an earlier expiry never shortens
	if err != nil || att.InvoiceID != second.ID || att.Invoices != 2 || !att.ExpiresAt.Equal(later) {
		t.Fatalf("attach 2 = %+v err=%v", att, err)
	}
	if _, err := st.AttachCheckoutInvoice(ctx, c.ID, second.ID, later, 2); err == nil {
		t.Fatal("attach beyond the limit accepted")
	}
	if _, err := st.AttachCheckoutInvoice(ctx, "nope-"+suffix, second.ID, later, 2); !errors.Is(err, domain.ErrCryptoCheckoutNotFound) {
		t.Fatalf("attach to unknown checkout: %v", err)
	}
	list, err := st.ListCheckoutInvoices(ctx, c.ID)
	if err != nil || len(list) != 2 || list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("checkout invoices = %+v err=%v", list, err)
	}

	// A gift credits the recipient, from the buyer; the buyer's balance is
	// untouched.
	res, err := st.CreditInvoice(ctx, domain.CryptoCreditRequest{InvoiceID: first.ID, TxHash: "0xt" + suffix, Actor: "watcher",
		Status: domain.CryptoInvoiceCredited, ReceivedRaw: "2997000000000000", ConfirmedRaw: "2997000000000000", Title: "Stars", Date: now})
	if err != nil || !res.Credited || res.Invoice.StarsCredited != 500 {
		t.Fatalf("credit = %+v err=%v", res, err)
	}
	if bal, err := stars.GetBalance(ctx, friend.ID); err != nil || bal.Balance != 500 {
		t.Fatalf("recipient balance = %+v err=%v", bal, err)
	}
	if bal, err := stars.GetBalance(ctx, buyer.ID); err != nil || bal.Balance != 0 {
		t.Fatalf("buyer balance = %+v err=%v", bal, err)
	}
	var creditUser int64
	if err := pool.QueryRow(ctx, "SELECT user_id FROM cryptopay_credits WHERE invoice_id = $1", first.ID).Scan(&creditUser); err != nil || creditUser != friend.ID {
		t.Fatalf("credit row user = %d err=%v", creditUser, err)
	}

	// Sweeps, newest first.
	for i, kind := range []string{"manual", "auto"} {
		if err := st.RecordSweep(ctx, domain.CryptoSweep{Kind: kind, Actor: "ops", Chain: chain, Destination: "0xdead", Amounts: "1 ETH",
			Fee: "0.0001 ETH", TxHashes: "0xa,0xb", Sent: 2, CreatedAt: now.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RecordSweep(ctx, domain.CryptoSweep{Kind: "bogus", Chain: chain}); err == nil {
		t.Fatal("unknown sweep kind accepted")
	}
	sweeps, err := st.ListSweeps(ctx, 500)
	if err != nil {
		t.Fatal(err)
	}
	var mine []domain.CryptoSweep
	for _, sw := range sweeps {
		if sw.Chain == chain {
			mine = append(mine, sw)
		}
	}
	if len(mine) != 2 || mine[0].Kind != "auto" || mine[1].Kind != "manual" || mine[1].TxHashes != "0xa,0xb" || mine[1].Sent != 2 {
		t.Fatalf("sweeps = %+v", mine)
	}

	// Panel settings: packages, rates and auto-sweep round-trip.
	before, err := st.GetSettingsOverride(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if before.Version == 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_settings")
			return
		}
		_, _ = pool.Exec(ctx, `UPDATE cryptopay_settings SET packages=$1, rates=$2, auto_sweep_to=$3, auto_sweep_min=$4, version=$5`,
			before.Packages, before.Rates, before.AutoSweepTo, before.AutoSweepMin, before.Version)
	})
	pk, rt, to, min := "100:1.99,500:8.99", "ETH:3100", "0x000000000000000000000000000000000000dEaD", "0.5"
	next := before
	next.Packages, next.Rates, next.AutoSweepTo, next.AutoSweepMin, next.UpdatedBy, next.UpdatedAt = &pk, &rt, &to, &min, "ops", now
	if _, err := st.SaveSettingsOverride(ctx, next, before.Version); err != nil {
		t.Fatal(err)
	}
	o, err := st.GetSettingsOverride(ctx)
	if err != nil || o.Version != before.Version+1 || o.Packages == nil || *o.Packages != pk || o.Rates == nil || *o.Rates != rt ||
		o.AutoSweepTo == nil || *o.AutoSweepTo != to || o.AutoSweepMin == nil || *o.AutoSweepMin != min {
		t.Fatalf("settings = %+v err=%v", o, err)
	}

	// Deleting the recipient: gift recipients cleared, checkouts removed.
	if err := st.AnonymizeUser(ctx, friend.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetCheckout(ctx, c.ID); err != nil || ok {
		t.Fatalf("checkout after deletion: ok=%v err=%v", ok, err)
	}
	if inv, _, err := st.GetInvoice(ctx, second.ID); err != nil || inv.RecipientUserID != 0 || inv.CheckoutID != c.ID {
		t.Fatalf("invoice after recipient deletion = %+v err=%v", inv, err)
	}
}
