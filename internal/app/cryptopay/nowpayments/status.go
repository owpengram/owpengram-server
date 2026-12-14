package nowpayments

import "strings"

// Payment statuses (API documentation, "Get payment status"; the sandbox
// collection lists the same nine).
const (
	StatusWaiting       = "waiting"        // waiting for the customer's payment
	StatusConfirming    = "confirming"     // seen on the blockchain
	StatusConfirmed     = "confirmed"      // enough confirmations
	StatusSending       = "sending"        // being sent to the merchant's wallet
	StatusPartiallyPaid = "partially_paid" // the customer sent less than the price
	StatusFinished      = "finished"       // the funds reached the merchant: paid
	StatusFailed        = "failed"
	StatusRefunded      = "refunded"
	StatusExpired       = "expired" // nothing was paid within the payment's time window
)

// Stage is what a payment status means for crediting.
type Stage int

const (
	// StageUnknown: a status this client does not know (treated as "not
	// paid yet"; the payment keeps being polled).
	StageUnknown Stage = iota
	// StageWaiting: nothing received yet.
	StageWaiting
	// StageInProgress: received, not final (confirming, confirmed,
	// sending). Not credited: NOWPayments can still end it as
	// partially_paid or failed.
	StageInProgress
	// StagePartial: less than the price arrived. Never credited
	// automatically; the operator decides (the 1% payment covering is
	// already applied by NOWPayments before it says partially_paid).
	StagePartial
	// StageFinished: paid in full. The only stage that credits Stars.
	StageFinished
	// StageFailed: failed, refunded or expired: final, nothing to credit.
	StageFailed
)

// StageOf maps a payment_status to its Stage.
func StageOf(status string) Stage {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case StatusWaiting:
		return StageWaiting
	case StatusConfirming, StatusConfirmed, StatusSending:
		return StageInProgress
	case StatusPartiallyPaid:
		return StagePartial
	case StatusFinished:
		return StageFinished
	case StatusFailed, StatusRefunded, StatusExpired:
		return StageFailed
	}
	return StageUnknown
}

// Final reports whether the status never changes again (finished, failed,
// refunded, expired). partially_paid is not final: the payment may still
// be topped up (as a repeated deposit) or settled by NOWPayments support.
func Final(status string) bool {
	switch StageOf(status) {
	case StageFinished, StageFailed:
		return true
	}
	return false
}
