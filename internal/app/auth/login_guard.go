package auth

import (
	"context"
	"errors"

	"telesrv/internal/domain"
	"telesrv/internal/transport"
)

// LoginGuard is the login-history / IP-ban hook (internal/app/evasion.Service):
// it refuses a sign-up or log-in from a network an admin banned, records every
// completed login, and sees each new connection of an existing session.
type LoginGuard interface {
	CheckLogin(ctx context.Context, ip string) error
	ObserveBind(ctx context.Context, a domain.Authorization, userID int64, signup bool)
	ObserveClientInfo(ctx context.Context, authKeyID [8]byte, info domain.AuthKeyClientInfo)
}

// WithLoginGuard wires the login-history / IP-ban hook.
func WithLoginGuard(g LoginGuard) Option {
	return func(s *Service) { s.loginGuard = g }
}

// checkLoginGuard maps the guard's verdict to auth errors: a banned address
// looks like a banned account (PHONE_NUMBER_BANNED). ip may be empty: the
// connection's address from ctx is used then.
func (s *Service) checkLoginGuard(ctx context.Context, ip string) error {
	if s == nil || s.loginGuard == nil {
		return nil
	}
	if ip == "" {
		ip, _ = transport.ClientIPFrom(ctx)
	}
	err := s.loginGuard.CheckLogin(ctx, ip)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrLoginAddressBanned):
		return ErrAccountBanned
	default:
		// The guard's own failure (database down) never blocks a login.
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
