package postgres

import "sync/atomic"

// wave4-misc: TELESRV_STARREF_ENABLED. While affiliate programs are off, a
// payment to a bot pays no commission (starRefSplitForPaymentTx); refunds of
// earlier payments still reverse the commission they paid. Process-wide like
// SetStarsMoneyPolicy: set once at startup.

var starRefDisabled atomic.Bool

// SetStarRefEnabled turns the affiliate commission split on or off (default
// on).
func SetStarRefEnabled(enabled bool) {
	starRefDisabled.Store(!enabled)
}

// StarRefEnabled reports whether payments pay affiliate commissions.
func StarRefEnabled() bool {
	return !starRefDisabled.Load()
}
