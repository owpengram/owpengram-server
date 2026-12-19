package domain

import "errors"

// Bot API wave 3 "money": the shared base every paid bot/channel feature
// (invoice links, Stars subscriptions, later paid media and affiliate
// programs) builds on.
//
// Earnings hold. Whatever a bot or a channel earns from a user is credited to
// its wallet at once, but the ledger row carries hold_until: until then it is
// "pending". The wallet balance therefore splits into
//
//	pending   = min(balance, sum of un-refunded earnings still on hold)
//	available = balance - pending
//
// A spend (a gift, Premium) needs available >= amount. A refund needs only
// balance >= amount ("either part", as in Telegram) and releases the hold of
// the payment it reverses. The clamp keeps the split exact even when a refund
// of an already released payment is covered by pending Stars: the pending
// figure shrinks with the balance and nothing is double counted when the
// remaining holds expire.

// StarsReasonSubscription is a Stars subscription payment (first period or a
// renewal) to a bot or a channel. The counterparty peer tells which.
const StarsReasonSubscription StarsTransactionReason = "subscription"

// StarsReasonChannelSubscription is the channel wallet side of a channel
// subscription payment.
const StarsReasonChannelSubscription StarsTransactionReason = "channel_subscription"

// StarsReasonBotSubscription is the bot wallet side of a bot subscription
// payment (an invoice link with subscription_period).
const StarsReasonBotSubscription StarsTransactionReason = "bot_subscription"

// StarsUserPaymentReasons are the user-ledger rows that are payments to a bot
// or a channel (or refunds of them). With TELESRV_STARS_PAID_ONLY_BOT_PAYMENTS
// on they draw from, and give back to, the purchased-Stars budget.
//
// Extension point: phase 3 (paid media) and phase 7 (affiliate) add their
// user-side reasons here so the purchased-only budget keeps counting them.
var StarsUserPaymentReasons = []StarsTransactionReason{
	StarsReasonBotInvoice, StarsReasonBotRefund, StarsReasonSubscription, StarsReasonPaidMedia,
	StarsReasonBusinessTransfer, // wave4-business
	StarsReasonSuggestedPost,    // suggested-money: escrow and its refund
}

// IsStarsUserPaymentReason reports whether reason is in StarsUserPaymentReasons.
func IsStarsUserPaymentReason(reason StarsTransactionReason) bool {
	for _, r := range StarsUserPaymentReasons {
		if r == reason {
			return true
		}
	}
	return false
}

// StarsWalletStatus is a bot's or a channel's wallet split into the part that
// can be spent now and the part still on hold.
type StarsWalletStatus struct {
	Balance        int64 // available + pending
	Available      int64
	Pending        int64
	OverallRevenue int64 // lifetime earnings, never lowered by spends
	// NextReleaseAt is the earliest hold_until still in the future, 0 when
	// nothing is pending.
	NextReleaseAt int
}

// SplitStarsWallet applies the clamp described above.
func SplitStarsWallet(balance, heldEarnings int64) (available, pending int64) {
	if balance < 0 {
		balance = 0
	}
	if heldEarnings < 0 {
		heldEarnings = 0
	}
	pending = heldEarnings
	if pending > balance {
		pending = balance
	}
	return balance - pending, pending
}

// StarsMoneyPolicy is the operator configuration of the money base.
type StarsMoneyPolicy struct {
	// PaidOnlyBotPayments mirrors TELESRV_STARS_PAID_ONLY_BOT_PAYMENTS.
	PaidOnlyBotPayments bool
	// EarningsHoldDays mirrors TELESRV_STARS_EARNINGS_HOLD_DAYS.
	EarningsHoldDays int
}

// HoldUntil is when an earning credited at date becomes available. Zero hold
// days return 0: the row is available at once.
func (p StarsMoneyPolicy) HoldUntil(date int) int {
	if p.EarningsHoldDays <= 0 || date <= 0 {
		return 0
	}
	return date + p.EarningsHoldDays*86400
}

// StarsPaidOnlyError carries what the purchased-only refusal needs to explain
// itself to the payer. It wraps ErrStarsPaidOnly, so errors.Is keeps working.
type StarsPaidOnlyError struct {
	Price     int64
	Purchased int64
	// Balance is the payer's whole balance (bought and free Stars). When it
	// covers Price, the refusal is only about the purchased-only rule and
	// must not read as BALANCE_TOO_LOW: clients that see a balance large
	// enough would retry that error forever.
	Balance int64
}

// Covered reports whether the whole balance covers the price, i.e. only the
// purchased-only rule refused the payment.
func (e *StarsPaidOnlyError) Covered() bool { return e != nil && e.Balance >= e.Price }

func (e *StarsPaidOnlyError) Error() string { return ErrStarsPaidOnly.Error() }
func (e *StarsPaidOnlyError) Unwrap() error { return ErrStarsPaidOnly }

// Money-base failures.
var (
	// ErrStarsWalletNotAllowed: the viewer may not see or use this wallet.
	ErrStarsWalletNotAllowed = errors.New("stars: wallet not allowed")
	// ErrStarsChargeNotFound: refund/receipt of an unknown charge id.
	ErrStarsChargeNotFound = errors.New("stars: charge not found")
)
