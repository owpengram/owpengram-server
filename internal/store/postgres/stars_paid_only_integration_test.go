package postgres

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

func TestPremiumPaidStarsOnlyPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	stars := NewStarsStore(pool)
	premiumStore := NewPremiumStore(pool)
	premiumStore.SetPaidStarsOnly(true)
	users := NewUserStore(pool)
	suffix := randomSuffix(t)

	buyer, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "+1667" + suffix + "01", FirstName: "PaidOnlyBuyer"})
	if err != nil {
		t.Fatalf("create buyer: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM premium_entitlements WHERE user_id=$1", buyer.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM premium_payment_intents WHERE buyer_user_id=$1", buyer.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM stars_transactions WHERE user_id=$1", buyer.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM stars_balances WHERE user_id=$1", buyer.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id=$1", buyer.ID)
	})
	if _, _, err := stars.EnsureGrant(ctx, buyer.ID, 5000, 1700000000); err != nil {
		t.Fatalf("grant: %v", err)
	}
	plan, found, err := premiumStore.Plan(ctx, 3)
	if err != nil || !found {
		t.Fatalf("plan: found=%v err=%v", found, err)
	}
	buy := func(at int) error {
		form, err := premiumStore.IssuePremiumPaymentForm(ctx, domain.PremiumPaymentForm{
			BuyerUserID: buyer.ID, Kind: domain.PremiumPurchaseSelf, RecipientUserID: buyer.ID,
			Months: plan.Months, DurationDays: plan.DurationDays, AmountStars: plan.AmountStars,
			PlanVersion: plan.Version, IssuedAt: at, ExpiresAt: at + domain.PremiumPaymentFormTTLSeconds,
		})
		if err != nil {
			t.Fatalf("issue form: %v", err)
		}
		_, err = premiumStore.PurchasePremium(ctx, domain.PremiumPurchaseRequest{
			BuyerUserID: buyer.ID, FormID: form.ID, Kind: domain.PremiumPurchaseSelf,
			RecipientUserID: buyer.ID, Months: plan.Months, PlanVersion: plan.Version, Date: at + 1,
		})
		return err
	}
	// Only free Stars: refused although the balance covers the price.
	if err := buy(1700000010); !errors.Is(err, domain.ErrStarsPaidOnly) {
		t.Fatalf("purchase with free stars = %v, want ErrStarsPaidOnly", err)
	}
	if _, err := stars.Credit(ctx, buyer.ID, plan.AmountStars, domain.StarsReasonCryptoPurchase, domain.Peer{}, 1700000020, "", ""); err != nil {
		t.Fatalf("credit bought stars: %v", err)
	}
	if got, err := stars.PaidStarsAvailable(ctx, buyer.ID); err != nil || got != plan.AmountStars {
		t.Fatalf("PaidStarsAvailable = %d, %v; want %d", got, err, plan.AmountStars)
	}
	if err := buy(1700000030); err != nil {
		t.Fatalf("purchase with bought stars: %v", err)
	}
	if got, err := stars.PaidStarsAvailable(ctx, buyer.ID); err != nil || got != 0 {
		t.Fatalf("PaidStarsAvailable after purchase = %d, %v; want 0", got, err)
	}
}
