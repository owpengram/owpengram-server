package telegramlogin

import (
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"

	"telesrv/internal/domain"
)

func TestIDTokenEmailServerSendsEmailClaimsNeverPhone(t *testing.T) {
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindEmail, StandInPrefixes: []string{"888"}})
	defer restore()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	ring := telegramLoginTestSigningKeys(t, &now)
	issuer, err := NewIDTokenIssuer(ring, IDTokenIssuerConfig{Issuer: "https://oauth.telesrv.test", Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	jwksBody, _, err := ring.JWKS()
	if err != nil {
		t.Fatal(err)
	}
	set, err := jwk.Parse(jwksBody)
	if err != nil {
		t.Fatal(err)
	}
	request := domain.TelegramLoginRequest{
		ClientID: "9001", SigningAlgorithm: domain.TelegramLoginSigningRS256,
		Scopes: []domain.TelegramLoginScope{domain.TelegramLoginScopeOpenID, domain.TelegramLoginScopePhone},
		Status: domain.TelegramLoginRequestApproved, AuthorizedUserID: 42,
		Email: "Alice@Example.com", PhoneShared: true, ApprovedAt: now.Add(-time.Minute),
	}
	signed, err := issuer.Issue(request)
	if err != nil {
		t.Fatal(err)
	}
	token, err := jwt.Parse([]byte(signed), jwt.WithKeySet(set), jwt.WithValidate(false))
	if err != nil {
		t.Fatal(err)
	}
	var email string
	var verified bool
	if err := token.Get("email", &email); err != nil || email != "alice@example.com" {
		t.Fatalf("email claim=%q err=%v", email, err)
	}
	if err := token.Get("email_verified", &verified); err != nil || !verified {
		t.Fatalf("email_verified=%v err=%v", verified, err)
	}
	if token.Has("phone_number") || token.Has("phone_number_verified") {
		t.Fatalf("email server token carries a phone claim: %#v", token.Keys())
	}

	// No consent: no email either.
	request.PhoneShared = false
	request.Email = ""
	signed, err = issuer.Issue(request)
	if err != nil {
		t.Fatal(err)
	}
	token, err = jwt.Parse([]byte(signed), jwt.WithKeySet(set), jwt.WithValidate(false))
	if err != nil {
		t.Fatal(err)
	}
	if token.Has("email") || token.Has("phone_number") {
		t.Fatalf("token without consent carries contact claims: %#v", token.Keys())
	}
}

func TestIdentitySnapshotSanitizedByServerKind(t *testing.T) {
	snapshot := domain.TelegramLoginIdentitySnapshot{UserID: 7, PhoneNumber: "15551234567", Email: "Bob@Example.com"}

	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindEmail, StandInPrefixes: []string{"888"}})
	got, err := snapshot.Sanitized(false, true)
	restore()
	if err != nil || got.Email != "bob@example.com" || got.PhoneNumber != "" {
		t.Fatalf("email server Sanitized = %+v err=%v, want email only", got, err)
	}

	restore = domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindPhone})
	got, err = snapshot.Sanitized(false, true)
	restore()
	if err != nil || got.PhoneNumber != "15551234567" || got.Email != "" {
		t.Fatalf("phone server Sanitized = %+v err=%v, want phone only", got, err)
	}
}

func TestParseScopesEmailAliasOnlyOnEmailServers(t *testing.T) {
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindEmail})
	scopes, err := ParseScopes("openid email", domain.TelegramLoginSigningRS256)
	restore()
	if err != nil || len(scopes) != 2 || scopes[1] != domain.TelegramLoginScopePhone {
		t.Fatalf("email server ParseScopes = %v err=%v, want openid+phone", scopes, err)
	}
	restore = domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindPhone})
	_, err = ParseScopes("openid email", domain.TelegramLoginSigningRS256)
	restore()
	if err == nil {
		t.Fatal("phone server accepted the email scope")
	}
}
