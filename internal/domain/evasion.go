package domain

import "errors"

// Ban-evasion protection errors (internal/app/evasion). The RPC layer maps
// them to the error strings official clients already know.
var (
	// ErrLoginAddressBanned: the client's IP is inside a manual IP/subnet ban
	// (PHONE_NUMBER_BANNED).
	ErrLoginAddressBanned = errors.New("login address banned")
	// ErrSignupRateLimited: too many new accounts from this IP or subnet in
	// the last 24 hours (FLOOD_WAIT_X).
	ErrSignupRateLimited = errors.New("signup rate limited")
	// ErrAccountRestricted: the account is in ban-evasion "restricted" mode
	// and may not create channels, groups or bots (USER_RESTRICTED).
	ErrAccountRestricted = errors.New("account restricted")
	// ErrPeerFlood: a restricted account writing to a non-contact or adding
	// people, or any account over the daily force-add limit (PEER_FLOOD).
	ErrPeerFlood = errors.New("peer flood")
)
