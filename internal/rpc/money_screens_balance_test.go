package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"
)

// assertPaymentResultStarsBalance checks that a payments.sendStarsForm result
// carries updateStarsBalance with the payer's new balance (money-screens).
func assertPaymentResultStarsBalance(t *testing.T, res any, want int64) {
	t.Helper()
	result, ok := res.(*tg.PaymentsPaymentResult)
	if !ok {
		t.Fatalf("result = %T, want *tg.PaymentsPaymentResult", res)
	}
	var list []tg.UpdateClass
	switch u := result.Updates.(type) {
	case *tg.Updates:
		list = u.Updates
	case *tg.UpdatesCombined:
		list = u.Updates
	default:
		t.Fatalf("payment result updates = %T", result.Updates)
	}
	for _, update := range list {
		if balance, ok := update.(*tg.UpdateStarsBalance); ok {
			amount, ok := balance.Balance.(*tg.StarsAmount)
			if !ok || amount.Amount != want {
				t.Fatalf("updateStarsBalance = %#v, want %d", balance.Balance, want)
			}
			return
		}
	}
	t.Fatalf("payment result has no updateStarsBalance: %#v", list)
}

func TestWithStarsBalanceUpdateCopiesAndAppends(t *testing.T) {
	r := New(Config{}, Deps{Stars: fixedStarsBalance{}}, zaptest.NewLogger(t), clock.System)
	ctx := context.Background()
	orig := &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateConfig{}}, Users: []tg.UserClass{}, Chats: []tg.ChatClass{}, Date: 5}
	got := r.withStarsBalanceUpdate(ctx, 7, orig)
	assertPaymentResultStarsBalance(t, &tg.PaymentsPaymentResult{Updates: got}, 1234)
	if len(orig.Updates) != 1 {
		t.Fatalf("the original updates were changed: %d entries", len(orig.Updates))
	}
	if u := got.(*tg.Updates); len(u.Updates) != 2 || u.Date != 5 {
		t.Fatalf("result = %#v", u)
	}
	assertPaymentResultStarsBalance(t, &tg.PaymentsPaymentResult{Updates: r.withStarsBalanceUpdate(ctx, 7, nil)}, 1234)

	// No Stars service: the result is left as it is.
	bare := New(Config{}, Deps{}, zaptest.NewLogger(t), clock.System)
	if same := bare.withStarsBalanceUpdate(ctx, 7, orig); same != tg.UpdatesClass(orig) {
		t.Fatalf("without Stars the updates must be unchanged")
	}
}
