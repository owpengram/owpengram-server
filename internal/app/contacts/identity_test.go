package contacts

import (
	"context"
	"testing"

	privacyapp "telesrv/internal/app/privacy"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func emailServerForTest(t *testing.T) {
	t.Helper()
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindEmail, StandInPrefixes: []string{"888"}})
	t.Cleanup(restore)
}

type emailContactsFixture struct {
	svc      *Service
	contacts *memory.ContactStore
	privacy  *privacyapp.Service
	owner    domain.User
	target   domain.User
}

func newEmailContactsFixture(t *testing.T) emailContactsFixture {
	t.Helper()
	ctx := context.Background()
	users := memory.NewUserStore()
	contactsStore := memory.NewContactStore()
	owner, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: "88800000001", FirstName: "Owner", SignupEmail: "owner@example.com"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	target, err := users.Create(ctx, domain.User{AccessHash: 2, Phone: "88800000002", FirstName: "Alice", SignupEmail: "Alice@Example.com"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	privacySvc := privacyapp.NewService(memory.NewPrivacyStore(), contactsStore)
	svc := NewService(contactsStore, users).Configure(WithPrivacyEvaluator(privacySvc))
	return emailContactsFixture{svc: svc, contacts: contactsStore, privacy: privacySvc, owner: owner, target: target}
}

func encodedEmail(t *testing.T, email string) string {
	t.Helper()
	phone, ok := domain.EncodeEmailPhone(email)
	if !ok {
		t.Fatalf("encode %q", email)
	}
	return phone
}

func TestImportContactsByEncodedEmailOnEmailServer(t *testing.T) {
	emailServerForTest(t)
	f := newEmailContactsFixture(t)
	ctx := context.Background()

	res, err := f.svc.ImportContacts(ctx, f.owner.ID, []domain.ContactInput{
		{ClientID: 1, Phone: encodedEmail(t, "alice@example.com")},
		{ClientID: 2, Phone: f.target.Phone, FirstName: "By stand-in"},
		{ClientID: 3, Phone: encodedEmail(t, "nobody@example.com")},
	})
	if err != nil {
		t.Fatalf("ImportContacts: %v", err)
	}
	if len(res.Imported) != 1 || res.Imported[0].UserID != f.target.ID || res.Imported[0].ClientID != 1 {
		t.Fatalf("imported = %+v, want only the encoded email matching target %d", res.Imported, f.target.ID)
	}
	if len(res.Contacts) != 1 {
		t.Fatalf("contacts = %+v, want one", res.Contacts)
	}
	// v2: the row keeps the encoded email the owner found the person by
	// (owner-local fact), and the projected user carries it; never the
	// digits-only stand-in.
	aliceEmail := encodedEmail(t, "alice@example.com")
	if res.Contacts[0].User.Phone != aliceEmail || res.Contacts[0].Phone != aliceEmail {
		t.Fatalf("imported contact phone: row %q user %q, want encoded email %q", res.Contacts[0].Phone, res.Contacts[0].User.Phone, aliceEmail)
	}
	if res.Contacts[0].FirstName != "Alice" {
		t.Fatalf("contact name = %q, want the target's name as fallback", res.Contacts[0].FirstName)
	}
	stored, found, err := f.contacts.Get(ctx, f.owner.ID, f.target.ID)
	if err != nil || !found || stored.Phone != aliceEmail {
		t.Fatalf("stored contact = %+v found=%v err=%v, want the encoded email as owner-local phone", stored, found, err)
	}
}

func TestImportContactsByEmailHonoursFindByEmailPrivacy(t *testing.T) {
	emailServerForTest(t)
	f := newEmailContactsFixture(t)
	ctx := context.Background()
	if _, err := f.privacy.SetRules(ctx, f.target.ID, domain.PrivacyKeyAddedByPhone, []domain.PrivacyRule{{Kind: domain.PrivacyRuleAllowContacts}}); err != nil {
		t.Fatalf("set AddedByPhone: %v", err)
	}
	res, err := f.svc.ImportContacts(ctx, f.owner.ID, []domain.ContactInput{{ClientID: 1, Phone: encodedEmail(t, "alice@example.com")}})
	if err != nil {
		t.Fatalf("ImportContacts: %v", err)
	}
	if len(res.Imported) != 0 || len(res.Contacts) != 0 {
		t.Fatalf("hidden user found by email: %+v", res)
	}
}

func TestImportContactsPhoneServerIgnoresIdentityRules(t *testing.T) {
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindPhone})
	defer restore()
	f := newEmailContactsFixture(t)
	res, err := f.svc.ImportContacts(context.Background(), f.owner.ID, []domain.ContactInput{{ClientID: 1, Phone: f.target.Phone, FirstName: "Alice"}})
	if err != nil {
		t.Fatalf("ImportContacts: %v", err)
	}
	if len(res.Imported) != 1 || res.Contacts[0].Phone != f.target.Phone {
		t.Fatalf("phone server import = %+v, want the stock phone match", res)
	}
}

