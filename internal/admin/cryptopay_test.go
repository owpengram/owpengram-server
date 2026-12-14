package admin

import (
	"context"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

type fakeCryptoPay struct {
	enabled  bool
	inv      domain.CryptoInvoice
	credits  int
	resolves int
	actor    string
	note     string
}

func (f *fakeCryptoPay) Enabled() bool { return f.enabled }

func (f *fakeCryptoPay) Invoice(_ context.Context, id int64) (domain.CryptoInvoice, bool, error) {
	if id != f.inv.ID {
		return domain.CryptoInvoice{}, false, nil
	}
	return f.inv, true, nil
}

func (f *fakeCryptoPay) AdminCredit(_ context.Context, id int64, actor, note string) (domain.CryptoCreditResult, error) {
	if f.inv.UserID == 0 {
		return domain.CryptoCreditResult{}, domain.ErrCryptoInvoiceOwnerGone
	}
	f.actor, f.note = actor, note
	if f.inv.Status.Credited() {
		return domain.CryptoCreditResult{Invoice: f.inv}, nil
	}
	f.credits++
	f.inv.Status = domain.CryptoInvoiceCredited
	return domain.CryptoCreditResult{Invoice: f.inv, Balance: domain.StarsBalance{Balance: 600}, Credited: true}, nil
}

func (f *fakeCryptoPay) AdminResolve(_ context.Context, id int64, actor, note string) (domain.CryptoInvoice, error) {
	f.resolves++
	f.inv.Status = domain.CryptoInvoiceCredited
	return f.inv, nil
}

func newCryptoPayFixture() (*Service, *fakeCryptoPay) {
	fake := &fakeCryptoPay{enabled: true, inv: domain.CryptoInvoice{ID: 17, UserID: 1001, Stars: 500, Status: domain.CryptoInvoiceUnderpaid, Chain: "sepolia", Asset: "ETH"}}
	return NewService(Dependencies{Commands: newMemoryCommandRepo(), CryptoPay: fake, Now: fixedNow}), fake
}

func TestCreditCryptoInvoiceDryRunExecuteAndReplay(t *testing.T) {
	svc, fake := newCryptoPayFixture()
	ctx := context.Background()
	dry, err := svc.CreditCryptoInvoice(ctx, CryptoPayInvoiceRequest{CommandMeta: meta("cp-dry", true), InvoiceID: 17})
	if err != nil || !dry.DryRun || fake.credits != 0 {
		t.Fatalf("dry run: %+v %v credits=%d", dry, err, fake.credits)
	}
	res, err := svc.CreditCryptoInvoice(ctx, CryptoPayInvoiceRequest{CommandMeta: meta("cp-1", false), InvoiceID: 17})
	if err != nil || res.Message != "stars credited" || res.TargetUserID != 1001 || fake.credits != 1 {
		t.Fatalf("credit: %+v %v credits=%d", res, err, fake.credits)
	}
	if fake.actor != "alice" || fake.note != "operator decision" {
		t.Fatalf("actor/note = %q/%q", fake.actor, fake.note)
	}
	// Same command id: the journal replays, nothing is credited again.
	replay, err := svc.CreditCryptoInvoice(ctx, CryptoPayInvoiceRequest{CommandMeta: meta("cp-1", false), InvoiceID: 17})
	if err != nil || !replay.AlreadyExecuted || fake.credits != 1 {
		t.Fatalf("replay: %+v %v credits=%d", replay, err, fake.credits)
	}
	// A new command on a credited invoice: idempotent at the service.
	again, err := svc.CreditCryptoInvoice(ctx, CryptoPayInvoiceRequest{CommandMeta: meta("cp-2", false), InvoiceID: 17})
	if err != nil || !strings.Contains(again.Message, "already credited") || fake.credits != 1 {
		t.Fatalf("again: %+v %v", again, err)
	}
}

func TestCryptoInvoiceCommandsValidate(t *testing.T) {
	svc, fake := newCryptoPayFixture()
	ctx := context.Background()
	noReason := meta("cp-x", false)
	noReason.Reason = " "
	if _, err := svc.CreditCryptoInvoice(ctx, CryptoPayInvoiceRequest{CommandMeta: noReason, InvoiceID: 17}); err == nil {
		t.Fatal("credit without a reason accepted")
	}
	if _, err := svc.CreditCryptoInvoice(ctx, CryptoPayInvoiceRequest{CommandMeta: meta("cp-y", false), InvoiceID: 99}); err == nil {
		t.Fatal("unknown invoice accepted")
	}
	fake.inv.UserID = 0
	if _, err := svc.CreditCryptoInvoice(ctx, CryptoPayInvoiceRequest{CommandMeta: meta("cp-z", false), InvoiceID: 17}); err == nil || !strings.Contains(err.Error(), "deleted") {
		t.Fatalf("deleted owner: %v", err)
	}
	res, err := svc.ResolveCryptoInvoice(ctx, CryptoPayInvoiceRequest{CommandMeta: meta("cp-r", false), InvoiceID: 17})
	if err != nil || fake.resolves != 1 || res.Message != "invoice resolved" {
		t.Fatalf("resolve: %+v %v", res, err)
	}
	// Crypto payments off: old invoices can still be settled by hand.
	fake.enabled = false
	if _, err := svc.ResolveCryptoInvoice(ctx, CryptoPayInvoiceRequest{CommandMeta: meta("cp-off", false), InvoiceID: 17}); err != nil || fake.resolves != 2 {
		t.Fatalf("resolve while off: %v (resolves=%d)", err, fake.resolves)
	}
}
