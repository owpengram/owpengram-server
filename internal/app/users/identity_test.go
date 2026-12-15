package users

import (
	"context"
	"errors"
	"testing"

	privacyapp "telesrv/internal/app/privacy"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func TestResolvePhoneByEncodedEmailOnEmailServer(t *testing.T) {
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindEmail, StandInPrefixes: []string{"888"}})
	defer restore()
	ctx := context.Background()
	users := memory.NewUserStore()
	contacts := memory.NewContactStore()
	viewer, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "88800001001", FirstName: "Viewer", SignupEmail: "viewer@example.com"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	target, err := users.Create(ctx, domain.User{AccessHash: 2, Phone: "88800001002", FirstName: "Target", SignupEmail: "Target@Example.com"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	privacy := privacyapp.NewService(memory.NewPrivacyStore(), contacts)
	svc := NewService(users, WithContactStore(contacts), WithPrivacyEvaluator(privacy))
	encoded, ok := domain.EncodeEmailPhone("target@example.com")
	if !ok {
		t.Fatal("encode email")
	}

	got, found, err := svc.ResolvePhone(ctx, viewer.ID, encoded)
	if err != nil || !found || got.ID != target.ID {
		t.Fatalf("ResolvePhone(email) = %+v found=%v err=%v, want target", got, found, err)
	}
	// v2: the viewer typed the email, so the user comes back carrying it
	// (never the digits-only stand-in).
	if got.Phone != encoded {
		t.Fatalf("resolved user phone = %q, want the typed encoded email %q", got.Phone, encoded)
	}
	// The stand-in phone itself is never resolvable on an email server.
	if _, found, err := svc.ResolvePhone(ctx, viewer.ID, target.Phone); found || err != nil {
		t.Fatalf("ResolvePhone(stand-in) found=%v err=%v, want not found", found, err)
	}
	// ResolveStandInPhone (shared contact cards) does map it, without the phone.
	if got, found, err := svc.ResolveStandInPhone(ctx, viewer.ID, target.Phone); err != nil || !found || got.ID != target.ID || got.Phone != "" {
		t.Fatalf("ResolveStandInPhone = %+v found=%v err=%v", got, found, err)
	}
	unknown, _ := domain.EncodeEmailPhone("nobody@example.com")
	if _, found, err := svc.ResolvePhone(ctx, viewer.ID, unknown); found || err != nil {
		t.Fatalf("ResolvePhone(unknown email) found=%v err=%v, want plain not found", found, err)
	}

	if _, err := privacy.SetRules(ctx, target.ID, domain.PrivacyKeyAddedByPhone, []domain.PrivacyRule{{Kind: domain.PrivacyRuleAllowContacts}}); err != nil {
		t.Fatalf("set AddedByPhone: %v", err)
	}
	if _, found, err := svc.ResolvePhone(ctx, viewer.ID, encoded); found || !errors.Is(err, domain.ErrPhoneNotOccupied) {
		t.Fatalf("ResolvePhone(hidden email) found=%v err=%v, want phone not occupied", found, err)
	}
}

func TestResolvePhonePhoneServerStillMatchesPhones(t *testing.T) {
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindPhone})
	defer restore()
	ctx := context.Background()
	users := memory.NewUserStore()
	viewer, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "15550001001", FirstName: "Viewer"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	target, err := users.Create(ctx, domain.User{AccessHash: 2, Phone: "15550001002", FirstName: "Target"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	svc := NewService(users)
	got, found, err := svc.ResolvePhone(ctx, viewer.ID, target.Phone)
	if err != nil || !found || got.ID != target.ID {
		t.Fatalf("ResolvePhone = %+v found=%v err=%v", got, found, err)
	}
}

// TestResolvePhoneByEmailNobodyHidesFromTargetsContacts: "Find me by email" =
// Nobody (added_by_phone disallow_all) makes contacts.resolvePhone of the
// encoded email fail with PHONE_NOT_OCCUPIED even for someone the target has
// in its own contacts.
func TestResolvePhoneByEmailNobodyHidesFromTargetsContacts(t *testing.T) {
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindEmail, StandInPrefixes: []string{"888"}})
	defer restore()
	ctx := context.Background()
	users := memory.NewUserStore()
	contacts := memory.NewContactStore()
	viewer, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "88800001001", FirstName: "Viewer", SignupEmail: "viewer@example.com"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	target, err := users.Create(ctx, domain.User{AccessHash: 2, Phone: "88800001002", FirstName: "Target", SignupEmail: "target@example.com"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	if _, err := contacts.Upsert(ctx, target.ID, domain.ContactInput{ContactUserID: viewer.ID, FirstName: "Viewer"}); err != nil {
		t.Fatalf("target adds viewer: %v", err)
	}
	privacy := privacyapp.NewService(memory.NewPrivacyStore(), contacts)
	svc := NewService(users, WithContactStore(contacts), WithPrivacyEvaluator(privacy))
	encoded, _ := domain.EncodeEmailPhone("target@example.com")

	if _, err := privacy.SetRules(ctx, target.ID, domain.PrivacyKeyAddedByPhone, []domain.PrivacyRule{{Kind: domain.PrivacyRuleAllowContacts}, {Kind: domain.PrivacyRuleDisallowAll}}); err != nil {
		t.Fatalf("set AddedByPhone: %v", err)
	}
	if got, found, err := svc.ResolvePhone(ctx, viewer.ID, encoded); err != nil || !found || got.ID != target.ID {
		t.Fatalf("My Contacts: ResolvePhone by the target's contact = %+v found=%v err=%v, want target", got, found, err)
	}
	if _, err := privacy.SetRules(ctx, target.ID, domain.PrivacyKeyAddedByPhone, []domain.PrivacyRule{{Kind: domain.PrivacyRuleDisallowAll}}); err != nil {
		t.Fatalf("set AddedByPhone: %v", err)
	}
	if _, found, err := svc.ResolvePhone(ctx, viewer.ID, encoded); found || !errors.Is(err, domain.ErrPhoneNotOccupied) {
		t.Fatalf("Nobody: ResolvePhone found=%v err=%v, want phone not occupied", found, err)
	}
}
