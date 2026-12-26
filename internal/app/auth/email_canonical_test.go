package auth

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// canonicalLoginEmailStore backs the login-email lookups with the real
// memory PasswordStore, so the owner lookup matches by inbox like production
// (account.Service over the postgres PasswordStore).
type canonicalLoginEmailStore struct {
	testLoginEmailStore
	passwords *memory.PasswordStore
}

func (s *canonicalLoginEmailStore) LoginEmailOwner(ctx context.Context, email string) (int64, bool, error) {
	return s.passwords.LoginEmailOwner(ctx, email)
}

func (s *canonicalLoginEmailStore) LoginEmail(ctx context.Context, userID int64) (string, bool, error) {
	settings, found, err := s.passwords.GetByUser(ctx, userID)
	if err != nil || !found || settings.LoginEmail == "" {
		return "", false, err
	}
	return settings.LoginEmail, true, nil
}

func emailSignIn(t *testing.T, svc *Service, sender *testMailSender, authKey byte, email string) (domain.User, bool) {
	t.Helper()
	ctx := context.Background()
	phone, ok := domain.EncodeEmailPhone(email)
	if !ok {
		t.Fatalf("EncodeEmailPhone(%q) failed", email)
	}
	hash, err := svc.SendCode(ctx, phone)
	if err != nil {
		t.Fatalf("SendCode(%q): %v", email, err)
	}
	if sender.to != domain.NormalizeEmailForPhone(email) {
		t.Fatalf("code for %q mailed to %q, want the address typed", email, sender.to)
	}
	u, _, needSignUp, err := svc.SignInWithEmail(ctx, domain.Authorization{AuthKeyID: [8]byte{authKey}}, phone, hash, sender.code)
	if err != nil {
		t.Fatalf("SignInWithEmail(%q): %v", email, err)
	}
	return u, needSignUp
}

// The ban-evasion case: moving the dots of a Gmail address (or adding a
// "+tag", or writing googlemail.com) is the same inbox, so it signs in to the
// account that already owns the inbox instead of creating a new one.
func TestEmailSignupGmailVariantsSignInToSameAccount(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	sender := &testMailSender{}
	svc := NewService(users, memory.NewAuthorizationStore(), memory.NewCodeStore(), nil, nil, "12345",
		WithLoginCodeDelivery(&captureLoginCodeDelivery{}),
		WithLoginEmail(LoginEmailOptions{Sender: sender, Enabled: true}),
		WithEmailSignup(true))

	const original = "ijox.ut.ic.o.ya51@gmail.com"
	phone, _ := domain.EncodeEmailPhone(original)
	if _, needSignUp := emailSignIn(t, svc, sender, 1, original); !needSignUp {
		t.Fatal("fresh address should need sign-up")
	}
	hash, err := svc.SendCode(ctx, phone)
	if err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	if _, _, _, err := svc.SignInWithEmail(ctx, domain.Authorization{}, phone, hash, sender.code); err != nil {
		t.Fatalf("SignInWithEmail: %v", err)
	}
	owner, _, err := svc.SignUp(ctx, domain.Authorization{AuthKeyID: [8]byte{1}}, phone, hash, "Owner", "")
	if err != nil {
		t.Fatalf("SignUp: %v", err)
	}
	if owner.SignupEmail != original {
		t.Fatalf("stored signup email %q, want the address as typed %q", owner.SignupEmail, original)
	}

	for i, variant := range []string{
		"ijox.u.t.i.c.oya.5.1@gmail.com",
		"ijoxuticoya51+x@gmail.com",
		"IjoxUticoya51@GoogleMail.com",
		"i.j.o.x.u.t.i.c.o.y.a.5.1+again@googlemail.com",
	} {
		got, needSignUp := emailSignIn(t, svc, sender, byte(10+i), variant)
		if needSignUp {
			t.Fatalf("%q asked for sign-up: a variant of an existing inbox must sign in", variant)
		}
		if got.ID != owner.ID {
			t.Fatalf("%q signed in as %d, want the inbox owner %d", variant, got.ID, owner.ID)
		}
	}

	// A different Gmail inbox is still a new account, and dots stay
	// significant outside Gmail.
	if _, needSignUp := emailSignIn(t, svc, sender, 30, "ijoxuticoya52@gmail.com"); !needSignUp {
		t.Fatal("another Gmail inbox must be a new sign-up")
	}
	if _, needSignUp := emailSignIn(t, svc, sender, 31, "ijox.uticoya51@example.org"); !needSignUp {
		t.Fatal("example.org address must not be matched to the Gmail account")
	}
}

