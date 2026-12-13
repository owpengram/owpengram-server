package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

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

	// Settings: the table is a singleton, so save what is there (every
	// column, the retired xpub too) and put it back afterwards.
	var backup *string
	if err := pool.QueryRow(ctx, `SELECT row_to_json(s)::text FROM cryptopay_settings s WHERE id = 1`).Scan(&backup); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_settings")
		if backup != nil {
			_, _ = pool.Exec(ctx, `INSERT INTO cryptopay_settings SELECT * FROM json_populate_record(NULL::cryptopay_settings, $1::json)`, *backup)
		}
	})
	_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_settings")

	empty, err := st.GetSettingsOverride(ctx)
	if err != nil || empty.Version != 0 || empty.Enabled != nil || empty.Tokens != nil {
		t.Fatalf("empty override = %+v err=%v", empty, err)
	}

	// A row saved by the retired watch-only mode (xpub column set) loads;
	// the xpub is ignored and survives an update untouched.
	if _, err := pool.Exec(ctx, `INSERT INTO cryptopay_settings (id, enabled, xpub, chains, packages, version, updated_by)
VALUES (1, true, 'xpub6Legacy`+suffix+`', 'sepolia', '100:1.99', 7, 'old-panel')`); err != nil {
		t.Fatal(err)
	}
	legacy, err := st.GetSettingsOverride(ctx)
	if err != nil || legacy.Version != 7 || legacy.Enabled == nil || !*legacy.Enabled || legacy.Chains == nil || *legacy.Chains != "sepolia" ||
		legacy.Packages == nil || legacy.InvoiceTTL != nil {
		t.Fatalf("legacy row = %+v err=%v", legacy, err)
	}
	ttl := "30m"
	legacy.InvoiceTTL = &ttl
	if saved, err := st.SaveSettingsOverride(ctx, legacy, 7); err != nil || saved.Version != 8 || saved.InvoiceTTL == nil || *saved.InvoiceTTL != ttl {
		t.Fatalf("legacy update = %+v err=%v", saved, err)
	}
	var oldXPub *string
	if err := pool.QueryRow(ctx, `SELECT xpub FROM cryptopay_settings WHERE id = 1`).Scan(&oldXPub); err != nil || oldXPub == nil {
		t.Fatalf("legacy xpub column: %v %v", oldXPub, err)
	}
	_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_settings")

	on, chains, rpc, explorer := true, "sepolia,base", "base=https://base.example/v2/k", "base=https://basescan.org"
	tokens, packages, rates := "base:USDC:0x833589fCD6eDb6E08f4c7C32D4f71b54bdA02913:6", "100:1.99", "ETH:3000,USDC:1"
	poll, late, sweepTo, sweepMin := "10s", "24h", "0x000000000000000000000000000000000000dEaD", "0.5"
	now := time.Now().UTC().Truncate(time.Microsecond)
	full := domain.CryptoPaySettingsOverride{Enabled: &on, Chains: &chains, RPCURL: &rpc, ExplorerURL: &explorer, Tokens: &tokens,
		Packages: &packages, Rates: &rates, PollInterval: &poll, LateWindow: &late, AutoSweepTo: &sweepTo, AutoSweepMin: &sweepMin,
		UpdatedBy: "ops", UpdatedAt: now}
	saved, err := st.SaveSettingsOverride(ctx, full, 0)
	if err != nil || saved.Version != 1 {
		t.Fatalf("first save = %+v err=%v", saved, err)
	}
	if _, err := st.SaveSettingsOverride(ctx, domain.CryptoPaySettingsOverride{Enabled: &on}, 0); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("second insert at version 0: %v", err)
	}
	got, err := st.GetSettingsOverride(ctx)
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	if err != nil || got.Version != 1 || got.Enabled == nil || !*got.Enabled || str(got.Chains) != chains || str(got.RPCURL) != rpc ||
		str(got.ExplorerURL) != explorer || str(got.Tokens) != tokens || str(got.Packages) != packages || str(got.Rates) != rates ||
		got.InvoiceTTL != nil || str(got.PollInterval) != poll || str(got.LateWindow) != late || str(got.AutoSweepTo) != sweepTo ||
		str(got.AutoSweepMin) != sweepMin || got.Confirmations != nil || got.UpdatedBy != "ops" || !got.UpdatedAt.Equal(now) {
		t.Fatalf("read back = %+v err=%v", got, err)
	}
	conf := "sepolia=5"
	got.Tokens, got.Confirmations = nil, &conf
	saved, err = st.SaveSettingsOverride(ctx, got, 1)
	if err != nil || saved.Version != 2 {
		t.Fatalf("update = %+v err=%v", saved, err)
	}
	if _, err := st.SaveSettingsOverride(ctx, got, 1); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("stale update: %v", err)
	}
	got, _ = st.GetSettingsOverride(ctx)
	if got.Tokens != nil || got.Confirmations == nil || *got.Confirmations != conf || got.Version != 2 || str(got.LateWindow) != late {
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
