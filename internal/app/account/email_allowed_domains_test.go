package account

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/memory"
)

// TestLoginEmailAllowedDomains: with TELESRV_EMAIL_ALLOWED_DOMAINS set, a login
// email can only be set/changed (and set up during sign-up) to an allowed
// domain; anything else is EMAIL_INVALID and no code is sent.
func TestLoginEmailAllowedDomains(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	codes := memory.NewCodeStore()
	sender := &captureMailSender{}
	svc := NewService(memory.NewPasswordStore(),
		WithUsers(users),
		WithLoginEmailVerification(codes, sender, time.Minute, 3, 6),
		WithEmailAllowedDomains([]string{"gmail.com", "outlook.com"}))
	u := createUser(t, users, "15550010190")

	if _, _, err := svc.SendLoginEmailCode(ctx, u.ID, "", "", "Alice@Gmail.com", false); err != nil {
		t.Fatalf("SendLoginEmailCode(allowed): %v", err)
	}
	if sender.to != "alice@gmail.com" {
		t.Fatalf("code sent to %q, want alice@gmail.com", sender.to)
	}
	for _, email := range []string{"alice@tempmail.example", "alice@eu.outlook.com"} {
		sender.to = ""
		if _, _, err := svc.SendLoginEmailCode(ctx, u.ID, "", "", email, false); !errors.Is(err, domain.ErrEmailInvalid) {
			t.Fatalf("SendLoginEmailCode(%s) err = %v, want ErrEmailInvalid", email, err)
		}
		if sender.to != "" {
			t.Fatalf("code sent to blocked %s", email)
		}
	}

	// Setup during sign-up is gated the same way.
	phone := "15550010191"
	phoneHash := "allowlist-setup-hash"
	if err := codes.Set(ctx, phoneHash, store.PhoneCode{
		Version: store.PhoneCodeVersionCurrent,
		Phone:   phone,
		Channel: codeChannelEmailSetupRequired,
	}, time.Minute); err != nil {
		t.Fatalf("seed setup code: %v", err)
	}
	if _, _, err := svc.SendLoginEmailCode(ctx, 0, phone, phoneHash, "new@tempmail.example", true); !errors.Is(err, domain.ErrEmailInvalid) {
		t.Fatalf("setup with blocked domain err = %v, want ErrEmailInvalid", err)
	}
	if _, _, err := svc.SendLoginEmailCode(ctx, 0, phone, phoneHash, "new@outlook.com", true); err != nil {
		t.Fatalf("setup with allowed domain: %v", err)
	}
}

// TestEmailSignupRebindAllowedDomains: an email-signup account may only rebind
// (account.sendChangePhoneCode with an encoded email) to an allowed domain.
func TestEmailSignupRebindAllowedDomains(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	auths := memory.NewAuthorizationStore()
	codes := memory.NewCodeStore()
	events := memory.NewUpdateEventStore()
	u, err := users.Create(ctx, domain.User{AccessHash: 101, Phone: "88800002", FirstName: "Alice", SignupEmail: "alice@legacy.example"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	authKeyID := [8]byte{4, 3, 2, 1}
	if err := auths.Bind(ctx, domain.Authorization{AuthKeyID: authKeyID, UserID: u.ID, CreatedAt: time.Now().Add(-48 * time.Hour)}); err != nil {
		t.Fatalf("bind auth: %v", err)
	}
	sender := &captureMailSender{}
	svc := NewService(memory.NewPasswordStore(),
		WithUsers(users),
		WithPhoneChange(memory.NewPhoneChangeStore(users, events), auths, codes, nil, "12345", time.Minute, 3),
		WithLoginEmailVerification(codes, sender, time.Minute, 3, 6),
		WithEmailSignup(true),
		WithEmailAllowedDomains([]string{"gmail.com"}))

	blocked, _ := domain.EncodeEmailPhone("alice@tempmail.example")
	if _, _, err := svc.SendChangePhoneCode(ctx, u.ID, authKeyID, 1, blocked); !errors.Is(err, domain.ErrPhoneNumberInvalid) {
		t.Fatalf("rebind to blocked domain err = %v, want ErrPhoneNumberInvalid", err)
	}
	if sender.to != "" {
		t.Fatalf("code sent to blocked domain %q", sender.to)
	}
	allowed, _ := domain.EncodeEmailPhone("alice@gmail.com")
	if _, _, err := svc.SendChangePhoneCode(ctx, u.ID, authKeyID, 1, allowed); err != nil {
		t.Fatalf("rebind to allowed domain: %v", err)
	}
	if sender.to != "alice@gmail.com" {
		t.Fatalf("code sent to %q, want alice@gmail.com", sender.to)
	}
}
