package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"
)

// withStarsBalanceUpdate appends updateStarsBalance with the payer's balance
// after a Stars payment to a payments.sendStarsForm result (money-screens):
// desktop otherwise shows the old balance until its 60 s refresh. It reads
// the balance only, moves nothing, and on a read error leaves the updates as
// they are (the payment itself already succeeded).
func (r *Router) withStarsBalanceUpdate(ctx context.Context, userID int64, updates tg.UpdatesClass) tg.UpdatesClass {
	if r == nil || r.deps.Stars == nil || userID <= 0 {
		return updates
	}
	balance, err := r.deps.Stars.GetBalance(ctx, userID)
	if err != nil {
		return updates
	}
	update := &tg.UpdateStarsBalance{Balance: &tg.StarsAmount{Amount: balance.Balance}}
	switch u := updates.(type) {
	case *tg.Updates:
		if u == nil {
			return starsBalanceUpdates(balance.Balance, r.clock.Now().Unix())
		}
		// A copy: the join result may also be on its way to other sessions.
		out := *u
		out.Updates = append(append(make([]tg.UpdateClass, 0, len(u.Updates)+1), u.Updates...), update)
		return &out
	case *tg.UpdatesCombined:
		if u == nil {
			return starsBalanceUpdates(balance.Balance, r.clock.Now().Unix())
		}
		out := *u
		out.Updates = append(append(make([]tg.UpdateClass, 0, len(u.Updates)+1), u.Updates...), update)
		return &out
	case nil:
		return starsBalanceUpdates(balance.Balance, r.clock.Now().Unix())
	default:
		return updates
	}
}
