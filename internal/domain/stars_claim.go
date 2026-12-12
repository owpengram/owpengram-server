package domain

import "time"

// StarsClaimOutcome is the result of one free monthly Stars claim attempt.
type StarsClaimOutcome string

const (
	// StarsClaimGranted means the claim was credited just now.
	StarsClaimGranted StarsClaimOutcome = "granted"
	// StarsClaimAlreadyClaimed means the cooldown has not passed yet.
	StarsClaimAlreadyClaimed StarsClaimOutcome = "already_claimed"
	// StarsClaimUnavailable covers both "not configured" and the anti-abuse
	// guard withholding the claim. The two are deliberately not told apart:
	// naming the device/IP check would tell a farmer what to change.
	StarsClaimUnavailable StarsClaimOutcome = "unavailable"
)

// StarsClaimResult is what the built-in @premiumbot reports after a claim.
type StarsClaimResult struct {
	Outcome StarsClaimOutcome
	// Amount is the configured monthly claim.
	Amount int64
	// Balance is the balance after the attempt (zero when Unavailable).
	Balance int64
	// NextAt is when the next claim becomes possible (zero when Unavailable).
	NextAt time.Time
}
