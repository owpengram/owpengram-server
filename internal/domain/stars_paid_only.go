package domain

import "errors"

// Premium and @PremiumBot collectible usernames can be restricted to Stars
// bought for real money (TELESRV_STARS_PAID_ONLY_PREMIUM_AND_USERNAMES). The
// free Stars every account was once handed (the starting grant and the
// monthly /claim) and Stars earned from other users stay spendable on
// everything else, but not on these two.
//
// The budget is the sum of the account's purchased-Stars credits minus what it
// already spent, net of refunds, on Premium and on invoices of the merchant bot
// (@PremiumBot sells the usernames). No separate "paid balance" is kept: the
// ledger already holds every row needed, and the check runs under the buyer's
// stars_balances row lock, so two concurrent purchases cannot both pass.

// ErrStarsPaidOnly rejects a purchase that the account's purchased Stars do
// not cover, even though its total balance might.
var ErrStarsPaidOnly = errors.New("stars: purchase needs bought stars")

// StarsPaidReasons are the ledger credits that come from real money.
var StarsPaidReasons = []StarsTransactionReason{StarsReasonCryptoPurchase, StarsReasonDonationDeposit}

// StarsPaidOnlySpend reports whether a ledger row counts against the purchased
// Stars budget: a Premium purchase or refund, or a merchant-bot invoice charge
// or refund.
func StarsPaidOnlySpend(reason StarsTransactionReason, peer Peer, merchantBotID int64) bool {
	switch reason {
	case StarsReasonPremium:
		return true
	case StarsReasonBotInvoice, StarsReasonBotRefund:
		return peer.Type == PeerTypeUser && peer.ID == merchantBotID
	}
	return false
}

// StarsPaidAvailable computes the purchased Stars budget from a ledger.
func StarsPaidAvailable(txns []StarsTransaction, merchantBotID int64) int64 {
	var total int64
	for _, t := range txns {
		paid := false
		for _, r := range StarsPaidReasons {
			if t.Reason == r && t.Amount > 0 {
				paid = true
				break
			}
		}
		if paid || StarsPaidOnlySpend(t.Reason, t.Peer, merchantBotID) {
			total += t.Amount
		}
	}
	if total < 0 {
		return 0
	}
	return total
}
