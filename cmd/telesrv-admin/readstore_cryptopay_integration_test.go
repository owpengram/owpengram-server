package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// The crypto invoice list is hand-written SQL over the cryptopay tables:
// prove the status filters, the search (id, user, address, tx hash), the
// keyset cursor, the coin scaling and the latest-transfer join against the
// real schema.
func TestReadStoreCryptoInvoices(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	base := 3_800_000_000 + time.Now().UnixNano()%1_000_000*10
	userID := base + 1
	keyID := fmt.Sprintf("evm:test-%d", base)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM cryptopay_payments WHERE invoice_id IN (SELECT id FROM cryptopay_invoices WHERE key_id = $1)`, keyID)
		_, _ = pool.Exec(ctx, `DELETE FROM cryptopay_invoices WHERE key_id = $1`, keyID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})
	if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, last_name, username, created_at, updated_at)
VALUES ($1, $1, $2, 'Crypto', '', 'cryptobuyer', now(), now())`, userID, fmt.Sprintf("+1889%d", base%1_000_000)); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	now := time.Now().UTC()
	insert := func(idx int, status string, received string, credited bool) int64 {
		t.Helper()
		var creditedAt any
		starsCredited, creditedBy := int64(0), ""
		if credited {
			creditedAt, starsCredited, creditedBy = now, 500, "watcher"
		}
		var id int64
		err := pool.QueryRow(ctx, `
INSERT INTO cryptopay_invoices (user_id, chain, asset, decimals, key_id, derivation_index, address, stars, usd_cents, rate_usd,
	amount_raw, received_raw, confirmed_raw, confirmations, status, tx_url_template, address_url_template,
	created_at, expires_at, credited_at, stars_credited, credited_by, updated_at)
VALUES ($1, 'sepolia', 'ETH', 18, $2, $3, $4, 500, 899, '3000', 2997000000000000, $5, $5, 3, $6,
	'https://sepolia.etherscan.io/tx/{tx}', 'https://sepolia.etherscan.io/address/{address}',
	$7, $8, $9, $10, $11, $7)
RETURNING id`, userID, keyID, idx, fmt.Sprintf("0x%040d", base*10+int64(idx)), received, status,
			now.Add(time.Duration(idx)*time.Second), now.Add(time.Hour), creditedAt, starsCredited, creditedBy).Scan(&id)
		if err != nil {
			t.Fatalf("seed invoice %d: %v", idx, err)
		}
		return id
	}
	pending := insert(0, "pending", "0", false)
	credited := insert(1, "credited", "2997000000000000", true)
	paid := insert(2, "paid", "2997000000000000", false)
	txHash := fmt.Sprintf("0x%064d", base)
	if _, err := pool.Exec(ctx, `
INSERT INTO cryptopay_payments (invoice_id, tx_hash, amount_raw, height, confirmations, status, first_seen_at, updated_at)
VALUES ($1, $2, 2997000000000000, 100, 7, 'confirmed', now(), now())`, credited, txHash); err != nil {
		t.Fatalf("seed payment: %v", err)
	}

	byUser, more, err := store.ListCryptoInvoices(ctx, 0, 2, "", fmt.Sprint(userID))
	if err != nil || len(byUser) != 2 || !more || byUser[0].ID != paid || byUser[1].ID != credited {
		t.Fatalf("by user page 1 = %+v more=%v err=%v", byUser, more, err)
	}
	next, more, err := store.ListCryptoInvoices(ctx, byUser[1].ID, 2, "", fmt.Sprint(userID))
	if err != nil || len(next) != 1 || more || next[0].ID != pending {
		t.Fatalf("by user page 2 = %+v more=%v err=%v", next, more, err)
	}
	row := byUser[1]
	if row.Amount != "0.002997" || row.Received != "0.002997" || row.TxHash != txHash || row.TxConfirmations != 7 ||
		row.TxURL != "https://sepolia.etherscan.io/tx/"+txHash || row.FirstName != "Crypto" || row.StarsCredited != 500 ||
		row.CreditedAt == nil || row.CreditedBy != "watcher" {
		t.Fatalf("credited row = %+v", row)
	}
	if next[0].Received != "0" || next[0].TxHash != "" || next[0].AddressURL == "" {
		t.Fatalf("pending row = %+v", next[0])
	}

	found, _, err := store.ListCryptoInvoices(ctx, 0, 10, "", txHash)
	if err != nil || len(found) != 1 || found[0].ID != credited {
		t.Fatalf("by tx hash = %+v err=%v", found, err)
	}
	found, _, err = store.ListCryptoInvoices(ctx, 0, 10, "", fmt.Sprintf("#%d", paid))
	if err != nil || len(found) != 1 || found[0].ID != paid {
		t.Fatalf("by invoice id = %+v err=%v", found, err)
	}
	found, _, err = store.ListCryptoInvoices(ctx, 0, 10, "", byUser[0].Address)
	if err != nil || len(found) != 1 || found[0].ID != paid {
		t.Fatalf("by address = %+v err=%v", found, err)
	}
	attention, _, err := store.ListCryptoInvoices(ctx, 0, 10, "attention", fmt.Sprint(userID))
	if err != nil || len(attention) != 1 || attention[0].ID != paid {
		t.Fatalf("attention = %+v err=%v", attention, err)
	}
	open, _, err := store.ListCryptoInvoices(ctx, 0, 10, "open", fmt.Sprint(userID))
	if err != nil || len(open) != 1 || open[0].ID != pending {
		t.Fatalf("open = %+v err=%v", open, err)
	}
	if _, _, err := store.ListCryptoInvoices(ctx, 0, 10, "bogus", ""); err == nil {
		t.Fatal("unknown status filter accepted")
	}

	totals, err := store.CryptoPayTotals(ctx)
	if err != nil || totals.Invoices < 3 || totals.Credited < 1 || totals.StarsCredited < 500 || totals.NeedsAttention < 1 {
		t.Fatalf("totals = %+v err=%v", totals, err)
	}
}

func TestCryptoScale(t *testing.T) {
	cases := map[[2]string]string{
		{"0", "18"}:                   "0",
		{"2997000000000000", "18"}:    "0.002997",
		{"1000000000000000000", "18"}: "1",
		{"1990000", "6"}:              "1.99",
		{"5", "6"}:                    "0.000005",
		{"123", "0"}:                  "123",
		{"garbage", "18"}:             "0",
	}
	for in, want := range cases {
		var dec int
		fmt.Sscan(in[1], &dec)
		if got := cryptoScale(in[0], dec); got != want {
			t.Errorf("cryptoScale(%s, %d) = %s, want %s", in[0], dec, got, want)
		}
	}
}
