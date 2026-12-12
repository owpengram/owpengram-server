package auth

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// TestEmailSignupAllowedDomains: with TELESRV_EMAIL_ALLOWED_DOMAINS set, a new
// email-signup account needs an allowed domain (exact match, no subdomains)
// and is otherwise refused with PHONE_NUMBER_INVALID (what the clients'
// email-signup screens show as "invalid email"), while an existing account
// on another domain still signs in.
func TestEmailSignupAllowedDomains(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	sender := &testMailSender{}
	svc := NewService(users, memory.NewAuthorizationStore(), memory.NewCodeStore(), nil, nil, "12345",
		WithLoginEmail(LoginEmailOptions{Sender: sender}),
		WithEmailSignup(true),
		WithLoginCodeDelivery(&captureLoginCodeDelivery{result: domain.LoginCodeDeliveryResult{Created: true}}),
		WithEmailAllowedDomains([]string{"gmail.com", "@Proton.Me"}))

	encode := func(email string) string {
		t.Helper()
		phone, ok := domain.EncodeEmailPhone(email)
		if !ok {
			t.Fatalf("EncodeEmailPhone(%q) failed", email)
		}
		return phone
	}

	for _, email := range []string{"alice@gmail.com", "bob@proton.me", "Carol@GMAIL.com"} {
		sender.to = ""
		if _, err := svc.SendCode(ctx, encode(email)); err != nil {
			t.Fatalf("SendCode(%s) allowed domain: %v", email, err)
		}
		if sender.to == "" {
			t.Fatalf("SendCode(%s): no code delivered", email)
		}
	}
	for _, email := range []string{"mallory@tempmail.example", "eve@mail.gmail.com", "trudy@gmail.com.evil.example"} {
		sender.to = ""
		if _, err := svc.SendCode(ctx, encode(email)); !errors.Is(err, ErrPhoneNumberInvalid) {
			t.Fatalf("SendCode(%s) blocked domain err = %v, want ErrPhoneNumberInvalid", email, err)
		}
		if sender.to != "" {
			t.Fatalf("SendCode(%s): code delivered to a blocked domain", email)
		}
	}

	// An account created before the allowlist (or by an admin) keeps logging in.
	if _, err := users.Create(ctx, domain.User{AccessHash: 7, Phone: "88800001", FirstName: "Legacy", SignupEmail: "legacy@corp.example"}); err != nil {
		t.Fatalf("create legacy account: %v", err)
	}
	if _, err := svc.SendCode(ctx, encode("legacy@corp.example")); err != nil {
		t.Fatalf("SendCode(existing account on unlisted domain): %v", err)
	}
	if sender.to != "legacy@corp.example" {
		t.Fatalf("existing account code went to %q", sender.to)
	}
}

// TestEmailSignupAllowedDomainsOffByDefault: no allowlist, any domain.
func TestEmailSignupAllowedDomainsOffByDefault(t *testing.T) {
	sender := &testMailSender{}
	svc := NewService(memory.NewUserStore(), memory.NewAuthorizationStore(), memory.NewCodeStore(), nil, nil, "12345",
		WithLoginEmail(LoginEmailOptions{Sender: sender}),
		WithEmailSignup(true))
	phone, ok := domain.EncodeEmailPhone("someone@tempmail.example")
	if !ok {
		t.Fatalf("EncodeEmailPhone failed")
	}
	if _, err := svc.SendCode(context.Background(), phone); err != nil {
		t.Fatalf("SendCode without allowlist: %v", err)
	}
}
