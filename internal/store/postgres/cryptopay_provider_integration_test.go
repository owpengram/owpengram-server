package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// TestCryptoPayProviderStorePostgres runs the hosted payment provider
// (NOWPayments) persistence against a real PG: the settings row with
// optimistic versions, provider invoices kept out of the wallet's deposit
// address queries, the provider payment upsert (verified flag, cross-invoice
// conflict), the invoice state update never taking back a credit, and the
// poll list.
func TestCryptoPayProviderStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	st := NewCryptoPayStore(pool)
	stars := NewStarsStore(pool)
	users := NewUserStore(pool)
	suffix := randomSuffix(t)
	keyID := "nowpayments-test-" + suffix

	buyer, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "+1668" + suffix + "01", FirstName: "NPBuyer"})
	if err != nil {
		t.Fatalf("create buyer: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_provider_payments WHERE invoice_id IN (SELECT id FROM cryptopay_invoices WHERE key_id = $1)", keyID)
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_credits WHERE invoice_id IN (SELECT id FROM cryptopay_invoices WHERE key_id = $1)", keyID)
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_invoices WHERE key_id = $1", keyID)
		_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_provider_settings WHERE id = 1")
		_, _ = pool.Exec(ctx, "DELETE FROM stars_transactions WHERE user_id = $1", buyer.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM stars_balances WHERE user_id = $1", buyer.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", buyer.ID)
	})
	_, _ = pool.Exec(ctx, "DELETE FROM cryptopay_provider_settings WHERE id = 1")

	// Settings: none yet, then versioned saves.
	if o, err := st.GetProviderSettings(ctx); err != nil || o.Version != 0 || o.Provider != "" {
		t.Fatalf("empty settings = %+v %v", o, err)
	}
	saved, err := st.SaveProviderSettings(ctx, domain.CryptoPayProviderSettings{Provider: "nowpayments",
		NowPaymentsAPIKeySealed: []byte{1, 2, 3}, NowPaymentsIPNSecretSealed: []byte{4, 5}, NowPaymentsKeyCheck: "kc",
		NowPaymentsAPIKeyHint: "abcd…wxyz", NowPaymentsSandbox: true, UpdatedBy: "ops"}, 0)
	if err != nil || saved.Version != 1 || string(saved.NowPaymentsAPIKeySealed) != "\x01\x02\x03" || !saved.NowPaymentsSandbox {
		t.Fatalf("first save = %+v %v", saved, err)
	}
	if _, err := st.SaveProviderSettings(ctx, saved, 0); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("second insert: %v", err)
	}
	saved.Provider = ""
	if again, err := st.SaveProviderSettings(ctx, saved, 1); err != nil || again.Version != 2 || again.Provider != "" {
		t.Fatalf("update = %+v %v", again, err)
	}
	if _, err := st.SaveProviderSettings(ctx, saved, 1); !errors.Is(err, domain.ErrCryptoPaySettingsConflict) {
		t.Fatalf("stale update: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	newInvoice := func(index int64) domain.CryptoInvoice {
		inv, err := st.CreateInvoice(ctx, domain.CryptoInvoice{
			UserID: buyer.ID, Chain: "nowpayments", Asset: "USD", Decimals: 2, KeyID: keyID, DerivationIndex: index,
			Address: "nowpayments:" + suffix + string(rune('0'+index)), Stars: 100, USDCents: 199, RateUSD: "1", AmountRaw: "199",
			Status: domain.CryptoInvoicePending, CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour), UpdatedAt: now,
			Provider: "nowpayments", ProviderSandbox: true,
		})
		if err != nil {
			t.Fatalf("create invoice %d: %v", index, err)
		}
		return inv
	}
	inv := newInvoice(0)
	other := newInvoice(1)
	if inv.Provider != "nowpayments" || !inv.ProviderSandbox || inv.ProviderInvoiceID != "" {
		t.Fatalf("created = %+v", inv)
	}
	if open, err := st.CountOpenInvoicesByKey(ctx, now); err != nil {
		t.Fatal(err)
	} else {
		for _, o := range open {
			if o.KeyID == keyID {
				t.Fatalf("provider invoices counted as wallet deposit addresses: %+v", o)
			}
		}
	}

	remoteID := "45226" + suffix
	inv, err = st.SetInvoiceProvider(ctx, inv.ID, remoteID, "https://nowpayments.io/payment/?iid="+remoteID)
	if err != nil || inv.ProviderInvoiceID != remoteID || inv.ProviderURL == "" {
		t.Fatalf("set provider = %+v %v", inv, err)
	}
	if _, err := st.SetInvoiceProvider(ctx, inv.ID, "other", ""); err == nil {
		t.Fatal("provider invoice id replaced")
	}
	if _, err := st.SetInvoiceProvider(ctx, other.ID, remoteID, ""); err == nil {
		t.Fatal("one provider invoice on two invoices")
	}
	if got, ok, err := st.GetInvoice(ctx, inv.ID); err != nil || !ok || got.ProviderInvoiceID != remoteID || !got.ProviderSandbox {
		t.Fatalf("get = %+v %v %v", got, ok, err)
	}

	// Payments.
	pay := domain.CryptoProviderPayment{Provider: "nowpayments", PaymentID: "55" + suffix, InvoiceID: inv.ID, Status: "finished",
		PayCurrency: "btc", ActuallyPaid: "0.00002", PriceAmount: "1.99", PriceCurrency: "usd", OutcomeAmount: "1.95",
		OutcomeCurrency: "usdttrc20", Verified: true, CreatedAt: now, UpdatedAt: now, CheckedAt: now}
	if p, err := st.UpsertProviderPayment(ctx, pay); err != nil || !p.Verified || p.CheckedAt.IsZero() {
		t.Fatalf("upsert = %+v %v", p, err)
	}
	// Same status, unverified: stays verified; another status: not.
	pay.Verified, pay.CheckedAt, pay.UpdatedAt = false, time.Time{}, now.Add(time.Minute)
	if p, err := st.UpsertProviderPayment(ctx, pay); err != nil || !p.Verified || !p.UpdatedAt.Equal(now) || p.CheckedAt.IsZero() {
		t.Fatalf("unverified same status = %+v %v", p, err)
	}
	pay.Status = "partially_paid"
	if p, err := st.UpsertProviderPayment(ctx, pay); err != nil || p.Verified || !p.UpdatedAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("unverified new status = %+v %v", p, err)
	}
	moved := pay
	moved.InvoiceID = other.ID
	if _, err := st.UpsertProviderPayment(ctx, moved); !errors.Is(err, domain.ErrCryptoProviderPaymentConflict) {
		t.Fatalf("payment moved to another invoice: %v", err)
	}
	if list, err := st.ListProviderPayments(ctx, inv.ID); err != nil || len(list) != 1 || list[0].Status != "partially_paid" {
		t.Fatalf("list = %+v %v", list, err)
	}

	// Invoice state, poll list, credit.
	upd, err := st.UpdateProviderInvoiceState(ctx, domain.CryptoProviderInvoiceState{InvoiceID: inv.ID, Status: domain.CryptoInvoicePaid,
		ProviderPaymentID: pay.PaymentID, ProviderStatus: "finished", PayCurrency: "btc", ActuallyPaid: "0.00002",
		OutcomeAmount: "1.95", OutcomeCurrency: "usdttrc20", UpdatedAt: now})
	if err != nil || upd.Status != domain.CryptoInvoicePaid || upd.ProviderPaymentID != pay.PaymentID || upd.OutcomeAmount != "1.95" {
		t.Fatalf("state = %+v %v", upd, err)
	}
	if list, err := st.ListProviderInvoicesToPoll(ctx, "nowpayments", now.Add(-time.Hour), 1000); err != nil || !hasInvoice(list, inv.ID) || !hasInvoice(list, other.ID) {
		t.Fatalf("poll list %v", err)
	}
	res, err := st.CreditInvoice(ctx, domain.CryptoCreditRequest{InvoiceID: inv.ID, TxHash: pay.PaymentID, Actor: "nowpayments",
		Status: domain.CryptoInvoiceCredited, ReceivedRaw: "199", ConfirmedRaw: "199", SurplusRaw: "0", Title: "Crypto purchase",
		Description: "test", Date: now})
	if err != nil || !res.Credited {
		t.Fatalf("credit = %+v %v", res, err)
	}
	if again, err := st.CreditInvoice(ctx, domain.CryptoCreditRequest{InvoiceID: inv.ID, TxHash: pay.PaymentID, Actor: "nowpayments",
		Status: domain.CryptoInvoiceCredited, ReceivedRaw: "199", ConfirmedRaw: "199", SurplusRaw: "0", Date: now}); err != nil || again.Credited {
		t.Fatalf("second credit = %+v %v", again, err)
	}
	if upd, err := st.UpdateProviderInvoiceState(ctx, domain.CryptoProviderInvoiceState{InvoiceID: inv.ID, Status: domain.CryptoInvoiceSeen,
		ProviderStatus: "confirming", UpdatedAt: now}); err != nil || upd.Status != domain.CryptoInvoiceCredited {
		t.Fatalf("credit taken back: %+v %v", upd, err)
	}
	// A credited invoice is polled while one of its payments is not final
	// and verified.
	if list, err := st.ListProviderInvoicesToPoll(ctx, "nowpayments", now.Add(-time.Hour), 1000); err != nil || !hasInvoice(list, inv.ID) {
		t.Fatalf("credited invoice with an unsettled payment not polled: %v", err)
	}
	pay.Status, pay.Verified = "finished", true
	if _, err := st.UpsertProviderPayment(ctx, pay); err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListProviderInvoicesToPoll(ctx, "nowpayments", now.Add(-time.Hour), 1000); err != nil || hasInvoice(list, inv.ID) {
		t.Fatalf("credited invoice still polled: %v", err)
	}
	if b, err := stars.GetBalance(ctx, buyer.ID); err != nil || b.Balance != 100 {
		t.Fatalf("balance = %+v %v", b, err)
	}

	// An extra payment (paid twice): flagged, not credited; the operator's
	// Credit adds the Stars exactly once, a later upsert keeps the decision.
	if extra, err := st.ListOpenExtraProviderPayments(ctx, "nowpayments", 1000); err != nil || hasPayment(extra, pay.PaymentID) {
		t.Fatalf("the credited payment listed as extra: %v", err)
	}
	second := pay
	second.PaymentID, second.PayCurrency, second.CreatedAt, second.UpdatedAt = "56"+suffix, "eth", now.Add(time.Minute), now.Add(time.Minute)
	if _, err := st.UpsertProviderPayment(ctx, second); err != nil {
		t.Fatal(err)
	}
	if extra, err := st.ListOpenExtraProviderPayments(ctx, "nowpayments", 1000); err != nil || !hasPayment(extra, second.PaymentID) {
		t.Fatalf("extra payment not listed: %v", err)
	}
	req := domain.CryptoProviderPaymentSettle{Provider: "nowpayments", PaymentID: second.PaymentID, InvoiceID: inv.ID, Credit: true,
		Actor: "admin:ops", Note: "paid twice", Title: "Crypto purchase", Description: "extra", Date: now}
	if _, err := st.SettleProviderPayment(ctx, domain.CryptoProviderPaymentSettle{Provider: "nowpayments", PaymentID: second.PaymentID,
		InvoiceID: other.ID, Credit: true, Actor: "admin:ops", Date: now}); !errors.Is(err, domain.ErrCryptoInvoiceNotFound) {
		t.Fatalf("settled through another invoice: %v", err)
	}
	for i := 0; i < 2; i++ {
		r, err := st.SettleProviderPayment(ctx, req)
		if err != nil || r.Settled != (i == 0) || r.Payment.Resolution != domain.CryptoExtraPaymentCredited || r.Payment.StarsCredited != 100 ||
			r.Payment.ResolvedBy != "admin:ops" || r.Payment.ResolvedAt.IsZero() || r.Payment.Note != "paid twice" {
			t.Fatalf("settle #%d = %+v %v", i, r, err)
		}
	}
	second.Verified = false
	if p, err := st.UpsertProviderPayment(ctx, second); err != nil || p.Resolution != domain.CryptoExtraPaymentCredited || p.StarsCredited != 100 {
		t.Fatalf("upsert reset the decision: %+v %v", p, err)
	}
	if extra, err := st.ListOpenExtraProviderPayments(ctx, "nowpayments", 1000); err != nil || hasPayment(extra, second.PaymentID) {
		t.Fatalf("decided extra payment still listed: %v", err)
	}
	if b, err := stars.GetBalance(ctx, buyer.ID); err != nil || b.Balance != 200 {
		t.Fatalf("balance after extra credit = %+v %v", b, err)
	}
	third := pay
	third.PaymentID, third.Status, third.CreatedAt = "57"+suffix, "partially_paid", now.Add(2*time.Minute)
	if _, err := st.UpsertProviderPayment(ctx, third); err != nil {
		t.Fatal(err)
	}
	r, err := st.SettleProviderPayment(ctx, domain.CryptoProviderPaymentSettle{Provider: "nowpayments", PaymentID: third.PaymentID,
		InvoiceID: inv.ID, Actor: "admin:ops", Note: "refunded", Date: now})
	if err != nil || !r.Settled || r.Credited || r.Payment.Resolution != domain.CryptoExtraPaymentResolved || r.Payment.StarsCredited != 0 {
		t.Fatalf("resolve = %+v %v", r, err)
	}
	if b, err := stars.GetBalance(ctx, buyer.ID); err != nil || b.Balance != 200 {
		t.Fatalf("balance after resolve = %+v %v", b, err)
	}
}

func hasPayment(list []domain.CryptoProviderPayment, id string) bool {
	for _, p := range list {
		if p.PaymentID == id {
			return true
		}
	}
	return false
}

func hasInvoice(list []domain.CryptoInvoice, id int64) bool {
	for _, inv := range list {
		if inv.ID == id {
			return true
		}
	}
	return false
}
