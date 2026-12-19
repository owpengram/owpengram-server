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

// wave3-money phase 2: Stars subscriptions, renewals and paid channel invites.

func (f *linkFixture) forceDue(t *testing.T, subID int64, until int) {
	t.Helper()
	if _, err := testPool(t).Exec(context.Background(), `UPDATE stars_subscriptions SET until_date=$2 WHERE id=$1`, subID, until); err != nil {
		t.Fatal(err)
	}
}

func TestBotStarsSubscriptionLifecyclePostgres(t *testing.T) {
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	f := newLinkFixture(t, 40, domain.StarsSubscriptionPeriod)
	if _, _, err := f.stars.EnsureGrant(ctx, f.payer.ID, 100, 1700000000); err != nil {
		t.Fatal(err)
	}
	_, first, err := f.msgs.PayBotInvoiceLinkForm(ctx, f.form(t, 10), f.payer.ID, f.now)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	if !first.RecurringInit || first.SubscriptionUntil != f.now+domain.StarsSubscriptionPeriod || first.SubscriptionID == 0 {
		t.Fatalf("first charge = %+v", first)
	}
	sub, ok, err := f.msgs.LiveStarsSubscription(ctx, f.payer.ID, domain.Peer{Type: domain.PeerTypeUser, ID: f.bot.ID}, f.link.ID, "")
	if err != nil || !ok || sub.ID != first.SubscriptionID || sub.Periods != 1 || !sub.Active(f.now) {
		t.Fatalf("live subscription = %+v %v %v", sub, ok, err)
	}
	// A second subscription on the same link while the first runs is refused.
	if _, _, err := f.msgs.PayBotInvoiceLinkForm(ctx, f.form(t, 11), f.payer.ID, f.now); !errors.Is(err, domain.ErrStarsSubscriptionActive) {
		t.Fatalf("second subscription = %v", err)
	}
	if got := f.balance(t); got != 60 {
		t.Fatalf("balance = %d, want 60", got)
	}

	// Not due yet: nothing happens.
	if res, err := f.msgs.RenewStarsSubscription(ctx, sub.ID, f.now); err != nil || res.Outcome != domain.StarsRenewalNotDue {
		t.Fatalf("early renewal = %+v %v", res, err)
	}
	// Due: two concurrent renewals charge the period once.
	due := f.now + 10
	f.forceDue(t, sub.ID, due-1)
	var wg sync.WaitGroup
	results := make([]domain.StarsRenewalResult, 3)
	errs := make([]error, 3)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.msgs.RenewStarsSubscription(ctx, sub.ID, due)
		}(i)
	}
	wg.Wait()
	renewed := 0
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("renewal %d: %v", i, errs[i])
		}
		if results[i].Outcome == domain.StarsRenewalRenewed {
			renewed++
			if c := results[i].Charge; !c.RecurringUsed || c.ChargeID != domain.StarsSubscriptionChargeID(sub.ID, 2) {
				t.Fatalf("renewal charge = %+v", c)
			}
		}
	}
	if renewed != 1 {
		t.Fatalf("renewed %d times, want 1", renewed)
	}
	if got := f.balance(t); got != 20 {
		t.Fatalf("balance after renewal = %d, want 20", got)
	}
	sub, _, _ = f.msgs.StarsSubscriptionByID(ctx, sub.ID)
	if sub.Periods != 2 || sub.UntilDate != due-1+domain.StarsSubscriptionPeriod {
		t.Fatalf("renewed subscription = %+v", sub)
	}
	var updates int
	if err := testPool(t).QueryRow(ctx, `SELECT count(*) FROM bot_api_updates WHERE bot_user_id=$1`, f.bot.ID).Scan(&updates); err != nil || updates != 2 {
		t.Fatalf("bot updates = %d %v, want 2 (first period and renewal)", updates, err)
	}
	if st, _ := f.life.BotStarsWalletStatus(ctx, f.bot.ID, due); st.Balance != 80 || st.Pending != 80 {
		t.Fatalf("bot wallet = %+v", st)
	}
	txns, err := f.msgs.StarsSubscriptionTransactions(ctx, f.payer.ID, sub.ID, 10)
	if err != nil || len(txns) != 2 {
		t.Fatalf("subscription history = %d %v", len(txns), err)
	}

	// The bot cancels through any charge id; the user cannot re-enable it.
	if _, err := f.msgs.SetStarsSubscriptionCanceledByBot(ctx, f.bot.ID, f.payer.ID, first.ChargeID, true, due); err != nil {
		t.Fatalf("bot cancel: %v", err)
	}
	if _, err := f.msgs.SetStarsSubscriptionCanceledByUser(ctx, f.payer.ID, sub.ID, false, due); !errors.Is(err, domain.ErrStarsSubscriptionBotCanceled) {
		t.Fatalf("user re-enable after bot cancel = %v", err)
	}
	if _, err := f.msgs.SetStarsSubscriptionCanceledByBot(ctx, f.payer.ID, f.payer.ID, first.ChargeID, true, due); !errors.Is(err, domain.ErrStarsSubscriptionNotFound) {
		t.Fatalf("foreign bot cancel = %v", err)
	}
	// A cancelled subscription ends at the end of its period without a charge.
	end := sub.UntilDate + 1
	res, err := f.msgs.RenewStarsSubscription(ctx, sub.ID, end)
	if err != nil || res.Outcome != domain.StarsRenewalEnded || res.Subscription.MissingBalance {
		t.Fatalf("cancelled renewal = %+v %v", res, err)
	}
	if got := f.balance(t); got != 20 {
		t.Fatalf("balance moved on a cancelled renewal: %d", got)
	}
	// After it ended the user can subscribe again.
	if _, err := f.stars.Credit(ctx, f.payer.ID, 40, domain.StarsReasonCryptoPurchase, domain.Peer{}, end, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.msgs.PayBotInvoiceLinkForm(ctx, f.formAt(t, end), f.payer.ID, end); err != nil {
		t.Fatalf("resubscribe: %v", err)
	}
}