func TestEmailServerContactsNeverShareOrSearchPhones(t *testing.T) {
	emailServerForTest(t)
	f := newEmailContactsFixture(t)
	ctx := context.Background()

	search, err := f.svc.Search(ctx, f.owner.ID, "888", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(search.MyResults)+len(search.Results) != 0 {
		t.Fatalf("search by stand-in prefix matched: %+v", search)
	}

	// target adds owner; owner's peer settings must not offer sharing a phone.
	if _, err := f.svc.AddContact(ctx, f.target.ID, domain.ContactInput{ContactUserID: f.owner.ID, FirstName: "Owner", Phone: f.owner.Phone, AddPhonePrivacyException: true}); err != nil {
		t.Fatalf("AddContact: %v", err)
	}
	row, found, err := f.contacts.Get(ctx, f.target.ID, f.owner.ID)
	if err != nil || !found || row.Phone != "" {
		t.Fatalf("AddContact stored phone %q (found=%v err=%v), want none", row.Phone, found, err)
	}
	if _, err := f.svc.AddContact(ctx, f.owner.ID, domain.ContactInput{ContactUserID: f.target.ID, FirstName: "Alice"}); err != nil {
		t.Fatalf("owner AddContact: %v", err)
	}
	settings, err := f.svc.GetPeerSettings(ctx, f.owner.ID, domain.Peer{Type: domain.PeerTypeUser, ID: f.target.ID})
	if err != nil {
		t.Fatalf("GetPeerSettings: %v", err)
	}
	if settings.ShareContact || settings.NeedContactsException {
		t.Fatalf("peer settings = %+v, want no phone sharing offered", settings)
	}
}

func TestEmailServerAcceptContactWritesNoPhone(t *testing.T) {
	emailServerForTest(t)
	f := newEmailContactsFixture(t)
	ctx := context.Background()
	// owner holds a one-way contact row for target; acceptContact writes the
	// reciprocal row into target's list.
	if _, err := f.contacts.Upsert(ctx, f.owner.ID, domain.ContactInput{ContactUserID: f.target.ID, FirstName: "Alice"}); err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	if _, err := f.svc.AcceptContact(ctx, f.owner.ID, f.target.ID); err != nil {
		t.Fatalf("AcceptContact: %v", err)
	}
	reverse, found, err := f.contacts.Get(ctx, f.target.ID, f.owner.ID)
	if err != nil || !found {
		t.Fatalf("reverse contact found=%v err=%v", found, err)
	}
	if reverse.Phone != "" {
		t.Fatalf("acceptContact wrote the accepter's stand-in %q into the other user's contact row", reverse.Phone)
	}
}

func searchHasUser(res domain.UserSearchResult, id int64) bool {
	for _, u := range res.MyResults {
		if u.ID == id {
			return true
		}
	}
	for _, u := range res.Results {
		if u.ID == id {
			return true
		}
	}
	return false
}

// TestFindByEmailNobodyHidesEvenFromTargetsContacts: "Find me by email" =
// Nobody (added_by_phone disallow_all) hides the account from a full-email
// contacts.search and from importContacts for every searcher, including people
// the target has in its own contacts. My Contacts sent as allow_contacts plus
// disallow_all (iOS) lets only the target's contacts in. The one exception is
// a searcher whose own contact row already holds that email.
func TestFindByEmailNobodyHidesEvenFromTargetsContacts(t *testing.T) {
	emailServerForTest(t)
	f := newEmailContactsFixture(t)
	ctx := context.Background()
	found := func() bool {
		t.Helper()
		res, err := f.svc.Search(ctx, f.owner.ID, "alice@example.com", 10)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		return searchHasUser(res, f.target.ID)
	}
	setRules := func(rules ...domain.PrivacyRule) {
		t.Helper()
		if _, err := f.privacy.SetRules(ctx, f.target.ID, domain.PrivacyKeyAddedByPhone, rules); err != nil {
			t.Fatalf("set AddedByPhone: %v", err)
		}
	}

	setRules(domain.PrivacyRule{Kind: domain.PrivacyRuleAllowContacts}, domain.PrivacyRule{Kind: domain.PrivacyRuleDisallowAll})
	if found() {
		t.Fatal("My Contacts: a stranger found the account by email")
	}
	// The target adds the searcher: now a contact of the target.
	if _, err := f.contacts.Upsert(ctx, f.target.ID, domain.ContactInput{ContactUserID: f.owner.ID, FirstName: "Owner"}); err != nil {
		t.Fatalf("target adds owner: %v", err)
	}
	if !found() {
		t.Fatal("My Contacts: the target's contact did not find the account by email")
	}

	setRules(domain.PrivacyRule{Kind: domain.PrivacyRuleDisallowAll})
	if found() {
		t.Fatal("Nobody: the target's contact found the account by email search")
	}
	res, err := f.svc.ImportContacts(ctx, f.owner.ID, []domain.ContactInput{{ClientID: 1, Phone: encodedEmail(t, "alice@example.com")}})
	if err != nil {
		t.Fatalf("ImportContacts: %v", err)
	}
	if len(res.Imported) != 0 || len(res.Contacts) != 0 {
		t.Fatalf("Nobody: imported by email: %+v", res)
	}

	// A searcher who already saved the person under this email keeps finding
	// them (the saved email is the searcher's own fact).
	if _, err := f.contacts.Upsert(ctx, f.owner.ID, domain.ContactInput{ContactUserID: f.target.ID, FirstName: "Alice", Phone: encodedEmail(t, "alice@example.com")}); err != nil {
		t.Fatalf("owner saves target: %v", err)
	}
	if !found() {
		t.Fatal("Nobody: the searcher's own contact row with this email lost the match")
	}
}
