package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appcontacts "telesrv/internal/app/contacts"
	appprivacy "telesrv/internal/app/privacy"
	appupdates "telesrv/internal/app/updates"
	"telesrv/internal/app/userprojection"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// A contact added on one device (iOS: contacts.addContact by user id, phone
// "") must reach the account's other devices as updatePeerSettings with the
// person as a contact=true user: Android adds/removes list entries only from
// that user's contact flag.
func TestContactsAddContactReachesOtherDeviceAsContact(t *testing.T) {
	emailIdentityForRPCTest(t)
	ctx := context.Background()
	users := memory.NewUserStore()
	t.Cleanup(userprojection.SetSignupEmailSourceForTest(users))
	a, err := users.Create(ctx, domain.User{AccessHash: 11, Phone: "88800000201", FirstName: "onysd", SignupEmail: "owner@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := users.Create(ctx, domain.User{AccessHash: 12, Phone: "88800000200", FirstName: "notonysd", SignupEmail: "not.onysd@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	cached := userprojection.NewCachedContactStore(memory.NewContactStore(), time.Hour)
	privacy := appprivacy.NewService(memory.NewPrivacyStore(), cached)
	r := New(Config{}, Deps{
		Users:    appusers.NewService(users, appusers.WithContactStore(cached), appusers.WithPrivacyEvaluator(privacy)),
		Contacts: appcontacts.NewService(cached, users).Configure(appcontacts.WithPrivacyEvaluator(privacy)),
		Privacy:  privacy,
		Updates:  appupdates.NewService(memory.NewUpdateStateStore(), memory.NewUpdateEventStore()),
	}, zaptest.NewLogger(t), fixedClock{now: time.Unix(1700000100, 0)})

	session := func(u domain.User, key byte, sid int64) context.Context {
		return WithSessionID(WithAuthKeyID(WithUserID(ctx, u.ID), [8]byte{key, byte(u.ID)}), sid)
	}
	if _, err := r.onAccountSetPrivacy(session(b, 9, 90), &tg.AccountSetPrivacyRequest{Key: &tg.InputPrivacyKeyPhoneNumber{}, Rules: []tg.InputPrivacyRuleClass{&tg.InputPrivacyValueDisallowAll{}}}); err != nil {
		t.Fatalf("account.setPrivacy: %v", err)
	}
	ios := session(a, 1, 10)
	android := session(a, 2, 20)
	before, err := r.onUpdatesGetState(android)
	if err != nil {
		t.Fatalf("updates.getState: %v", err)
	}
	if _, err := r.onContactsAddContact(ios, &tg.ContactsAddContactRequest{ID: &tg.InputUser{UserID: b.ID, AccessHash: b.AccessHash}, FirstName: "notonysd"}); err != nil {
		t.Fatalf("contacts.addContact: %v", err)
	}

	diff, err := r.onUpdatesGetDifference(android, &tg.UpdatesGetDifferenceRequest{Pts: before.Pts, Date: before.Date, Qts: before.Qts})
	if err != nil {
		t.Fatalf("updates.getDifference: %v", err)
	}
	d, ok := diff.(*tg.UpdatesDifference)
	if !ok {
		t.Fatalf("difference = %T", diff)
	}
	var sawSettings bool
	for _, u := range d.OtherUpdates {
		if s, ok := u.(*tg.UpdatePeerSettings); ok {
			if p, ok := s.Peer.(*tg.PeerUser); ok && p.UserID == b.ID {
				sawSettings = true
			}
		}
	}
	if !sawSettings {
		t.Fatalf("other device got no updatePeerSettings for the new contact: %+v", d.OtherUpdates)
	}
	user := identityV2User(t, "difference", d.Users, b.ID)
	if !user.Contact {
		t.Fatalf("other device got the new contact as contact=false: %+v", user)
	}

	got, err := r.onContactsGetContacts(android, 0)
	if err != nil {
		t.Fatalf("contacts.getContacts: %v", err)
	}
	list, ok := got.(*tg.ContactsContacts)
	if !ok || !listHasContact(list, b.ID) {
		t.Fatalf("contacts.getContacts = %+v", got)
	}
}
