package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/app/account"
	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/memory"
)

// On an email-signup server a stranger who only knows the phone number of an
// existing account without a login email (and without 2FA) used to be able to
// bind their own email through the login-email setup flow and sign in as that
// account. Neither SendCode nor a resend of an old setup hash may open that
// flow for an existing account any more.
func TestEmailSetupCannotTakeOverExistingPhoneAccount(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	authz := memory.NewAuthorizationStore()
	codes := memory.NewCodeStore()
	mail := &testMailSender{}
	svc := NewService(users, authz, codes, nil, nil, "12345",
		WithLoginEmail(LoginEmailOptions{Store: &testLoginEmailStore{emails: map[string]string{}}, Sender: mail}),
		WithEmailSignup(true))
	victim, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "15550029999", FirstName: "Victim"})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	acct := account.NewService(memory.NewPasswordStore(),
		account.WithUsers(users),
		account.WithLoginEmailVerification(codes, mail, time.Minute, 3, 6))
	const phone = "+15550029999"

	if _, err := svc.SendCode(ctx, phone); !errors.Is(err, ErrPhoneNumberInvalid) {
		t.Fatalf("SendCode err = %v, want ErrPhoneNumberInvalid", err)
	}

	// A setup hash issued for this account before the fix must not be
	// re-issued by auth.resendCode either.
	const oldHash = "pre-fix-setup-hash"
	if err := codes.Set(ctx, oldHash, store.PhoneCode{
		Version:      store.PhoneCodeVersionCurrent,
		IssuedUserID: victim.ID,
		Phone:        domain.NormalizePhone(phone),
		Channel:      codeChannelEmailSetupRequired,
		MaxAttempts:  3,
	}, time.Minute); err != nil {
		t.Fatalf("seed old setup hash: %v", err)
	}
	if _, err := svc.ResendCode(ctx, phone, oldHash); err == nil {
		t.Fatalf("ResendCode re-issued a setup hash for an existing account")
	}
	if _, _, err := acct.SendLoginEmailCode(ctx, 0, phone, oldHash, "attacker@example.test", true); err == nil {
		if _, err := acct.VerifyLoginEmail(ctx, 0, phone, oldHash, mail.code, true); err == nil {
			if u, _, needSignUp, err := svc.SignInWithEmail(ctx, domain.Authorization{AuthKeyID: [8]byte{1}}, phone, oldHash, mail.code); err == nil && !needSignUp && u.ID == victim.ID {
				t.Fatalf("signed in as existing account %d with the attacker's email", victim.ID)
			}
		}
	}
}