func TestBotStarsSubscriptionInsufficientPostgres(t *testing.T) {
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	f := newLinkFixture(t, 70, domain.StarsSubscriptionPeriod)
	if _, _, err := f.stars.EnsureGrant(ctx, f.payer.ID, 100, 1700000000); err != nil {
		t.Fatal(err)
	}
	_, first, err := f.msgs.PayBotInvoiceLinkForm(ctx, f.form(t, 20), f.payer.ID, f.now)
	if err != nil {
		t.Fatal(err)
	}
	due := f.now + 5
	f.forceDue(t, first.SubscriptionID, due-1)
	res, err := f.msgs.RenewStarsSubscription(ctx, first.SubscriptionID, due)
	if err != nil || res.Outcome != domain.StarsRenewalEnded || !res.Subscription.MissingBalance {
		t.Fatalf("renewal without funds = %+v %v", res, err)
	}
	if got := f.balance(t); got != 30 {
		t.Fatalf("balance = %d, want 30 untouched", got)
	}
	// Ending is idempotent.
	if res, err := f.msgs.RenewStarsSubscription(ctx, first.SubscriptionID, due); err != nil || res.Outcome != domain.StarsRenewalNotDue {
		t.Fatalf("second pass = %+v %v", res, err)
	}
	if missing, err := f.msgs.StarsSubscriptionsMissingBalance(ctx, f.payer.ID, due); err != nil || missing != 0 {
		t.Fatalf("missing after end = %d %v", missing, err)
	}
	list, err := f.msgs.ListStarsSubscriptions(ctx, f.payer.ID, 0, 10, false, due)
	if err != nil || len(list) != 1 || !list[0].MissingBalance {
		t.Fatalf("list = %+v %v", list, err)
	}
}

