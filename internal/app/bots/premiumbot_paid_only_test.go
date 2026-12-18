package bots

import (
	"context"
	"strings"
	"testing"
)

// paidFakeStars adds the purchased-Stars budget to fakeStarsSource.
type paidFakeStars struct {
	*fakeStarsSource
	paid int64
}

func (f *paidFakeStars) PaidStarsAvailable(context.Context, int64) (int64, bool, error) {
	return f.paid, true, nil
}

func TestPremiumUsernamePaidOnlyRefusesFreeStars(t *testing.T) {
	ctx := context.Background()
	f := newUsernameShopFixture(t, WithStarsPaidOnly(true))
	stars := &paidFakeStars{fakeStarsSource: f.stars, paid: 150}
	f.svc.SetStarsSource(stars)

	offer := f.find(f.userID, "freestar")
	if !strings.Contains(offer.Body, "Bought Stars available: 150") || !strings.Contains(offer.Body, "Top up to buy this name") {
		t.Fatalf("offer page does not explain the rule:\n%s", offer.Body)
	}
	_, inv := f.buy(f.userID, offer)
	ans, err := f.pay(f.userID, inv)
	if err != nil {
		t.Fatal(err)
	}
	if ans.OK || !strings.Contains(ans.Error, "only with Stars you bought") {
		t.Fatalf("pre-checkout = %+v, want a paid-only refusal", ans)
	}
	if f.owner("freestar").ID != 0 || f.payments.balance(f.userID) != 5000 {
		t.Fatal("refused purchase charged or minted")
	}

	stars.paid = 200
	ans, err = f.pay(f.userID, inv)
	if err != nil || !ans.OK {
		t.Fatalf("pay with enough bought stars = %+v %v", ans, err)
	}
	f.assertCollectible(f.userID, "freestar")
	_ = ctx
}

func TestPremiumUsernamePaidOnlyOffByDefault(t *testing.T) {
	f := newUsernameShopFixture(t)
	f.svc.SetStarsSource(&paidFakeStars{fakeStarsSource: f.stars, paid: 0})
	offer := f.find(f.userID, "freestar")
	if strings.Contains(offer.Body, "Bought Stars") {
		t.Fatalf("paid-only text shown while the mode is off:\n%s", offer.Body)
	}
	_, inv := f.buy(f.userID, offer)
	if ans, err := f.pay(f.userID, inv); err != nil || !ans.OK {
		t.Fatalf("pay = %+v %v", ans, err)
	}
}

func TestPremiumPaidOnlyBuyPageAndRefusalNotice(t *testing.T) {
	f := newPremiumBotFixture(t, WithStarsPaidOnly(true))
	f.svc.SetStarsSource(&paidFakeStars{fakeStarsSource: f.stars, paid: 120})

	buy := f.svc.premiumBuyPage(context.Background())
	if !strings.Contains(buy.Text, "Premium is paid only with") {
		t.Fatalf("buy page lacks the paid-only warning:\n%s", buy.Text)
	}
	if paid, ok := f.svc.PaidStarsForPremium(context.Background(), f.userID); !ok || paid != 120 {
		t.Fatalf("PaidStarsForPremium = %d %v", paid, ok)
	}
	f.svc.NotifyPaidStarsRequired(context.Background(), f.userID, 500)
	msgs := f.botMessages(t)
	if len(msgs) == 0 {
		t.Fatal("no refusal notice in the @PremiumBot chat")
	}
	last := msgs[len(msgs)-1]
	if !strings.Contains(last.Body, "Premium wasn't bought") || !strings.Contains(last.Body, "You have 120 bought") {
		t.Fatalf("notice = %q", last.Body)
	}

	off := newPremiumBotFixture(t)
	if strings.Contains(off.svc.premiumBuyPage(context.Background()).Text, "paid only") {
		t.Fatal("paid-only warning shown while the mode is off")
	}
	if _, ok := off.svc.PaidStarsForPremium(context.Background(), off.userID); ok {
		t.Fatal("PaidStarsForPremium reported a budget while the mode is off")
	}
}
