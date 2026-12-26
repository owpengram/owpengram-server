package account

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// One inbox is one identity in the Settings email-change flow too: another
// address of an inbox that already belongs to someone else is refused before
// any code is mailed, while the owner may switch between its own variants.
func TestLoginEmailChangeRefusesAnotherAccountsInbox(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	codes := memory.NewCodeStore()
	sender := &captureMailSender{}
	svc := NewService(memory.NewPasswordStore(),
		WithUsers(users),
		WithLoginEmailVerification(codes, sender, time.Minute, 3, 6),
		WithEmailSignup(true))
	owner, err := users.Create(ctx, domain.User{Phone: "012345601", FirstName: "Owner", SignupEmail: "ijox.ut.ic.o.ya51@gmail.com"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	if err := svc.SetLoginEmail(ctx, owner.ID, "ijox.ut.ic.o.ya51@gmail.com"); err != nil {
		t.Fatalf("SetLoginEmail owner: %v", err)
	}
	other, err := users.Create(ctx, domain.User{Phone: "012345602", FirstName: "Other", SignupEmail: "other@example.org"})
	if err != nil {
		t.Fatalf("create other: %v", err)
	}

	for _, variant := range []string{
		"ijox.u.t.i.c.oya.5.1@gmail.com",
		"ijoxuticoya51+x@gmail.com",
		"IJOXUTICOYA51@googlemail.com",
	} {
		if _, _, err := svc.SendLoginEmailCode(ctx, other.ID, "", "", variant, false); !errors.Is(err, domain.ErrEmailOccupied) {
			t.Fatalf("SendLoginEmailCode(%q) err = %v, want ErrEmailOccupied", variant, err)
		}
		if sender.to != "" {
			t.Fatalf("a code was mailed to %q for a taken inbox", sender.to)
		}
		// The trusted direct setter (admin panel) refuses it as well.
		if err := svc.SetLoginEmail(ctx, other.ID, variant); !errors.Is(err, domain.ErrEmailOccupied) {
			t.Fatalf("SetLoginEmail(%q) err = %v, want ErrEmailOccupied", variant, err)
		}
	}

	// The owner may move to another address of its own inbox; the address
	// is kept as typed.
	if _, _, err := svc.SendLoginEmailCode(ctx, owner.ID, "", "", "ijoxuticoya51+new@gmail.com", false); err != nil {
		t.Fatalf("owner SendLoginEmailCode: %v", err)
	}
	email, err := svc.VerifyLoginEmail(ctx, owner.ID, "", "", sender.code, false)
	if err != nil {
		t.Fatalf("owner VerifyLoginEmail: %v", err)
	}
	if email != "ijoxuticoya51+new@gmail.com" {
		t.Fatalf("verified email = %q, want the address as typed", email)
	}

	// Dots stay significant outside Gmail: these are two different inboxes.
	if err := svc.SetLoginEmail(ctx, other.ID, "some.one@example.org"); err != nil {
		t.Fatalf("SetLoginEmail other: %v", err)
	}
	third, err := users.Create(ctx, domain.User{Phone: "012345603", FirstName: "Third"})
	if err != nil {
		t.Fatalf("create third: %v", err)
	}
	if err := svc.SetLoginEmail(ctx, third.ID, "someone@example.org"); err != nil {
		t.Fatalf("SetLoginEmail third (different inbox): %v", err)
	}
	// "+tag" stays significant for unknown providers, but not for Outlook.
	if err := svc.SetLoginEmail(ctx, third.ID, "someone+x@example.org"); err != nil {
		t.Fatalf("SetLoginEmail third (+tag on unknown provider): %v", err)
	}
	if err := svc.SetLoginEmail(ctx, other.ID, "me@outlook.com"); err != nil {
		t.Fatalf("SetLoginEmail other outlook: %v", err)
	}
	if err := svc.SetLoginEmail(ctx, third.ID, "me+alt@outlook.com"); !errors.Is(err, domain.ErrEmailOccupied) {
		t.Fatalf("SetLoginEmail third outlook alias err = %v, want ErrEmailOccupied", err)
	}
}

// Rebinding an email-signup account to another email (account.changePhone
// with an encoded email) refuses another address of a taken inbox.
func TestEmailSignupChangePhoneRefusesAnotherAccountsInbox(t *testing.T) {
	f, sender := newEmailSignupPhoneChangeFixture(t)
	if _, err := f.users.Create(f.ctx, domain.User{Phone: "012345604", FirstName: "Taken", SignupEmail: "taken.name@gmail.com"}); err != nil {
		t.Fatalf("create taken: %v", err)
	}
	for _, variant := range []string{"takenname@gmail.com", "t.a.k.e.n.name+2@googlemail.com"} {
		newPhone, ok := domain.EncodeEmailPhone(variant)
		if !ok {
			t.Fatalf("EncodeEmailPhone(%q) failed", variant)
		}
		if _, _, err := f.service.SendChangePhoneCode(f.ctx, f.user.ID, f.authKeyID, 77, newPhone); !errors.Is(err, domain.ErrPhoneNumberOccupied) {
			t.Fatalf("SendChangePhoneCode(%q) err = %v, want ErrPhoneNumberOccupied", variant, err)
		}
		if sender.to != "" {
			t.Fatalf("a code was mailed to %q for a taken inbox", sender.to)
		}
	}
}