func TestChannelStarsSubscriptionPostgres(t *testing.T) {
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{PaidOnlyBotPayments: true, EarningsHoldDays: 21})
	pool := testPool(t)
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	msgs := NewMessageStore(pool)
	stars := NewStarsStore(pool)
	life := NewStarGiftLifecycleStore(pool, msgs, 1_000_000)
	payer := createTestUser(t, ctx, users, "+1898"+suffix+"01", "SubPayer", "")
	channelID := 910000000 + time.Now().UnixNano()%100000000
	now := int(time.Now().Unix())
	hash := "paid" + suffix
	if err := msgs.SetChannelInvitePricing(ctx, domain.ChannelInvitePricing{ChannelID: channelID, Hash: hash, Period: domain.StarsSubscriptionPeriod, Amount: 25}, now); err != nil {
		t.Fatal(err)
	}
	if p, ok, err := msgs.ChannelInvitePricing(ctx, hash); err != nil || !ok || p.Amount != 25 || p.ChannelID != channelID {
		t.Fatalf("pricing = %+v %v %v", p, ok, err)
	}
	newForm := func(n int64) int64 {
		id := rand.Int63n(1<<62) + n
		if err := msgs.CreateStarsPaymentForm(ctx, domain.StarsPaymentForm{FormID: id, UserID: payer.ID, Kind: domain.StarsFormChatInvite,
			ChannelID: channelID, InviteHash: hash, Amount: 25, Period: domain.StarsSubscriptionPeriod, Date: now}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// Granted (free) Stars do not pay a channel subscription under the rule.
	if _, _, err := stars.EnsureGrant(ctx, payer.ID, 500, 1700000000); err != nil {
		t.Fatal(err)
	}
	form := newForm(30)
	if _, _, _, err := msgs.PayChannelSubscriptionForm(ctx, form, payer.ID, now); !errors.Is(err, domain.ErrStarsPaidOnly) {
		t.Fatalf("free stars = %v", err)
	}
	if _, err := stars.Credit(ctx, payer.ID, 40, domain.StarsReasonCryptoPurchase, domain.Peer{}, now, "", ""); err != nil {
		t.Fatal(err)
	}
	charge, sub, replayed, err := msgs.PayChannelSubscriptionForm(ctx, form, payer.ID, now)
	if err != nil || replayed || sub.Peer.ID != channelID || charge.Payee.Type != domain.PeerTypeChannel || !charge.RecurringInit {
		t.Fatalf("pay = %+v %+v %v %v", charge, sub, replayed, err)
	}
	if again, _, replayed, err := msgs.PayChannelSubscriptionForm(ctx, form, payer.ID, now); err != nil || !replayed || again.ChargeID != charge.ChargeID {
		t.Fatalf("replay = %+v %v %v", again, replayed, err)
	}
	if st, _ := life.ChannelStarsWalletStatus(ctx, channelID, now); st.Balance != 25 || st.Pending != 25 {
		t.Fatalf("channel wallet = %+v", st)
	}
	if active, ok, _ := msgs.ActiveChannelStarsSubscription(ctx, payer.ID, channelID, now); !ok || active.ID != sub.ID {
		t.Fatalf("active = %+v %v", active, ok)
	}
	// Renewal: 15 purchased Stars left, price 25 -> ends for funds.
	due := now + 5
	if _, err := pool.Exec(ctx, `UPDATE stars_subscriptions SET until_date=$2 WHERE id=$1`, sub.ID, due-1); err != nil {
		t.Fatal(err)
	}
	res, err := msgs.RenewStarsSubscription(ctx, sub.ID, due)
	if err != nil || res.Outcome != domain.StarsRenewalEnded || !res.Subscription.MissingBalance {
		t.Fatalf("renewal = %+v %v", res, err)
	}
	if p, _, _ := msgs.ChannelInvitePricing(ctx, hash); p.Expired != 1 {
		t.Fatalf("expired count = %d", p.Expired)
	}
	// A second purchase, then a failed join: the refund is exact.
	if _, err := stars.Credit(ctx, payer.ID, 100, domain.StarsReasonCryptoPurchase, domain.Peer{}, now, "", ""); err != nil {
		t.Fatal(err)
	}
	before, _ := stars.GetBalance(ctx, payer.ID)
	charge2, _, _, err := msgs.PayChannelSubscriptionForm(ctx, newForm(31), payer.ID, due)
	if err != nil {
		t.Fatalf("second purchase: %v", err)
	}
	if err := msgs.RefundChannelStarsCharge(ctx, charge2.ChargeID, due); err != nil {
		t.Fatalf("refund: %v", err)
	}
	if err := msgs.RefundChannelStarsCharge(ctx, charge2.ChargeID, due); err != nil {
		t.Fatalf("repeated refund: %v", err)
	}
	after, _ := stars.GetBalance(ctx, payer.ID)
	if after.Balance != before.Balance {
		t.Fatalf("balance %d -> %d after refund", before.Balance, after.Balance)
	}
	if _, ok, _ := msgs.ActiveChannelStarsSubscription(ctx, payer.ID, channelID, due); ok {
		t.Fatalf("refunded subscription still active")
	}
	if st, _ := life.ChannelStarsWalletStatus(ctx, channelID, due); st.Balance != 25 {
		t.Fatalf("channel wallet after refund = %+v", st)
	}
	// Cleanup drops stale unpaid forms only.
	stale := rand.Int63n(1<<62) + 1
	if err := msgs.CreateStarsPaymentForm(ctx, domain.StarsPaymentForm{FormID: stale, UserID: payer.ID, Kind: domain.StarsFormChatInvite,
		ChannelID: channelID, InviteHash: hash, Amount: 25, Period: domain.StarsSubscriptionPeriod, Date: now - 3*domain.StarsPaymentFormTTL}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE stars_payment_forms SET date=$2 WHERE form_id=$1`, form, now-3*domain.StarsPaymentFormTTL); err != nil {
		t.Fatal(err)
	}
	if _, err := msgs.DeleteUnpaidStarsPaymentForms(ctx, now-2*domain.StarsPaymentFormTTL); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := msgs.StarsPaymentForm(ctx, stale); ok {
		t.Fatalf("stale unpaid form kept")
	}
	if _, ok, _ := msgs.StarsPaymentForm(ctx, form); !ok {
		t.Fatalf("paid form dropped")
	}
}
