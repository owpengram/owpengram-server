package userprojection

import (
	"context"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type allowAllPrivacy struct{}

func (allowAllPrivacy) CanSee(context.Context, int64, int64, domain.PrivacyKey) (bool, error) {
	return true, nil
}

func identityProjectionFixture(t *testing.T) (*Projector, []domain.User) {
	t.Helper()
	ctx := context.Background()
	contacts := memory.NewContactStore()
	// The viewer even holds the friend's phone in its own contact row.
	if _, err := contacts.Upsert(ctx, 501, domain.ContactInput{ContactUserID: 502, Phone: "88812345678", FirstName: "Friend"}); err != nil {
		t.Fatalf("upsert contact: %v", err)
	}
	projector := New(WithContactStore(contacts), WithPrivacyEvaluator(allowAllPrivacy{}))
	users := []domain.User{
		{ID: 501, Phone: "88800000001", FirstName: "Self"},
		{ID: 502, Phone: "88812345678", FirstName: "Friend"},
		{ID: 503, Phone: "88800000003", FirstName: "Stranger"},
	}
	return projector, users
}

func TestProjectorEmailServerHidesEveryPeerPhone(t *testing.T) {
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindEmail, StandInPrefixes: []string{"888"}})
	defer restore()
	projector, users := identityProjectionFixture(t)
	ctx := context.Background()

	got, err := projector.ForViewer(ctx, 501, users)
	if err != nil {
		t.Fatalf("ForViewer: %v", err)
	}
	if self := projectionUser(t, got, 501); self.Phone != "88800000001" {
		t.Fatalf("self phone = %q, want own stand-in kept", self.Phone)
	}
	for _, id := range []int64{502, 503} {
		if u := projectionUser(t, got, id); u.Phone != "" {
			t.Fatalf("user %d phone = %q, want hidden on email server", id, u.Phone)
		}
	}
	if users[1].Phone != "88812345678" {
		t.Fatalf("ForViewer modified the caller's slice: %+v", users[1])
	}

	many, err := projector.ForViewers(ctx, []int64{501, 502}, users)
	if err != nil {
		t.Fatalf("ForViewers: %v", err)
	}
	for viewer, list := range many {
		for _, u := range list {
			if u.ID != viewer && u.Phone != "" {
				t.Fatalf("ForViewers viewer %d sees user %d phone %q", viewer, u.ID, u.Phone)
			}
			if u.ID == viewer && u.Phone == "" {
				t.Fatalf("ForViewers viewer %d lost its own phone", viewer)
			}
		}
	}

	var nilProjector *Projector
	bare, err := nilProjector.ForViewer(ctx, 501, users)
	if err != nil {
		t.Fatalf("nil ForViewer: %v", err)
	}
	if projectionUser(t, bare, 502).Phone != "" || users[1].Phone == "" {
		t.Fatalf("nil projector: peer phone %q, source %q", projectionUser(t, bare, 502).Phone, users[1].Phone)
	}
}

func TestProjectorPhoneServerKeepsVisiblePhones(t *testing.T) {
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindPhone})
	defer restore()
	projector, users := identityProjectionFixture(t)

	got, err := projector.ForViewer(context.Background(), 501, users)
	if err != nil {
		t.Fatalf("ForViewer: %v", err)
	}
	if u := projectionUser(t, got, 502); u.Phone != "88812345678" {
		t.Fatalf("friend phone = %q, want visible on phone server (privacy allows)", u.Phone)
	}
	// A non-contact's phone stays hidden on phone servers too (stock rule:
	// a contact relationship is required before privacy is even consulted).
	if u := projectionUser(t, got, 503); u.Phone != "" {
		t.Fatalf("stranger phone = %q, want the stock non-contact rule", u.Phone)
	}
}
