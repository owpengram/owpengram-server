package help

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

type fakeAccountUsers struct {
	users map[int64]domain.User
	err   error
}

func (f fakeAccountUsers) ByID(_ context.Context, id int64) (domain.User, bool, error) {
	if f.err != nil {
		return domain.User{}, false, f.err
	}
	user, ok := f.users[id]
	return user, ok, nil
}

func accountEmailFrom(t *testing.T, raw []byte) (string, bool) {
	t.Helper()
	values := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &values); err != nil {
		t.Fatal(err)
	}
	encoded, ok := values[AccountEmailKey]
	if !ok {
		return "", false
	}
	var email string
	if err := json.Unmarshal(encoded, &email); err != nil {
		t.Fatal(err)
	}
	return email, true
}

func TestAccountAppConfigCarriesSignupEmailOnlyForItsOwner(t *testing.T) {
	svc := NewService(nil, nil, WithAccountUsers(fakeAccountUsers{users: map[int64]domain.User{
		1001: {ID: 1001, Phone: "88812345678", SignupEmail: "alice@example.test"},
		1002: {ID: 1002, Phone: "380501234567"},
	}}))

	emailCfg, _, err := svc.GetAppConfig(context.Background(), 1001, 0)
	if err != nil {
		t.Fatal(err)
	}
	if email, ok := accountEmailFrom(t, emailCfg.JSON); !ok || email != "alice@example.test" {
		t.Fatalf("email account: %q %v", email, ok)
	}
	phoneCfg, _, err := svc.GetAppConfig(context.Background(), 1002, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := accountEmailFrom(t, phoneCfg.JSON); ok {
		t.Fatal("phone account got an account email")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(emailCfg.JSON, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw[legacyAccountEmailKey]; ok {
		t.Fatal("legacy key makes older clients show the email instead of the phone number")
	}
	if emailCfg.Hash == phoneCfg.Hash {
		t.Fatal("per-account email must change the app config hash")
	}
	anon, _, err := svc.GetAppConfig(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := accountEmailFrom(t, anon.JSON); ok {
		t.Fatal("unauthenticated app config got an account email")
	}
}

func TestAccountAppConfigIgnoresEmailLookupFailure(t *testing.T) {
	svc := NewService(nil, nil, WithAccountUsers(fakeAccountUsers{err: errors.New("db down")}))
	cfg, _, err := svc.GetAppConfig(context.Background(), 1001, 0)
	if err != nil {
		t.Fatalf("lookup failure must not fail app config: %v", err)
	}
	if _, ok := accountEmailFrom(t, cfg.JSON); ok {
		t.Fatal("unexpected account email")
	}
}
