package users

import (
	"context"

	"telesrv/internal/domain"
)

// resolveIdentityEmail looks a person up by the identity of a server whose
// phones are stand-ins: an encoded email (domain.EncodeEmailPhone) is decoded
// and matched against users.signup_email case-insensitively. Anything else
// (a real or stand-in phone) is reported as not found.
func (s *Service) resolveIdentityEmail(ctx context.Context, phone string) (domain.User, bool, error) {
	if s == nil || s.users == nil || !domain.CurrentIdentityMethod().Kind.UsesEmail() || !domain.IsEmailSignupPhone(phone) {
		return domain.User{}, false, nil
	}
	email, ok := domain.DecodeEmailPhone(phone)
	if !ok {
		return domain.User{}, false, nil
	}
	email = domain.NormalizeEmailForPhone(email)
	if email == "" {
		return domain.User{}, false, nil
	}
	return s.users.ByEmail(ctx, email)
}