// A variant of a frozen account's inbox behaves like the frozen account.
func TestEmailSignupVariantOfFrozenAccountIsRefused(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	frozen, err := users.Create(ctx, domain.User{Phone: "012345671", FirstName: "Banned", SignupEmail: "ijox.ut.ic.o.ya51@gmail.com"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	freezes := &fakeFreezes{frozen: map[int64]bool{frozen.ID: true}}
	svc := NewService(users, memory.NewAuthorizationStore(), memory.NewCodeStore(), nil, nil, "12345",
		WithLoginCodeDelivery(&captureLoginCodeDelivery{}),
		WithLoginEmail(LoginEmailOptions{Sender: &testMailSender{}, Enabled: true}),
		WithEmailSignup(true),
		WithFrozenLoginBlock(freezes))
	for _, variant := range []string{"ijox.u.t.i.c.oya.5.1@gmail.com", "ijoxuticoya51+new@gmail.com"} {
		phone, _ := domain.EncodeEmailPhone(variant)
		if _, err := svc.SendCode(ctx, phone); !errors.Is(err, ErrAccountBanned) {
			t.Fatalf("SendCode(%q) err = %v, want ErrAccountBanned", variant, err)
		}
	}
}

// Inboxes that already hold several accounts (made before the rule): the
// exact address wins, as a signup email first and then as a login email;
// any other variant goes to the oldest account of the inbox.
func TestEmailSignInExistingDuplicateInboxOrder(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	passwords := memory.NewPasswordStore()
	oldest, err := users.Create(ctx, domain.User{Phone: "012345671", FirstName: "Oldest", SignupEmail: "a.b.c@gmail.com"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	newer, err := users.Create(ctx, domain.User{Phone: "012345672", FirstName: "Newer", SignupEmail: "abc@gmail.com"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	phoneAccount, err := users.Create(ctx, domain.User{Phone: "012345673", FirstName: "Phone"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := passwords.Save(ctx, phoneAccount.ID, domain.PasswordSettings{LoginEmail: "ab.c@gmail.com"}); err != nil {
		t.Fatalf("save login email: %v", err)
	}
	sender := &testMailSender{}
	svc := NewService(users, memory.NewAuthorizationStore(), memory.NewCodeStore(), nil, nil, "12345",
		WithLoginCodeDelivery(&captureLoginCodeDelivery{}),
		WithLoginEmail(LoginEmailOptions{Store: &canonicalLoginEmailStore{passwords: passwords}, Sender: sender}),
		WithEmailSignup(true))

	for i, tc := range []struct {
		typed string
		want  int64
	}{
		{"a.b.c@gmail.com", oldest.ID},
		{"abc@gmail.com", newer.ID},
		{"ab.c@gmail.com", phoneAccount.ID},
		{"abc+x@gmail.com", oldest.ID},
		{"a.bc@googlemail.com", oldest.ID},
	} {
		got, needSignUp := emailSignIn(t, svc, sender, byte(1+i), tc.typed)
		if needSignUp || got.ID != tc.want {
			t.Fatalf("%q signed in as %d (needSignUp=%v), want %d", tc.typed, got.ID, needSignUp, tc.want)
		}
	}
}

// A phone account's login email reached through another address of the
// same inbox.
func TestEmailSignInReachesLoginEmailOwnerByInbox(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	passwords := memory.NewPasswordStore()
	phoneAccount, err := users.Create(ctx, domain.User{Phone: "012345674", FirstName: "Phone"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := passwords.Save(ctx, phoneAccount.ID, domain.PasswordSettings{LoginEmail: "someone@outlook.com"}); err != nil {
		t.Fatalf("save login email: %v", err)
	}
	sender := &testMailSender{}
	svc := NewService(users, memory.NewAuthorizationStore(), memory.NewCodeStore(), nil, nil, "12345",
		WithLoginCodeDelivery(&captureLoginCodeDelivery{}),
		WithLoginEmail(LoginEmailOptions{Store: &canonicalLoginEmailStore{passwords: passwords}, Sender: sender}),
		WithEmailSignup(true))
	got, needSignUp := emailSignIn(t, svc, sender, 1, "someone+second@outlook.com")
	if needSignUp || got.ID != phoneAccount.ID {
		t.Fatalf("signed in as %d (needSignUp=%v), want the phone account %d", got.ID, needSignUp, phoneAccount.ID)
	}
}
