package rpc

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
)

// wave3-money phase 0: explaining TELESRV_STARS_PAID_ONLY_BOT_PAYMENTS to the
// payer. The stores enforce the rule; here the payment form says how many
// bought Stars the user has, and a refused payment also raises a popup (an
// updateServiceNotification with popup=true, which every official client
// shows as a dialog) next to the BALANCE_TOO_LOW error.

// paidStarsBudgetReader is app/stars.Service's purchased-Stars budget.
type paidStarsBudgetReader interface {
	PaidStarsAvailable(ctx context.Context, userID int64) (int64, bool, error)
}

// botPaymentPaidOnlyNote is the line appended to a bot or channel payment
// form's description while the rule is on; empty otherwise.
func (r *Router) botPaymentPaidOnlyNote(ctx context.Context, userID, price int64) string {
	if !r.cfg.StarsPaidOnlyBotPayments {
		return ""
	}
	src, ok := r.deps.Stars.(paidStarsBudgetReader)
	if !ok {
		return ""
	}
	paid, known, err := src.PaidStarsAvailable(ctx, userID)
	if err != nil || !known {
		return ""
	}
	stars := branding.StarsName()
	if paid < price {
		return fmt.Sprintf("⚠️ Paid only with %s you bought. You have %d of %d: top up first.", stars, paid, price)
	}
	return fmt.Sprintf("Paid only with %s you bought: you have %d.", stars, paid)
}

// withPaidOnlyNote appends the note to a form description.
func withPaidOnlyNote(description, note string) string {
	if note == "" {
		return description
	}
	if description == "" {
		return note
	}
	return description + "\n\n" + note
}

// starsPaidOnlyPopupGap is the least time between two explanation popups for
// one user: a client that retries a refused payment must not stack them.
const starsPaidOnlyPopupGap = 30 * time.Second

var starsPaidOnlyPopupLast sync.Map // user id -> time.Time of the last popup

// starsPaidOnlyPopupDue reports whether userID may get a popup at now, and
// records it when so.
func starsPaidOnlyPopupDue(userID int64, now time.Time) bool {
	if last, ok := starsPaidOnlyPopupLast.Load(userID); ok && now.Sub(last.(time.Time)) < starsPaidOnlyPopupGap {
		return false
	}
	starsPaidOnlyPopupLast.Store(userID, now)
	return true
}

// notifyStarsPaidOnly pushes the explanation popup when err is the
// purchased-only refusal. It never changes the error the caller returns.
func (r *Router) notifyStarsPaidOnly(ctx context.Context, userID int64, err error) {
	// Only for this rule: @PremiumBot explains its own (Premium and
	// usernames) in its chat.
	if !r.cfg.StarsPaidOnlyBotPayments || userID <= 0 || !errors.Is(err, domain.ErrStarsPaidOnly) {
		return
	}
	var detail *domain.StarsPaidOnlyError
	stars := branding.StarsName()
	text := fmt.Sprintf("Payments to bots and channels can be made only with %s you bought. "+
		"Free %s (the sign-up bonus, /claim) and %s received from other people don't count.\n\n"+
		"Top up your balance in Settings > %s and try again.", stars, stars, stars, stars)
	if errors.As(err, &detail) && detail != nil {
		text = fmt.Sprintf("This payment costs %d %s and can be made only with %s you bought. You have %d bought %s.\n\n"+
			"Free %s (the sign-up bonus, /claim) and %s received from other people don't count. "+
			"Top up your balance in Settings > %s and try again.",
			detail.Price, stars, stars, detail.Purchased, stars, stars, stars, stars)
	}
	now := r.clock.Now()
	if !starsPaidOnlyPopupDue(userID, now) {
		return
	}
	update := &tg.UpdateServiceNotification{
		Popup:    true,
		Type:     fmt.Sprintf("stars_paid_only_%d", now.UnixNano()),
		Message:  text,
		Media:    &tg.MessageMediaEmpty{},
		Entities: []tg.MessageEntityClass{},
	}
	update.SetInboxDate(int(now.Unix()))
	pushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	r.pushUserUpdates(pushCtx, userID, &tg.Updates{Updates: []tg.UpdateClass{update}, Date: int(now.Unix())})
}
