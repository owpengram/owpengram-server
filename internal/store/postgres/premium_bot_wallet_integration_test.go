package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// TestPremiumGiftFromBotWalletPostgres pins Bot API giftPremiumSubscription's
// money path: a bot buyer pays from bot_stars_balances (never the personal
// ledger), a retry with the same idempotency key reuses the form and replays
// without a second debit, an underfunded wallet is refused, and a refund goes
// back into the wallet.
func TestPremiumGiftFromBotWalletPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	premiumStore := NewPremiumStore(pool)
	users := NewUserStore(pool)
	suffix := randomSuffix(t)

	bot, err := users.Create(ctx, domain.User{AccessHash: 11, FirstName: "PremiumGiftBot",
		Username: "premium_gift_" + suffix + "_bot", Bot: true, BotInfoVersion: 1})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	// UserStore.Create does not persist is_bot (CreateBotAccount does); mark it.
	if _, err := pool.Exec(ctx, `UPDATE users SET is_bot=true WHERE id=$1`, bot.ID); err != nil {
		t.Fatalf("mark bot: %v", err)
	}
	friend, err := users.Create(ctx, domain.User{AccessHash: 12, Phone: "+1667" + suffix + "02", FirstName: "PremiumGiftFriend"})
	if err != nil {
		t.Fatalf("create friend: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM premium_entitlements WHERE user_id=$1", friend.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM premium_payment_intents WHERE buyer_user_id=$1", bot.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM bot_stars_transactions WHERE bot_user_id=$1", bot.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM bot_stars_balances WHERE bot_user_id=$1", bot.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id IN ($1,$2)", bot.ID, friend.ID)
	})

	plan, found, err := premiumStore.Plan(ctx, 3)
	if err != nil || !found {
		t.Fatalf("load seeded 3-month plan: found=%v err=%v", found, err)
	}
	issue := func(key string, issuedAt int) (domain.PremiumPaymentForm, error) {
		return premiumStore.IssuePremiumPaymentForm(ctx, domain.PremiumPaymentForm{
			IdempotencyKey: key, BuyerUserID: bot.ID, Kind: domain.PremiumPurchaseGift, RecipientUserID: friend.ID,
			Months: plan.Months, DurationDays: plan.DurationDays, AmountStars: plan.AmountStars,
			PlanVersion: plan.Version, IssuedAt: issuedAt, ExpiresAt: issuedAt + domain.PremiumPaymentFormTTLSeconds,
		})
	}
	purchase := func(form domain.PremiumPaymentForm, date int) (domain.PremiumPurchaseResult, error) {
		return premiumStore.PurchasePremium(ctx, domain.PremiumPurchaseRequest{
			BuyerUserID: bot.ID, FormID: form.ID, Kind: domain.PremiumPurchaseGift,
			RecipientUserID: friend.ID, Months: plan.Months, PlanVersion: plan.Version, Date: date,
		})
	}
	walletBalance := func() int64 {
		var balance int64
		err := pool.QueryRow(ctx, `SELECT balance FROM bot_stars_balances WHERE bot_user_id=$1`, bot.ID).Scan(&balance)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0
		}
		if err != nil {
			t.Fatalf("wallet balance: %v", err)
		}
		return balance
	}

	// An empty wallet is refused without touching anything.
	emptyForm, err := issue("botapi-premium:empty-"+suffix, 1700000001)
	if err != nil {
		t.Fatalf("issue empty-wallet form: %v", err)
	}
	if _, err := purchase(emptyForm, 1700000002); !errors.Is(err, domain.ErrStarsInsufficient) {
		t.Fatalf("empty wallet purchase err = %v, want ErrStarsInsufficient", err)
	}

	// Fund the wallet the way invoice settlement does.
	if err := withTx(ctx, pool, "fund bot wallet", func(tx pgx.Tx) error {
		_, err := botStarsUpsertBalance(ctx, tx, bot.ID, plan.AmountStars+50)
		return err
	}); err != nil {
		t.Fatalf("fund wallet: %v", err)
	}

	key := "botapi-premium:" + suffix
	form, err := issue(key, 1700000003)
	if err != nil {
		t.Fatalf("issue form: %v", err)
	}
	result, err := purchase(form, 1700000004)
	if err != nil {
		t.Fatalf("purchase: %v", err)
	}
	if result.User.ID != friend.ID || !result.User.PremiumActiveAt(1700000004) {
		t.Fatalf("recipient not premium after bot gift: %+v", result.User)
	}
	if got := walletBalance(); got != 50 {
		t.Fatalf("wallet after gift = %d, want 50", got)
	}
	var personal int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM stars_transactions WHERE user_id=$1`, bot.ID).Scan(&personal); err != nil || personal != 0 {
		t.Fatalf("bot personal ledger rows = %d err %v, want 0", personal, err)
	}

	// Bot API retry: same key, the form is reused and the purchase replays.
	retryForm, err := issue(key, 1700000005)
	if err != nil {
		t.Fatalf("reissue form: %v", err)
	}
	if retryForm.ID != form.ID {
		t.Fatalf("retry form id = %d, want reused %d", retryForm.ID, form.ID)
	}
	if _, err := purchase(retryForm, 1700000006); err != nil {
		t.Fatalf("replayed purchase: %v", err)
	}
	if got := walletBalance(); got != 50 {
		t.Fatalf("wallet after replay = %d, want 50 (no second debit)", got)
	}

	// The same key for a different purchase is refused.
	if _, err := premiumStore.IssuePremiumPaymentForm(ctx, domain.PremiumPaymentForm{
		IdempotencyKey: key, BuyerUserID: bot.ID, Kind: domain.PremiumPurchaseGift, RecipientUserID: friend.ID,
		Months: plan.Months, DurationDays: plan.DurationDays, AmountStars: plan.AmountStars,
		PlanVersion: plan.Version, IssuedAt: 1700000007, ExpiresAt: 1700000007 + domain.PremiumPaymentFormTTLSeconds,
		Message: domain.PremiumGiftMessage{Text: "different"},
	}); !errors.Is(err, domain.ErrPremiumFormInvalid) {
		t.Fatalf("conflicting key err = %v, want ErrPremiumFormInvalid", err)
	}

	// A refund returns the Stars to the wallet, not to a personal row.
	if _, err := premiumStore.RefundPremiumPayment(ctx, domain.PremiumRefundRequest{
		PaymentIntentID: result.Entitlement.PaymentIntentID, Date: 1700000008, Reason: "test",
	}); err != nil {
		t.Fatalf("refund: %v", err)
	}
	if got := walletBalance(); got != plan.AmountStars+50 {
		t.Fatalf("wallet after refund = %d, want %d", got, plan.AmountStars+50)
	}
	var personalBalances int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM stars_balances WHERE user_id=$1`, bot.ID).Scan(&personalBalances); err != nil || personalBalances != 0 {
		t.Fatalf("bot personal balance rows = %d err %v, want 0", personalBalances, err)
	}
}
