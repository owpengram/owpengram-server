package cryptopay_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/domain"
)

func (h *npHarness) gets() int {
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	return h.api.gets
}

// No IPN ever arrives (live NOWPayments): the poller cannot find the payment
// (no API-key-only list), the buyer's return URL with NP_id does, after the
// API confirms it; repeat returns change nothing.
func TestNowPaymentsReturnURLCreditsWithoutIPN(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t)
	token, inv := h.checkout(t)
	h.api.setPayment("8001", npPayment(inv, "finished"))

	// The poller knows no payment of the invoice: no API call, no credit.
	before := h.gets()
	cryptopay.PollNowPayments(ctx, h.svc)
	if h.gets() != before || h.invoice(t, inv.ID).Status.Credited() || h.balance(t) != 0 {
		t.Fatalf("poller without a known payment: gets %d->%d status %s", before, h.gets(), h.invoice(t, inv.ID).Status)
	}

	got, err := h.svc.CheckoutProviderReturn(ctx, token, "8001")
	if err != nil || got.ID != inv.ID || got.Status != domain.CryptoInvoiceCredited {
		t.Fatalf("return: %+v %v", got, err)
	}
	if inv := h.invoice(t, inv.ID); inv.CreditTxHash != "8001" || inv.StarsCredited != 100 || h.balance(t) != 100 || len(h.notify.credited) != 1 {
		t.Fatalf("after return: %+v balance %d credited events %d", inv, h.balance(t), len(h.notify.credited))
	}
	pays, err := h.svc.ProviderPayments(ctx, inv.ID)
	if err != nil || len(pays) != 1 || !pays[0].Verified || pays[0].PaymentID != "8001" {
		t.Fatalf("recorded payments: %+v %v", pays, err)
	}

	// Repeat hits (page reloads, the page's own checks, later visits): no
	// second credit, and no API call for a payment known final.
	calls := h.gets()
	for i := 0; i < 3; i++ {
		h.now = h.now.Add(time.Minute)
		if got, err := h.svc.CheckoutProviderReturn(ctx, token, "8001"); err != nil || !got.Status.Credited() {
			t.Fatalf("repeat %d: %+v %v", i, got, err)
		}
	}
	cryptopay.PollNowPayments(ctx, h.svc)
	if h.balance(t) != 100 || len(h.notify.credited) != 1 || h.gets() != calls {
		t.Fatalf("repeats: balance %d credited events %d gets %d->%d", h.balance(t), len(h.notify.credited), calls, h.gets())
	}
}

// A payment id that is not one of the checkout's payments is ignored: never
// credited, never recorded, whatever the URL says.
func TestNowPaymentsReturnURLForeignPaymentIgnored(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t)
	token, inv := h.checkout(t)
	token2, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 100, FormID: 8})
	if err != nil {
		t.Fatal(err)
	}
	inv2, err := h.svc.CheckoutInvoice(ctx, token2, cryptopay.CheckoutCoinNowPayments)
	if err != nil {
		t.Fatal(err)
	}
	step := func() { h.now = h.now.Add(11 * time.Second) } // past the per-checkout limit

	// Another checkout's payment (order mismatch).
	h.api.setPayment("9001", npPayment(inv2, "finished"))
	if _, err := h.svc.CheckoutProviderReturn(ctx, token, "9001"); !errors.Is(err, cryptopay.ErrForeignProviderPayment) {
		t.Fatalf("foreign order: %v", err)
	}
	// This order id but another NOWPayments invoice.
	step()
	other := npPayment(inv, "finished")
	other["invoice_id"] = json.Number("1")
	h.api.setPayment("9002", other)
	if _, err := h.svc.CheckoutProviderReturn(ctx, token, "9002"); !errors.Is(err, cryptopay.ErrForeignProviderPayment) {
		t.Fatalf("foreign NOWPayments invoice: %v", err)
	}
	// Not a payment at NOWPayments.
	step()
	if _, err := h.svc.CheckoutProviderReturn(ctx, token, "404404"); !errors.Is(err, cryptopay.ErrForeignProviderPayment) {
		t.Fatalf("unknown payment: %v", err)
	}
	// Not a payment id at all: no API call.
	calls := h.gets()
	for _, bad := range []string{"", "abc", "1/2", "12?x=1", "1 2", "123456789012345678901234567890123"} {
		if _, err := h.svc.CheckoutProviderReturn(ctx, token, bad); !errors.Is(err, cryptopay.ErrForeignProviderPayment) {
			t.Fatalf("bad id %q: %v", bad, err)
		}
	}
	if h.gets() != calls {
		t.Fatal("a malformed payment id reached the API")
	}
	// Unknown checkout token.
	if _, err := h.svc.CheckoutProviderReturn(ctx, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "9001"); !errors.Is(err, domain.ErrCryptoCheckoutNotFound) {
		t.Fatalf("unknown token: %v", err)
	}
	for _, id := range []int64{inv.ID, inv2.ID} {
		if got := h.invoice(t, id); got.Status.Credited() || got.ProviderPaymentID != "" {
			t.Fatalf("invoice %d touched: %+v", id, got)
		}
		if pays, _ := h.svc.ProviderPayments(ctx, id); len(pays) != 0 {
			t.Fatalf("invoice %d recorded %+v", id, pays)
		}
	}
	if h.balance(t) != 0 {
		t.Fatalf("balance %d", h.balance(t))
	}

	// The API is read at most every few seconds per checkout (the unknown
	// payment above was read just now).
	h.api.setPayment("9003", npPayment(inv, "finished"))
	calls = h.gets()
	if got, err := h.svc.CheckoutProviderReturn(ctx, token, "9003"); err != nil || got.Status.Credited() || h.gets() != calls {
		t.Fatalf("throttled: %+v %v gets %d->%d", got, err, calls, h.gets())
	}
	step()
	if got, err := h.svc.CheckoutProviderReturn(ctx, token, "9003"); err != nil || !got.Status.Credited() || h.balance(t) != 100 {
		t.Fatalf("after the limit: %+v %v", got, err)
	}
}

