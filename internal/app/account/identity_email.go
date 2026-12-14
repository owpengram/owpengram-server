package account

import (
	"context"
	"strings"

	"telesrv/internal/app/userprojection"
	"telesrv/internal/domain"
)

// signupEmailSetter is the optional store capability (postgres
// PhoneChangeStore) that rewrites users.signup_email of an email-signup
// account in place, keeping its stand-in phone.
type signupEmailSetter interface {
	SetSignupEmail(ctx context.Context, userID int64, email string) (domain.User, bool, error)
}

// ensureSignupEmailAvailable rejects an email that is already another
// account's identity email (users.signup_email), so changing the login email
// of an email-signup account can't collide with another person's identity.
func (s *Service) ensureSignupEmailAvailable(ctx context.Context, userID int64, email string) error {
	if s == nil || !s.emailSignupEnabled || s.users == nil {
		return nil
	}
	existing, found, err := s.users.ByEmail(ctx, domain.NormalizeEmailForPhone(email))
	if err != nil {
		return err
	}
	if found && existing.ID != userID {
		return domain.ErrEmailOccupied
	}
	return nil
}

// syncSignupEmail makes users.signup_email follow a changed login email on
// email servers (EMAIL_IDENTITY_CONTRACT §7): the new address logs in, the
// old one no longer does, and owpengram_account_email follows. Accounts that
// did not sign up by email (no signup_email) are left alone.
func (s *Service) syncSignupEmail(ctx context.Context, userID int64, email string) error {
	if s == nil || !s.emailSignupEnabled || s.users == nil || userID == 0 {
		return nil
	}
	setter, ok := s.phoneChanges.(signupEmailSetter)
	if !ok {
		return nil
	}
	email = domain.NormalizeEmailForPhone(email)
	u, found, err := s.users.ByID(ctx, userID)
	if err != nil || !found {
		return err
	}
	if u.SignupEmail == "" || strings.EqualFold(u.SignupEmail, email) {
		return nil
	}
	if _, _, err := setter.SetSignupEmail(ctx, userID, email); err != nil {
		return err
	}
	if s.userCache != nil {
		_ = s.userCache.Delete(ctx, []int64{userID})
	}
	userprojection.InvalidateSignupEmails(userID)
	return nil
}

// syncLoginEmailAfterRebind keeps account_passwords.login_email equal to the
// identity email after account.changePhone rebinds an email-signup account
// to another address (EMAIL_IDENTITY_CONTRACT §7), so email code delivery and
// password recovery go to the address the account now signs in with.
func (s *Service) syncLoginEmailAfterRebind(ctx context.Context, userID int64, email string) error {
	if s == nil || s.passwords == nil || userID == 0 || email == "" {
		return nil
	}
	current, found, err := s.LoginEmail(ctx, userID)
	if err != nil {
		return err
	}
	if found && strings.EqualFold(current, email) {
		return nil
	}
	return s.SetLoginEmail(ctx, userID, email)
}
