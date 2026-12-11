package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	accountapp "telesrv/internal/app/account"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func TestEmailSignupSendCodeRoutesFreshSignupToEmail(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	authz := memory.NewAuthorizationStore()
	sender := &testMailSender{}
	svc := NewService(users, authz, memory.NewCodeStore(), nil, nil, "12345",
		WithLoginEmail(LoginEmailOptions{Sender: sender}),
		WithEmailSignup(true))

	phone, ok := domain.EncodeEmailPhone("newuser@owpengram.local")
	if !ok {
		t.Fatalf("EncodeEmailPhone: ok=false")
	}

	hash, err := svc.SendCode(ctx, phone)
	if err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	if sender.to != "newuser@owpengram.local" {
		t.Fatalf("sender.to = %q, want newuser@owpengram.local", sender.to)
	}
	delivery, found, err := svc.CodeDelivery(ctx, hash)
	if err != nil || !found {
		t.Fatalf("CodeDelivery found=%v err=%v", found, err)
	}
	if delivery.Kind != domain.AuthCodeDeliveryEmail {
		t.Fatalf("delivery.Kind = %v, want AuthCodeDeliveryEmail", delivery.Kind)
	}

	// The email-signup path must reuse the stock auth.signIn/SignInWithEmail
	// flow unchanged: a fresh (never-registered) 888 phone reports needSignUp.
	_, _, needSignUp, err := svc.SignInWithEmail(ctx, domain.Authorization{}, phone, hash, sender.code)
	if err != nil {
		t.Fatalf("SignInWithEmail: %v", err)
	}
	if !needSignUp {
		t.Fatalf("needSignUp = false, want true for a brand-new email-signup account")
	}

	// SignUp itself is called exactly like the plain-phone path (same phone
	// argument, no email-specific parameter anywhere), but the account it
	// creates gets a short, normal-looking "888" display number instead of
	// storing the long email-encoded wire value as its permanent phone; the
	// email->user association lives in SignupEmail instead.
	created, _, err := svc.SignUp(ctx, domain.Authorization{}, phone, hash, "New", "User")
	if err != nil {
		t.Fatalf("SignUp: %v", err)
	}
	if created.Phone == phone || !domain.ValidPhone(created.Phone) || domain.IsEmailSignupPhone(created.Phone) {
		t.Fatalf("created.Phone = %q, want a short all-digit 888 display number distinct from the wire value %q", created.Phone, phone)
	}
	if created.SignupEmail != "newuser@owpengram.local" {
		t.Fatalf("created.SignupEmail = %q, want newuser@owpengram.local", created.SignupEmail)
	}
}

// Regression test: TELESRV_LOGIN_EMAIL_REQUIRE_SETUP=true (a real deployment
// combo, not just EMAIL_SIGNUP_ENABLE alone) used to permanently reject
// SignUp for every email-signup account with ErrCodeInvalid, because SignUp's
// "must have a verified/pending login email" gate only recognized the legacy
// VerifiedEmail/PendingEmail fields, which the email-signup path never sets.
func TestEmailSignupSignUpSucceedsWithLoginEmailRequireSetupAlsoOn(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	authz := memory.NewAuthorizationStore()
	sender := &testMailSender{}
	svc := NewService(users, authz, memory.NewCodeStore(), nil, nil, "12345",
		WithLoginEmail(LoginEmailOptions{Sender: sender, RequireSetup: true, Enabled: true}),
		WithEmailSignup(true))

	phone, ok := domain.EncodeEmailPhone("requiresetup@owpengram.local")
	if !ok {
		t.Fatalf("EncodeEmailPhone: ok=false")
	}

	hash, err := svc.SendCode(ctx, phone)
	if err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	if _, _, needSignUp, err := svc.SignInWithEmail(ctx, domain.Authorization{}, phone, hash, sender.code); err != nil || !needSignUp {
		t.Fatalf("SignInWithEmail: needSignUp=%v err=%v", needSignUp, err)
	}
	created, _, err := svc.SignUp(ctx, domain.Authorization{}, phone, hash, "Needs", "Setup")
	if err != nil {
		t.Fatalf("SignUp: %v (this is the loop bug if it fails with ErrCodeInvalid)", err)
	}
	if created.Phone == phone || !domain.ValidPhone(created.Phone) || domain.IsEmailSignupPhone(created.Phone) {
		t.Fatalf("created.Phone = %q, want a short all-digit 888 display number distinct from the wire value %q", created.Phone, phone)
	}
	if created.SignupEmail != "requiresetup@owpengram.local" {
		t.Fatalf("created.SignupEmail = %q, want requiresetup@owpengram.local", created.SignupEmail)
	}
}