// A return with a payment still in progress records it; the poller follows
// it from then on and credits once NOWPayments finishes it.
func TestNowPaymentsReturnURLInProgressThenPolled(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t)
	token, inv := h.checkout(t)
	h.api.setPayment("8101", npPayment(inv, "confirming"))
	got, err := h.svc.CheckoutProviderReturn(ctx, token, "8101")
	if err != nil || got.Status != domain.CryptoInvoiceSeen || got.ProviderPaymentID != "8101" || h.balance(t) != 0 {
		t.Fatalf("in progress: %+v %v", got, err)
	}
	h.api.setPayment("8101", npPayment(inv, "finished"))
	h.now = h.now.Add(2 * time.Minute)
	cryptopay.PollNowPayments(ctx, h.svc)
	if got := h.invoice(t, inv.ID); got.Status != domain.CryptoInvoiceCredited || h.balance(t) != 100 {
		t.Fatalf("after poll: %s balance %d", got.Status, h.balance(t))
	}
}

// The buyer pays NOWPayments' fees by default: the invoice asks for it and
// the minimum is measured the same way; the admin panel can switch it off
// and name the payout currency.
func TestNowPaymentsFeesPaidByBuyer(t *testing.T) {
	h := newNPHarness(t, fakeSealer{}, nil, nil)
	ctx := context.Background()
	h.selectNowPayments(t)
	v, err := h.svc.ProviderView(ctx)
	if err != nil || !v.FeePaidByUser || v.PayoutCurrency != "usdtsol" || v.PayoutCurrencySet {
		t.Fatalf("default view: %+v %v", v, err)
	}
	_, _ = h.checkout(t)
	h.api.mu.Lock()
	req, fees := h.api.invoices[len(h.api.invoices)-1], append([]string(nil), h.api.minFee...)
	h.api.mu.Unlock()
	if req["is_fee_paid_by_user"] != true {
		t.Fatalf("invoice request %v", req)
	}
	if len(fees) == 0 {
		t.Fatal("no minimum measured")
	}
	for _, f := range fees {
		if f != "true" {
			t.Fatalf("min-amount is_fee_paid_by_user = %q", fees)
		}
	}

	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{PayoutCurrency: ptr("usdt-sol"), ExpectedVersion: v.Version}, "ops"); err == nil {
		t.Fatal("a malformed payout currency was taken")
	}
	off := false
	if _, err := h.svc.ApplyProviderSettings(ctx, cryptopay.ProviderChange{FeePaidByUser: &off, PayoutCurrency: ptr(" USDTTRC20 "),
		ExpectedVersion: v.Version}, "ops"); err != nil {
		t.Fatal(err)
	}
	if v, err = h.svc.ProviderView(ctx); err != nil || v.FeePaidByUser || v.PayoutCurrency != "usdttrc20" || !v.PayoutCurrencySet {
		t.Fatalf("view after the change: %+v %v", v, err)
	}
	h.api.mu.Lock()
	h.api.minFee = nil
	h.api.mu.Unlock()
	cryptopay.ForceNowPaymentsMinimum(ctx, h.svc)
	token, _, err := h.svc.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: 100, FormID: 9})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.CheckoutInvoice(ctx, token, cryptopay.CheckoutCoinNowPayments); err != nil {
		t.Fatal(err)
	}
	h.api.mu.Lock()
	req, fees = h.api.invoices[len(h.api.invoices)-1], append([]string(nil), h.api.minFee...)
	h.api.mu.Unlock()
	if _, ok := req["is_fee_paid_by_user"]; ok {
		t.Fatalf("merchant pays: invoice request %v", req)
	}
	if len(fees) == 0 {
		t.Fatal("the minimum was not measured again")
	}
	for _, f := range fees {
		if f != "" {
			t.Fatalf("merchant pays: min-amount is_fee_paid_by_user = %q", fees)
		}
	}
}

func ptr[T any](v T) *T { return &v }
