package auth

import (
	"context"
	"testing"

	accountapp "telesrv/internal/app/account"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// Production wires account.Service as the login email store: it must offer
// the owner lookup, or email sign-in silently loses phone accounts again.
var _ loginEmailOwnerLookup = (*accountapp.Service)(nil)

// ownerLoginEmailStore adds the LoginEmailOwner capability to the plain test
// store: email -> user id of the account whose login email it is.
type ownerLoginEmailStore struct {
	testLoginEmailStore
	owners map[string]int64
}

func (s *ownerLoginEmailStore) LoginEmailOwner(_ context.Context, email string) (int64, bool, error) {
	id, ok := s.owners[email]
	return id, ok, nil
}

func TestEmailSignInReachesPhoneAccountByLoginEmail(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	authz := memory.NewAuthorizationStore()
	phoneAccount, err := users.Create(ctx, domain.User{Phone: "88812345678", FirstName: "Old"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	store := &ownerLoginEmailStore{
		testLoginEmailStore: testLoginEmailStore{emails: map[string]string{"88812345678": "old@example.test"}},
		owners:              map[string]int64{"old@example.test": phoneAccount.ID},
	}
	sender := &testMailSender{}
	svc := NewService(users, authz, memory.NewCodeStore(), nil, nil, "12345",
		WithLoginCodeDelivery(&captureLoginCodeDelivery{}),
		WithLoginEmail(LoginEmailOptions{Store: store, Sender: sender}),
		WithEmailSignup(true))

	phone, _ := domain.EncodeEmailPhone("old@example.test")
	hash, err := svc.SendCode(ctx, phone)
	if err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	if sender.to != "old@example.test" {
		t.Fatalf("code sent to %q", sender.to)
	}
	got, _, needSignUp, err := svc.SignInWithEmail(ctx, domain.Authorization{}, phone, hash, sender.code)
	if err != nil || needSignUp {
		t.Fatalf("SignInWithEmail: needSignUp=%v err=%v", needSignUp, err)
	}
	if got.ID != phoneAccount.ID {
		t.Fatalf("signed in as %d, want the phone account %d", got.ID, phoneAccount.ID)
	}
}

func TestEmailSignInPrefersSignupEmailAccount(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	authz := memory.NewAuthorizationStore()
	old, err := users.Create(ctx, domain.User{Phone: "88812345678", FirstName: "Old"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	newer, err := users.Create(ctx, domain.User{Phone: "012345678", FirstName: "New", SignupEmail: "dup@example.test"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	store := &ownerLoginEmailStore{owners: map[string]int64{"dup@example.test": old.ID}}
	sender := &testMailSender{}
	svc := NewService(users, authz, memory.NewCodeStore(), nil, nil, "12345",
		WithLoginCodeDelivery(&captureLoginCodeDelivery{}),
		WithLoginEmail(LoginEmailOptions{Store: store, Sender: sender}),
		WithEmailSignup(true))
	phone, _ := domain.EncodeEmailPhone("dup@example.test")
	hash, err := svc.SendCode(ctx, phone)
	if err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	got, _, _, err := svc.SignInWithEmail(ctx, domain.Authorization{}, phone, hash, sender.code)
	if err != nil || got.ID != newer.ID {
		t.Fatalf("signed in as %d (err %v), want the signup-email account %d", got.ID, err, newer.ID)
	}
}