func TestEmailSignupSendCodeIgnoredWhenPhoneIsNotEncoded(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	authz := memory.NewAuthorizationStore()
	sender := &testMailSender{}
	svc := NewService(users, authz, memory.NewCodeStore(), nil, nil, "12345",
		WithLoginEmail(LoginEmailOptions{Sender: sender}),
		WithLoginCodeDelivery(&captureLoginCodeDelivery{result: domain.LoginCodeDeliveryResult{Created: true}}),
		WithEmailSignup(true))
	// Only phone numbers that already own an account may sign in by phone.
	if _, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "15550019999", FirstName: "Existing"}); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	// No login-email store and no SMS gateway: the only code left would be the
	// fixed dev code, which proves nothing about the phone -- refuse.
	if _, err := svc.SendCode(ctx, "+15550019999"); !errors.Is(err, ErrPhoneNumberInvalid) {
		t.Fatalf("SendCode without SMS gateway err = %v, want ErrPhoneNumberInvalid", err)
	}
	if sender.to != "" {
		t.Fatalf("sender.to = %q, want empty", sender.to)
	}

	// With a real SMS gateway the existing account gets a random SMS code.
	sms := &testMailSender{}
	withSMS := NewService(users, authz, memory.NewCodeStore(), nil, nil, "12345",
		WithLoginEmail(LoginEmailOptions{Sender: sender}),
		WithLoginCodeDelivery(&captureLoginCodeDelivery{result: domain.LoginCodeDeliveryResult{Created: true}}),
		WithPhoneCodeDelivery(sms, 5),
		WithEmailSignup(true))
	hash, err := withSMS.SendCode(ctx, "+15550019999")
	if err != nil {
		t.Fatalf("SendCode with SMS gateway: %v", err)
	}
	delivery, found, err := withSMS.CodeDelivery(ctx, hash)
	if err != nil || !found {
		t.Fatalf("CodeDelivery found=%v err=%v", found, err)
	}
	if delivery.Kind == domain.AuthCodeDeliveryEmail || delivery.Kind == domain.AuthCodeDeliveryEmailSetupRequired {
		t.Fatalf("delivery.Kind = %v, want a phone code", delivery.Kind)
	}
	if sms.code == "" || sms.code == "12345" {
		t.Fatalf("SMS code = %q, want a random code sent through the gateway", sms.code)
	}
}

// This server has no real SMS delivery, so a real phone number is only
// reachable via the client's explicit "log in by phone number" fallback
// (see EmailSignupWidget). That account must get a login email bound
// immediately: EmailSignupEnable alone must force the setup-required gate
// even though neither LOGIN_EMAIL_ENABLE nor LOGIN_EMAIL_REQUIRE_SETUP is on.
func TestEmailSignupRefusesExistingRealPhoneWithoutLoginEmail(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	authz := memory.NewAuthorizationStore()
	sender := &testMailSender{}
	svc := NewService(users, authz, memory.NewCodeStore(), nil, nil, "12345",
		WithLoginEmail(LoginEmailOptions{Store: &testLoginEmailStore{emails: map[string]string{}}, Sender: sender}),
		WithEmailSignup(true))
	if _, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "15550029999", FirstName: "Existing"}); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	// The email-setup flow would let whoever knows the number bind their own
	// email to this existing account and sign in as it, so no code is issued
	// at all -- the same answer as for a number with no account.
	if _, err := svc.SendCode(ctx, "+15550029999"); !errors.Is(err, ErrPhoneNumberInvalid) {
		t.Fatalf("SendCode err = %v, want ErrPhoneNumberInvalid", err)
	}
	if sender.to != "" {
		t.Fatalf("sender.to = %q, want empty", sender.to)
	}
}

