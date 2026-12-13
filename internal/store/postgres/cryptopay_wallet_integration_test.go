package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// TestCryptoPayWalletStorePostgres covers the admin wallet's persistence:
// the single-row runtime settings with optimistic locking, the deposit
// address list, pending payments and open invoices per key.
func TestCryptoPayWalletStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	st := NewCryptoPayStore(pool)
	users := NewUserStore(pool)
	suffix := randomSuffix(t)
	keyA, keyB := "evm:wa-"+suffix, "evm:wb-"+suffix
	chain := "tw-" + suffix

	// Settings: the table is a singleton, so save what is there and put it
	// back afterwards.
	before, err := st.GetSettingsOverride(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if before.Version == 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_settings")
			return
		}
		_, _ = pool.Exec(ctx, `UPDATE cryptopay_settings SET enabled=$1, xpub=$2, chains=$3, rpc_url=$4, confirmations=$5, version=$6, updated_by=$7, updated_at=$8`,
			before.Enabled, before.XPub, before.Chains, before.RPCURL, before.Confirmations, before.Version, before.UpdatedBy, before.UpdatedAt)
	})
	_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_settings")

	empty, err := st.GetSettingsOverride(ctx)
	if err != nil || empty.Version != 0 || empty.Enabled != nil || empty.XPub != nil {
		t.Fatalf("empty override = %+v err=%v", empty, err)
	}
	on, xpub := true, "xpub6Test"+suffix
	now := time.Now().UTC().Truncate(time.Microsecond)
	saved, err := st.SaveSettingsOverride(ctx, domain.CryptoPaySettingsOverride{Enabled: &on, XPub: &xpub, UpdatedBy: "ops", UpdatedAt: now}, 0)
	if err != nil || saved.Version != 1 {
		t.Fatalf("first save = %+v err=%v", saved, err)
	}
	if _, err := st.SaveSettingsOverride(ctx, domain.CryptoPaySettingsOverride{Enabled: &on}, 0); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("second insert at version 0: %v", err)
	}
	got, err := st.GetSettingsOverride(ctx)
	if err != nil || got.Version != 1 || got.Enabled == nil || !*got.Enabled || got.XPub == nil || *got.XPub != xpub || got.Chains != nil ||
		got.UpdatedBy != "ops" || !got.UpdatedAt.Equal(now) {
		t.Fatalf("read back = %+v err=%v", got, err)
	}
	conf := "sepolia=5"
	got.XPub, got.Confirmations = nil, &conf
	saved, err = st.SaveSettingsOverride(ctx, got, 1)
	if err != nil || saved.Version != 2 {
		t.Fatalf("update = %+v err=%v", saved, err)
	}
	if _, err := st.SaveSettingsOverride(ctx, got, 1); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("stale update: %v", err)
	}
	got, _ = st.GetSettingsOverride(ctx)
	if got.XPub != nil || got.Confirmations == nil || *got.Confirmations != conf || got.Version != 2 {
		t.Fatalf("after update = %+v", got)
	}

	// Deposit addresses, pending payments, open invoices.
	buyer, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "+1668" + suffix + "01", FirstName: "WalletBuyer"})
	if err != nil {
		t.Fatalf("create buyer: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_payments WHERE invoice_id IN (SELECT id FROM cryptopay_invoices WHERE chain = $1)", chain)
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_invoices WHERE chain = $1", chain)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", buyer.ID)
	})
	newInvoice := func(key string, index int64, addr string, status domain.CryptoInvoiceStatus, expires time.Time) domain.CryptoInvoice {
		inv, err := st.CreateInvoice(ctx, domain.CryptoInvoice{
			UserID: buyer.ID, Chain: chain, Asset: "ETH", Decimals: 18, KeyID: key, DerivationIndex: index, Address: addr,
			Stars: 100, USDCents: 199, RateUSD: "3000", AmountRaw: "663333333333334", Confirmations: 3, Status: status,
			StartHeight: 1, TxURLTemplate: "https://explorer.test/tx/{tx}", AddressURLTemplate: "https://explorer.test/address/{address}",
			CreatedAt: now, ExpiresAt: expires, UpdatedAt: now,
		})
		if err != nil {
			t.Fatalf("create invoice %s/%d: %v", key, index, err)
		}
		return inv
	}
	a0 := "0x00000000000000000000000000000000000a0" + suffix[:3]
	a1 := "0x00000000000000000000000000000000000a1" + suffix[:3]
	b0 := "0x00000000000000000000000000000000000b0" + suffix[:3]
	newInvoice(keyA, 0, a0, domain.CryptoInvoiceExpired, now.Add(-time.Minute))
	seen := newInvoice(keyA, 1, a1, domain.CryptoInvoicePending, now.Add(time.Hour))
	newInvoice(keyB, 0, b0, domain.CryptoInvoicePending, now.Add(time.Hour))
	if _, err := st.UpsertPayment(ctx, domain.CryptoPayment{InvoiceID: seen.ID, TxHash: "0xfeed" + suffix, AmountRaw: "663333333333334",
		Height: 5, BlockHash: "0xb5", Confirmations: 1, Status: domain.CryptoPaymentSeen, FirstSeenAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	addrs, err := st.ListDepositAddresses(ctx, 100000)
	if err != nil {
		t.Fatal(err)
	}
	mine := map[string]domain.CryptoDepositAddress{}
	for _, a := range addrs {
		if a.Chain == chain {
			mine[a.KeyID+"/"+a.Address] = a
		}
	}
	if len(mine) != 3 || mine[keyA+"/"+a1].Invoices != 1 || mine[keyA+"/"+a1].OpenInvoices != 1 || mine[keyA+"/"+a0].OpenInvoices != 0 ||
		mine[keyA+"/"+a1].DerivationIndex != 1 || mine[keyA+"/"+a1].AddressURLTemplate == "" {
		t.Fatalf("deposit addresses = %+v", mine)
	}

	pending, err := st.ListPendingPayments(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, p := range pending {
		if p.InvoiceID == seen.ID {
			found = p.TxHash == "0xfeed"+suffix && p.Address == a1 && p.Required == 3 && p.Confirmations == 1 && p.TxURLTemplate != ""
		}
	}
	if !found {
		t.Fatalf("pending payment not listed: %+v", pending)
	}

	open, err := st.CountOpenInvoicesByKey(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, o := range open {
		if o.Chain == chain {
			counts[o.KeyID] = o.Count
		}
	}
	if counts[keyA] != 1 || counts[keyB] != 1 {
		t.Fatalf("open by key = %v", counts)
	}
}
