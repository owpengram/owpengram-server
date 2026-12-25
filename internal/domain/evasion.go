package domain

import "errors"

// ErrLoginAddressBanned: the client's IP is inside a manual IP/subnet ban
// (internal/app/evasion). The auth layer answers PHONE_NUMBER_BANNED.
var ErrLoginAddressBanned = errors.New("login address banned")
