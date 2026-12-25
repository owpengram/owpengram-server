package auth

import (
	"context"
	"errors"

	"telesrv/internal/domain"
	"telesrv/internal/transport"
)

// ErrSignupRateLimited: too many new accounts from this IP or subnet in the
// last 24 hours. RPC maps it to FLOOD_WAIT_X.
var ErrSignupRateLimited = errors.New("signup rate limited")

// LoginGuard is the ban-evasion hook (internal/app/evasion.Service): it can
// refuse a sign-up or log-in by address, records every completed login, and
// sees each new connection of an existing session.
type LoginGuard interface {
	CheckLogin(ctx context.Context, ip string, signup bool) error
	ObserveBind(ctx context.Context, a domain.Authorization, userID int64, signup bool)
	ObserveClientInfo(ctx context.Context, authKeyID [8]byte, info domain.AuthKeyClientInfo)
}

// WithLoginGuard wires the ban-evasion hook.
func WithLoginGuard(g LoginGuard) Option {
	return func(s *Service) { s.loginGuard = g }
}

// checkLoginGuard maps the guard's verdict to auth errors: a banned address
// looks like a banned account (PHONE_NUMBER_BANNED), a sign-up over the
// limit gets ErrSignupRateLimited. ip may be empty: the guard then uses the
// connection's address from ctx.
func (s *Service) checkLoginGuard(ctx context.Context, ip string, signup bool) error {
	if s == nil || s.loginGuard == nil {
		return nil
	}
	if ip == "" {
		ip, _ = transport.ClientIPFrom(ctx)
	}
	err := s.loginGuard.CheckLogin(ctx, ip, signup)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrLoginAddressBanned):
		return ErrAccountBanned
	case errors.Is(err, domain.ErrSignupRateLimited):
		return ErrSignupRateLimited
	default:
		// The guard is a protection layer; its own failure never blocks a
		// login.
		return nil
	}
}

func (s *Service) observeBind(ctx context.Context, a domain.Authorization, userID int64, signup bool) {
	if s == nil || s.loginGuard == nil {
		return
	}
	if a.IP == "" {
		a.IP, _ = transport.ClientIPFrom(ctx)
	}
	s.loginGuard.ObserveBind(ctx, a, userID, signup)
}