// On an email-signup server new accounts are created by email only: a real
// phone number nobody owns is refused at auth.sendCode (the server sends no
// SMS, so it cannot prove the number exists), and nothing is sent anywhere.
func TestEmailSignupRejectsUnknownRealPhoneNumber(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	authz := memory.NewAuthorizationStore()
	sender := &testMailSender{}
	svc := NewService(users, authz, memory.NewCodeStore(), nil, nil, "12345",
		WithLoginEmail(LoginEmailOptions{Store: &testLoginEmailStore{emails: map[string]string{}}, Sender: sender, RequireSetup: true, Enabled: true}),
		WithEmailSignup(true))

	hash, err := svc.SendCode(ctx, "+15550039999")
	if !errors.Is(err, ErrPhoneNumberInvalid) {
		t.Fatalf("SendCode err = %v, want ErrPhoneNumberInvalid for an unknown real phone", err)
	}
	if hash != "" {
		t.Fatalf("hash = %q, want empty", hash)
	}
	if sender.to != "" {
		t.Fatalf("sender.to = %q, want nothing sent", sender.to)
	}
	if _, found, _ := users.ByPhone(ctx, "15550039999"); found {
		t.Fatalf("an account was created for the rejected phone")
	}
}

// With email signup off, phone sign-up keeps working exactly as before.
func TestPhoneSignupUnaffectedWhenEmailSignupDisabled(t *testing.T) {
	ctx := context.Background()
	svc := NewService(memory.NewUserStore(), memory.NewAuthorizationStore(), memory.NewCodeStore(), nil, nil, "12345")

	if _, err := svc.SendCode(ctx, "+15550049999"); err != nil {
		t.Fatalf("SendCode: %v (unknown phones must still get a code when email signup is off)", err)
	}
}

// An email-signup account's whole identity is the email it verified, so
// Settings' "login email" (account_passwords.login_email, the older
// recovery-email feature reused here for delivery) must reflect it right
// after SignUp — otherwise a freshly created account looks like it has no
// login email configured even though it plainly does.
func TestEmailSignupSignUpPopulatesLoginEmail(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	authz := memory.NewAuthorizationStore()
	codes := memory.NewCodeStore()
	passwords := memory.NewPasswordStore()
	sender := &testMailSender{}
	accountSvc := accountapp.NewService(passwords,
		accountapp.WithUsers(users),
		accountapp.WithLoginEmailVerification(codes, sender, time.Minute, 3, 6),
	)
	svc := NewService(users, authz, codes, nil, nil, "12345",
		WithLoginEmail(LoginEmailOptions{Store: accountSvc, Sender: sender}),
		WithEmailSignup(true))

	phone, ok := domain.EncodeEmailPhone("loginemail@owpengram.local")
	if !ok {
		t.Fatalf("EncodeEmailPhone: ok=false")
	}
	hash, err := svc.SendCode(ctx, phone)
	if err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	if _, _, needSignUp, err := svc.SignInWithEmail(ctx, domain.Authorization{}, phone, hash, sender.code); err != nil || !needSignUp {
		t.Fatalf("SignInWithEmail: needSignUp=%v err=%v", needSignUp, err)
	}
	u, _, err := svc.SignUp(ctx, domain.Authorization{}, phone, hash, "Login", "Email")
	if err != nil {
		t.Fatalf("SignUp: %v", err)
	}

	if email, found, err := accountSvc.LoginEmail(ctx, u.ID); err != nil || !found || email != "loginemail@owpengram.local" {
		t.Fatalf("LoginEmail(%d) = %q found=%v err=%v, want loginemail@owpengram.local", u.ID, email, found, err)
	}
	if email, found, err := accountSvc.LoginEmailByPhone(ctx, u.Phone); err != nil || !found || email != "loginemail@owpengram.local" {
		t.Fatalf("LoginEmailByPhone(%q) = %q found=%v err=%v", u.Phone, email, found, err)
	}
}
