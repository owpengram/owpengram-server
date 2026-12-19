package postgres

import (
	"context"
	"errors"
	"math/rand"
	"sync"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// wave3-money phase 1: invoice links, one-shot forms, charges and refunds.

type linkFixture struct {
	pool   interface{}
	msgs   *MessageStore
	stars  *StarsStore
	life   *StarGiftLifecycleStore
	payer  domain.User
	bot    domain.User
	link   domain.BotInvoiceLink
	now    int
	suffix string
}

func newLinkFixture(t *testing.T, amount int64, period int) *linkFixture {
	t.Helper()
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	msgs := NewMessageStore(pool)
	f := &linkFixture{pool: pool, msgs: msgs, stars: NewStarsStore(pool), life: NewStarGiftLifecycleStore(pool, msgs, 1_000_000), suffix: suffix}
	f.payer = createTestUser(t, ctx, users, "+1897"+suffix+"01", "LinkPayer", "")
	f.bot = createTestUser(t, ctx, users, "+1897"+suffix+"02", "LinkBot", "")
	registerTestBot(t, ctx, pool, f.bot.ID, f.payer.ID)
	f.now = int(time.Now().Unix())
	link, err := msgs.CreateBotInvoiceLink(ctx, domain.BotInvoiceLink{BotUserID: f.bot.ID, Slug: "slug" + suffix, Title: "Pro",
		Description: "Pro plan", Payload: "pro-1", Amount: amount, SubscriptionPeriod: period, Date: f.now})
	if err != nil {
		t.Fatalf("create link: %v", err)
	}
	f.link = link
	return f
}

func (f *linkFixture) form(t *testing.T, _ int64) int64 {
	t.Helper()
	return f.formAt(t, f.now)
}

func (f *linkFixture) formAt(t *testing.T, date int) int64 {
	t.Helper()
	formID := rand.Int63n(1<<62) + 1
	if err := f.msgs.CreateStarsPaymentForm(context.Background(), domain.StarsPaymentForm{FormID: formID, UserID: f.payer.ID,
		Kind: domain.StarsFormInvoiceLink, LinkID: f.link.ID, Amount: f.link.Amount, Period: f.link.SubscriptionPeriod, Date: date}); err != nil {
		t.Fatalf("create form: %v", err)
	}
	return formID
}

func (f *linkFixture) balance(t *testing.T) int64 {
	t.Helper()
	bal, err := f.stars.GetBalance(context.Background(), f.payer.ID)
	if err != nil {
		t.Fatal(err)
	}
	return bal.Balance
}

func TestBotInvoiceLinkPaymentPostgres(t *testing.T) {
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	f := newLinkFixture(t, 30, 0)
	if _, _, err := f.stars.EnsureGrant(ctx, f.payer.ID, 100, 1700000000); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := f.msgs.BotInvoiceLinkBySlug(ctx, f.link.Slug); err != nil || !ok || got.ID != f.link.ID {
		t.Fatalf("slug lookup = %+v %v %v", got, ok, err)
	}
	formID := f.form(t, 1)

	// Double submit, sequential and concurrent: one charge, one debit.
	var wg sync.WaitGroup
	results := make([]domain.StarsCharge, 3)
	errs := make([]error, 3)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i], errs[i] = f.msgs.PayBotInvoiceLinkForm(ctx, formID, f.payer.ID, f.now)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil && !errors.Is(err, domain.ErrBotInvoiceSettled) {
			t.Fatalf("pay %d: %v", i, err)
		}
	}
	sent, charge, err := f.msgs.PayBotInvoiceLinkForm(ctx, formID, f.payer.ID, f.now+5)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if charge.ChargeID != domain.StarsChargeIDForForm(formID) || charge.Amount != 30 || charge.InvoiceSlug != f.link.Slug || charge.Payload != "pro-1" {
		t.Fatalf("charge = %+v", charge)
	}
	if !sent.Duplicate {
		t.Fatalf("replay was not answered from the committed message")
	}
	if got := f.balance(t); got != 70 {
		t.Fatalf("payer balance = %d, want 70 (debited once)", got)
	}
	st, err := f.life.BotStarsWalletStatus(ctx, f.bot.ID, f.now)
	if err != nil || st.Balance != 30 || st.Pending != 30 || st.Available != 0 {
		t.Fatalf("bot wallet = %+v %v, want 30 pending", st, err)
	}
	if sent.SenderMessage.Media == nil || sent.SenderMessage.Media.ServiceAction == nil {
		t.Fatalf("replayed sender message = %+v", sent.SenderMessage)
	}
	payment := sent.SenderMessage.Media.ServiceAction.Payment
	if payment == nil || payment.InvoiceSlug != f.link.Slug || payment.ChargeID != charge.ChargeID {
		t.Fatalf("service message payment = %+v", payment)
	}
	var updates int
	if err := testPool(t).QueryRow(ctx, `SELECT count(*) FROM bot_api_updates WHERE bot_user_id=$1`, f.bot.ID).Scan(&updates); err != nil || updates != 1 {
		t.Fatalf("bot updates = %d %v, want 1", updates, err)
	}

	// Refund while still pending: exact, keyed, idempotent.
	if err := f.msgs.RefundBotStarsCharge(ctx, f.bot.ID, f.payer.ID, charge.ChargeID, f.now); err != nil {
		t.Fatalf("refund: %v", err)
	}
	if err := f.msgs.RefundBotStarsCharge(ctx, f.bot.ID, f.payer.ID, charge.ChargeID, f.now); err != nil {
		t.Fatalf("repeated refund: %v", err)
	}
	if got := f.balance(t); got != 100 {
		t.Fatalf("payer balance after refund = %d, want 100", got)
	}
	st, _ = f.life.BotStarsWalletStatus(ctx, f.bot.ID, f.now)
	if st.Balance != 0 || st.Pending != 0 {
		t.Fatalf("bot wallet after refund = %+v", st)
	}
	if stored, ok, _ := f.msgs.StarsChargeByChargeID(ctx, charge.ChargeID); !ok || !stored.Refunded {
		t.Fatalf("stored charge = %+v", stored)
	}
	// Someone else's charge is not found.
	if err := f.msgs.RefundBotStarsCharge(ctx, f.payer.ID, f.bot.ID, charge.ChargeID, f.now); !errors.Is(err, domain.ErrBotInvoiceNotFound) {
		t.Fatalf("foreign refund = %v", err)
	}
}

func TestBotInvoiceLinkRefundAfterReleasePostgres(t *testing.T) {
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	f := newLinkFixture(t, 40, 0)
	if _, _, err := f.stars.EnsureGrant(ctx, f.payer.ID, 100, 1700000000); err != nil {
		t.Fatal(err)
	}
	_, charge, err := f.msgs.PayBotInvoiceLinkForm(ctx, f.form(t, 2), f.payer.ID, f.now)
	if err != nil {
		t.Fatal(err)
	}
	later := f.now + 22*86400
	if st, _ := f.life.BotStarsWalletStatus(ctx, f.bot.ID, later); st.Available != 40 || st.Pending != 0 {
		t.Fatalf("released wallet = %+v", st)
	}
	if err := f.msgs.RefundBotStarsCharge(ctx, f.bot.ID, f.payer.ID, charge.ChargeID, later); err != nil {
		t.Fatalf("refund after release: %v", err)
	}
	if st, _ := f.life.BotStarsWalletStatus(ctx, f.bot.ID, later); st.Balance != 0 || st.Available != 0 {
		t.Fatalf("wallet after refund = %+v", st)
	}
	if got := f.balance(t); got != 100 {
		t.Fatalf("payer balance = %d, want 100", got)
	}
}

func TestBotInvoiceLinkInsufficientAndExpiredPostgres(t *testing.T) {
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{PaidOnlyBotPayments: true, EarningsHoldDays: 21})
	f := newLinkFixture(t, 50, 0)
	if _, _, err := f.stars.EnsureGrant(ctx, f.payer.ID, 500, 1700000000); err != nil {
		t.Fatal(err)
	}
	formID := f.form(t, 3)
	// Free (granted) Stars do not count when purchased-only is on.
	if _, _, err := f.msgs.PayBotInvoiceLinkForm(ctx, formID, f.payer.ID, f.now); !errors.Is(err, domain.ErrStarsPaidOnly) {
		t.Fatalf("free stars payment = %v, want ErrStarsPaidOnly", err)
	}
	if got := f.balance(t); got != 500 {
		t.Fatalf("balance moved on a refused payment: %d", got)
	}
	if _, err := f.stars.Credit(ctx, f.payer.ID, 50, domain.StarsReasonCryptoPurchase, domain.Peer{}, f.now, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.msgs.PayBotInvoiceLinkForm(ctx, formID, f.payer.ID, f.now); err != nil {
		t.Fatalf("bought stars payment: %v", err)
	}
	// A form past its lifetime cannot be paid; another user's form neither.
	stale := f.form(t, 4)
	if _, _, err := f.msgs.PayBotInvoiceLinkForm(ctx, stale, f.payer.ID, f.now+domain.StarsPaymentFormTTL+1); !errors.Is(err, domain.ErrStarsPaymentFormExpired) {
		t.Fatalf("expired form = %v", err)
	}
	if _, _, err := f.msgs.PayBotInvoiceLinkForm(ctx, stale, f.bot.ID, f.now); !errors.Is(err, domain.ErrStarsPaymentFormInvalid) {
		t.Fatalf("foreign form = %v", err)
	}
}
