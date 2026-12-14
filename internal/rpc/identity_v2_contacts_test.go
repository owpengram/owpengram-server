package rpc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appcontacts "telesrv/internal/app/contacts"
	appprivacy "telesrv/internal/app/privacy"
	"telesrv/internal/app/userprojection"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// exclusionTrackingUpdates records which session every peer_settings and
// contacts_reset event excluded from live delivery.
type exclusionTrackingUpdates struct {
	*captureUpdates
	peerSettingsExcluded  []int64
	contactsResetExcluded []int64
}

func (s *exclusionTrackingUpdates) RecordPeerSettings(ctx context.Context, authKeyID [8]byte, userID int64, peer domain.Peer, settings domain.PeerSettings, excludeAuthKeyID [8]byte, excludeSessionID int64) (domain.UpdateEvent, domain.UpdateState, error) {
	s.peerSettingsExcluded = append(s.peerSettingsExcluded, excludeSessionID)
	return s.captureUpdates.RecordPeerSettings(ctx, authKeyID, userID, peer, settings, excludeAuthKeyID, excludeSessionID)
}

func (s *exclusionTrackingUpdates) RecordContactsReset(ctx context.Context, authKeyID [8]byte, userID int64, excludeAuthKeyID [8]byte, excludeSessionID int64) (domain.UpdateEvent, domain.UpdateState, error) {
	s.contactsResetExcluded = append(s.contactsResetExcluded, excludeSessionID)
	return s.captureUpdates.RecordContactsReset(ctx, authKeyID, userID, excludeAuthKeyID, excludeSessionID)
}

type emailIdentityV2Fixture struct {
	r        *Router
	users    *memory.UserStore
	raw      *memory.ContactStore
	cached   *userprojection.CachedContactStore
	privacy  *appprivacy.Service
	updates  *exclusionTrackingUpdates
	usersSvc *appusers.Service
	a, b, c  domain.User
	bEmail   string // encoded email of b
}

const identityV2SessionID = 4242

func newEmailIdentityV2Fixture(t *testing.T) *emailIdentityV2Fixture {
	t.Helper()
	emailIdentityForRPCTest(t)
	ctx := context.Background()
	f := &emailIdentityV2Fixture{users: memory.NewUserStore(), raw: memory.NewContactStore()}
	t.Cleanup(userprojection.SetSignupEmailSourceForTest(f.users))
	var err error
	f.a, err = f.users.Create(ctx, domain.User{AccessHash: 11, Phone: "88800000201", FirstName: "onysd", Username: "onysd", SignupEmail: "owner@example.com"})
	if err != nil {
		t.Fatalf("create a: %v", err)
	}
	f.b, err = f.users.Create(ctx, domain.User{AccessHash: 12, Phone: "88800000200", FirstName: "notonysd", Username: "notonysd", SignupEmail: "Not.Onysd@Example.com"})
	if err != nil {
		t.Fatalf("create b: %v", err)
	}
	f.c, err = f.users.Create(ctx, domain.User{AccessHash: 13, Phone: "88800000203", FirstName: "Stranger", SignupEmail: "stranger@example.com"})
	if err != nil {
		t.Fatalf("create c: %v", err)
	}
	f.bEmail, _ = domain.EncodeEmailPhone("not.onysd@example.com")
	f.cached = userprojection.NewCachedContactStore(f.raw, time.Hour)
	f.privacy = appprivacy.NewService(memory.NewPrivacyStore(), f.cached)
	contactsSvc := appcontacts.NewService(f.cached, f.users).Configure(appcontacts.WithPrivacyEvaluator(f.privacy))
	f.usersSvc = appusers.NewService(f.users, appusers.WithContactStore(f.cached), appusers.WithPrivacyEvaluator(f.privacy))
	f.updates = &exclusionTrackingUpdates{captureUpdates: &captureUpdates{reliableDispatch: true, state: domain.UpdateState{Pts: 10, Date: 1700000000}}}
	f.r = New(Config{}, Deps{
		Users:    f.usersSvc,
		Contacts: contactsSvc,
		Privacy:  f.privacy,
		Updates:  f.updates,
		Sessions: &captureSessions{},
	}, zaptest.NewLogger(t), clock.System)
	return f
}

func (f *emailIdentityV2Fixture) ctx(u domain.User) context.Context {
	ctx := WithUserID(context.Background(), u.ID)
	ctx = WithAuthKeyID(ctx, [8]byte{byte(u.ID), 1})
	return WithSessionID(ctx, identityV2SessionID)
}

func (f *emailIdentityV2Fixture) inputB() *tg.InputUser {
	return &tg.InputUser{UserID: f.b.ID, AccessHash: f.b.AccessHash}
}

func identityV2User(t *testing.T, label string, users []tg.UserClass, id int64) *tg.User {
	t.Helper()
	for _, item := range users {
		if u, ok := item.(*tg.User); ok && u.ID == id {
			return u
		}
	}
	t.Fatalf("%s: user %d missing from %+v", label, id, users)
	return nil
}

// assertNoStandIns fails if any peer in users carries a digits-only phone.
func assertNoStandIns(t *testing.T, label string, viewerID int64, users []tg.UserClass) {
	t.Helper()
	for _, item := range users {
		u, ok := item.(*tg.User)
		if !ok || u.ID == viewerID || u.Phone == "" {
			continue
		}
		if !domain.IsEmailSignupPhone(u.Phone) {
			t.Fatalf("%s: user %d carries stand-in phone %q", label, u.ID, u.Phone)
		}
	}
}

func (f *emailIdentityV2Fixture) setPrivacy(t *testing.T, owner domain.User, key tg.InputPrivacyKeyClass, rule tg.InputPrivacyRuleClass) {
	t.Helper()
	if _, err := f.r.onAccountSetPrivacy(f.ctx(owner), &tg.AccountSetPrivacyRequest{Key: key, Rules: []tg.InputPrivacyRuleClass{rule}}); err != nil {
		t.Fatalf("account.setPrivacy: %v", err)
	}
}

func (f *emailIdentityV2Fixture) contactsOf(t *testing.T, viewer domain.User, hash int64) *tg.ContactsContacts {
	t.Helper()
	got, err := f.r.onContactsGetContacts(f.ctx(viewer), hash)
	if err != nil {
		t.Fatalf("contacts.getContacts(%d): %v", hash, err)
	}
	list, ok := got.(*tg.ContactsContacts)
	if !ok {
		t.Fatalf("contacts.getContacts(%d) = %T, want the full list", hash, got)
	}
	assertNoStandIns(t, "getContacts", viewer.ID, list.Users)
	return list
}

func listHasContact(list *tg.ContactsContacts, id int64) bool {
	for _, c := range list.Contacts {
		if c.UserID == id {
			return true
		}
	}
	return false
}

func (f *emailIdentityV2Fixture) fullUser(t *testing.T, viewer domain.User) *tg.User {
	t.Helper()
	full, err := f.r.onUsersGetFullUser(f.ctx(viewer), f.inputB())
	if err != nil {
		t.Fatalf("users.getFullUser: %v", err)
	}
	assertNoStandIns(t, "getFullUser", viewer.ID, full.Users)
	return identityV2User(t, "getFullUser", full.Users, f.b.ID)
}

func (f *emailIdentityV2Fixture) search(t *testing.T, viewer domain.User, q string) *tg.ContactsFound {
	t.Helper()
	found, err := f.r.onContactsSearch(f.ctx(viewer), &tg.ContactsSearchRequest{Q: q, Limit: 20})
	if err != nil {
		t.Fatalf("contacts.search(%q): %v", q, err)
	}
	assertNoStandIns(t, "contacts.search "+q, viewer.ID, found.Users)
	return found
}

func peersHave(peers []tg.PeerClass, id int64) bool {
	for _, p := range peers {
		if u, ok := p.(*tg.PeerUser); ok && u.UserID == id {
			return true
		}
	}
	return false
}

func (f *emailIdentityV2Fixture) importByEmail(t *testing.T, viewer domain.User, email, name string) *tg.ContactsImportedContacts {
	t.Helper()
	encoded, ok := domain.EncodeEmailPhone(email)
	if !ok {
		t.Fatalf("encode %q", email)
	}
	res, err := f.r.onContactsImportContacts(f.ctx(viewer), []tg.InputPhoneContact{{ClientID: 1, Phone: encoded, FirstName: name}})
	if err != nil {
		t.Fatalf("contacts.importContacts(%q): %v", email, err)
	}
	assertNoStandIns(t, "importContacts", viewer.ID, res.Users)
	return res
}

func (f *emailIdentityV2Fixture) deleteB(t *testing.T) *tg.User {
	t.Helper()
	out, err := f.r.onContactsDeleteContacts(f.ctx(f.a), []tg.InputUserClass{f.inputB()})
	if err != nil {
		t.Fatalf("contacts.deleteContacts: %v", err)
	}
	updates := out.(*tg.Updates)
	assertNoStandIns(t, "deleteContacts", f.a.ID, updates.Users)
	return identityV2User(t, "deleteContacts", updates.Users, f.b.ID)
}

// TestEmailIdentityV2AddByEmailLifecycle reproduces the owner's prod session
// (two accounts, add by email, delete, re-add) end to end through the RPC
// handlers with the real contacts/users/privacy services and the shared
// contact read-model cache.
func TestEmailIdentityV2AddByEmailLifecycle(t *testing.T) {
	f := newEmailIdentityV2Fixture(t)

	// 1. A adds B by email (Android NewContactBottomSheet: importContacts).
	imported := f.importByEmail(t, f.a, "Not.Onysd@example.com", "Kskak")
	if len(imported.Imported) != 1 || imported.Imported[0].UserID != f.b.ID {
		t.Fatalf("imported = %+v, want b", imported.Imported)
	}
	ub := identityV2User(t, "importContacts", imported.Users, f.b.ID)
	if !ub.Contact || ub.MutualContact || ub.FirstName != "Kskak" || ub.Phone != f.bEmail {
		t.Fatalf("imported user = contact %v mutual %v name %q phone %q, want contact, local name, encoded email %q", ub.Contact, ub.MutualContact, ub.FirstName, ub.Phone, f.bEmail)
	}
	// The importing session gets updatePeerSettings (Android builds its
	// contact list from it); contactsReset still skips it.
	if len(f.updates.peerSettingsExcluded) != 1 || f.updates.peerSettingsExcluded[0] != 0 {
		t.Fatalf("import peer_settings exclusions = %v, want one event delivered to every session", f.updates.peerSettingsExcluded)
	}
	if len(f.updates.contactsResetExcluded) != 1 || f.updates.contactsResetExcluded[0] != identityV2SessionID {
		t.Fatalf("import contacts_reset exclusions = %v, want the importing session excluded", f.updates.contactsResetExcluded)
	}

	// 2. Contacts list (fresh and with a stale client hash), full user, sparse
	// (outbox) projection: all carry the owner-local email and name.
	for _, hash := range []int64{0, 987654321} {
		list := f.contactsOf(t, f.a, hash)
		if !listHasContact(list, f.b.ID) {
			t.Fatalf("getContacts(%d) misses b: %+v", hash, list.Contacts)
		}
		u := identityV2User(t, "getContacts", list.Users, f.b.ID)
		if u.Phone != f.bEmail || u.FirstName != "Kskak" || !u.Contact {
			t.Fatalf("getContacts(%d) b = phone %q name %q contact %v", hash, u.Phone, u.FirstName, u.Contact)
		}
	}
	if u := f.fullUser(t, f.a); u.Phone != f.bEmail || u.FirstName != "Kskak" || !u.Contact {
		t.Fatalf("getFullUser b = phone %q name %q contact %v", u.Phone, u.FirstName, u.Contact)
	}
	sparse, err := f.usersSvc.ByIDsForViewerUserIDs(context.Background(), map[int64][]int64{f.a.ID: {f.b.ID}, f.c.ID: {f.b.ID}})
	if err != nil {
		t.Fatalf("sparse projection: %v", err)
	}
	if got := sparse[f.a.ID]; len(got) != 1 || got[0].Phone != f.bEmail {
		t.Fatalf("sparse projection for a = %+v, want the encoded email", got)
	}
	if got := sparse[f.c.ID]; len(got) != 1 || got[0].Phone != "" {
		t.Fatalf("sparse projection for c = %+v, want no phone (b's email privacy is nobody)", got)
	}

	// 3. contacts.search by name / username, 1-2 character queries (no
	// QUERY_TOO_SHORT) and full email. Matching the owner-local name is the
	// SQL's job (memory stores don't keep contact names in users):
	// TestContactsAddByEmailPostgres covers it.
	for _, q := range []string{"notonysd", "not", "no", "n", "Not.Onysd@Example.com"} {
		found := f.search(t, f.a, q)
		// The memory store doesn't split my_results (postgres does).
		if !peersHave(found.MyResults, f.b.ID) && !peersHave(found.Results, f.b.ID) {
			t.Fatalf("search %q: results %+v / %+v miss b", q, found.MyResults, found.Results)
		}
		if u := identityV2User(t, "search "+q, found.Users, f.b.ID); u.FirstName != "Kskak" || !u.Contact || u.Phone != f.bEmail {
			t.Fatalf("search %q user = name %q contact %v phone %q", q, u.FirstName, u.Contact, u.Phone)
		}
	}
	// A short query never reaches beyond the viewer's own contacts.
	if found := f.search(t, f.c, "no"); len(found.Results) != 0 || len(found.MyResults) != 0 {
		t.Fatalf("short query returned global results: %+v", found)
	}
	// A stranger finds b by full email (find-by-email is everybody by
	// default) and the result carries the typed email; partial emails never
	// match.
	found := f.search(t, f.c, "not.onysd@example.com")
	if !peersHave(found.Results, f.b.ID) {
		t.Fatalf("stranger email search: %+v", found.Results)
	}
	if u := identityV2User(t, "stranger search", found.Users, f.b.ID); u.Phone != f.bEmail || u.Contact {
		t.Fatalf("stranger email search user = phone %q contact %v", u.Phone, u.Contact)
	}
	if found := f.search(t, f.c, "not.onysd@example"); peersHave(found.Results, f.b.ID) || peersHave(found.MyResults, f.b.ID) {
		t.Fatalf("partial email matched: %+v", found)
	}

	// 4. B: "who can find me by email" = nobody. Strangers lose every way
	// in; A, who holds the email in its contact row, still finds b.
	f.setPrivacy(t, f.b, &tg.InputPrivacyKeyAddedByPhone{}, &tg.InputPrivacyValueDisallowAll{})
	if found := f.search(t, f.c, "not.onysd@example.com"); peersHave(found.Results, f.b.ID) {
		t.Fatalf("hidden user found by email search: %+v", found.Results)
	}
	if res := f.importByEmail(t, f.c, "not.onysd@example.com", "X"); len(res.Imported) != 0 || len(res.Users) != 0 {
		t.Fatalf("hidden user imported by email: %+v", res)
	}
	if _, err := f.r.onContactsResolvePhone(f.ctx(f.c), f.bEmail); err == nil || !strings.Contains(err.Error(), "PHONE_NOT_OCCUPIED") {
		t.Fatalf("resolvePhone of hidden user err = %v, want PHONE_NOT_OCCUPIED", err)
	}
	if found := f.search(t, f.a, "not.onysd@example.com"); !peersHave(found.MyResults, f.b.ID) && !peersHave(found.Results, f.b.ID) {
		t.Fatalf("contact holding the email lost the email search: %+v", found)
	}
	f.setPrivacy(t, f.b, &tg.InputPrivacyKeyAddedByPhone{}, &tg.InputPrivacyValueAllowAll{})

	// 5. B: "who can see my email" = everybody. C now sees it (the account's
	// current email), never the stand-in; then nobody again.
	f.setPrivacy(t, f.b, &tg.InputPrivacyKeyPhoneNumber{}, &tg.InputPrivacyValueAllowAll{})
	if u := f.fullUser(t, f.c); u.Phone != f.bEmail {
		t.Fatalf("stranger with email privacy everybody sees phone %q, want %q", u.Phone, f.bEmail)
	}
	got, err := f.r.onUsersGetUsers(f.ctx(f.c), []tg.InputUserClass{f.inputB()})
	if err != nil {
		t.Fatalf("users.getUsers: %v", err)
	}
	assertNoStandIns(t, "getUsers", f.c.ID, got)
	if u := identityV2User(t, "getUsers", got, f.b.ID); u.Phone != f.bEmail {
		t.Fatalf("getUsers phone = %q, want %q", u.Phone, f.bEmail)
	}
	f.setPrivacy(t, f.b, &tg.InputPrivacyKeyPhoneNumber{}, &tg.InputPrivacyValueDisallowAll{})
	if u := f.fullUser(t, f.c); u.Phone != "" {
		t.Fatalf("stranger with email privacy nobody sees phone %q", u.Phone)
	}
	// The owner-local email survives B's privacy change.
	if u := f.fullUser(t, f.a); u.Phone != f.bEmail {
		t.Fatalf("contact lost the owner-local email after a privacy change: %q", u.Phone)
	}

	// 6. A deletes B: the response and every later projection lose the local
	// name, the contact flag and the owner-local email.
	deleted := f.deleteB(t)
	if deleted.Contact || deleted.FirstName != "notonysd" || deleted.Phone != "" {
		t.Fatalf("deleteContacts user = contact %v name %q phone %q, want the account name, not a contact, no email", deleted.Contact, deleted.FirstName, deleted.Phone)
	}
	if list := f.contactsOf(t, f.a, 0); listHasContact(list, f.b.ID) {
		t.Fatalf("deleted contact still listed: %+v", list.Contacts)
	}
	if u := f.fullUser(t, f.a); u.Contact || u.FirstName != "notonysd" || u.Phone != "" {
		t.Fatalf("getFullUser after delete = contact %v name %q phone %q", u.Contact, u.FirstName, u.Phone)
	}
	if found := f.search(t, f.a, "Kskak"); peersHave(found.MyResults, f.b.ID) || peersHave(found.Results, f.b.ID) {
		t.Fatalf("deleted local name still searchable: %+v", found)
	}

	// 7. A types B's email again (Android: resolvePhone while typing): not a
	// contact, the account's own name, and the typed email.
	resolved, err := f.r.onContactsResolvePhone(f.ctx(f.a), f.bEmail)
	if err != nil {
		t.Fatalf("contacts.resolvePhone: %v", err)
	}
	if u := identityV2User(t, "resolvePhone", resolved.Users, f.b.ID); u.Contact || u.FirstName != "notonysd" || u.Phone != f.bEmail {
		t.Fatalf("resolvePhone after delete = contact %v name %q phone %q", u.Contact, u.FirstName, u.Phone)
	}

	// 8. Re-add through resolvePhone -> addContact with the email: stored.
	added, err := f.r.onContactsAddContact(f.ctx(f.a), &tg.ContactsAddContactRequest{ID: f.inputB(), FirstName: "Kskak", Phone: f.bEmail})
	if err != nil {
		t.Fatalf("contacts.addContact: %v", err)
	}
	addedUpdates := added.(*tg.Updates)
	assertNoStandIns(t, "addContact", f.a.ID, addedUpdates.Users)
	if u := identityV2User(t, "addContact", addedUpdates.Users, f.b.ID); !u.Contact || u.FirstName != "Kskak" || u.Phone != f.bEmail {
		t.Fatalf("addContact user = contact %v name %q phone %q", u.Contact, u.FirstName, u.Phone)
	}
	// Edit Contact without echoing the phone keeps the owner-local email.
	if _, err := f.r.onContactsAddContact(f.ctx(f.a), &tg.ContactsAddContactRequest{ID: f.inputB(), FirstName: "Renamed"}); err != nil {
		t.Fatalf("contacts.addContact (edit): %v", err)
	}
	if u := f.fullUser(t, f.a); u.Phone != f.bEmail || u.FirstName != "Renamed" {
		t.Fatalf("edit kept phone %q name %q", u.Phone, u.FirstName)
	}
	// A stand-in or somebody else's email is never stored.
	if _, err := f.r.onContactsAddContact(f.ctx(f.a), &tg.ContactsAddContactRequest{ID: f.inputB(), FirstName: "Renamed", Phone: f.b.Phone}); err != nil {
		t.Fatalf("contacts.addContact (stand-in): %v", err)
	}
	if row, _, _ := f.raw.Get(context.Background(), f.a.ID, f.b.ID); row.Phone != f.bEmail {
		t.Fatalf("stand-in replaced the owner-local email: %q", row.Phone)
	}

	// 9. Delete, then add from the profile (no phone): a contact again, but
	// without the owner-local email (rule 4); b's privacy decides.
	f.deleteB(t)
	if _, err := f.r.onContactsAddContact(f.ctx(f.a), &tg.ContactsAddContactRequest{ID: f.inputB(), FirstName: "Kskak"}); err != nil {
		t.Fatalf("contacts.addContact (profile): %v", err)
	}
	if u := f.fullUser(t, f.a); !u.Contact || u.Phone != "" {
		t.Fatalf("profile add = contact %v phone %q, want contact without email", u.Contact, u.Phone)
	}
	somebodyElse, _ := domain.EncodeEmailPhone("stranger@example.com")
	if _, err := f.r.onContactsAddContact(f.ctx(f.a), &tg.ContactsAddContactRequest{ID: f.inputB(), FirstName: "Kskak", Phone: somebodyElse}); err != nil {
		t.Fatalf("contacts.addContact (other email): %v", err)
	}
	if u := f.fullUser(t, f.a); u.Phone != "" {
		t.Fatalf("another person's email stored for b: %q", u.Phone)
	}

	// 10. Delete and re-import by email: contact again with the email.
	f.deleteB(t)
	again := f.importByEmail(t, f.a, "not.onysd@example.com", "Kskak")
	if u := identityV2User(t, "re-import", again.Users, f.b.ID); !u.Contact || u.FirstName != "Kskak" || u.Phone != f.bEmail {
		t.Fatalf("re-import user = contact %v name %q phone %q", u.Contact, u.FirstName, u.Phone)
	}
	if list := f.contactsOf(t, f.a, 0); !listHasContact(list, f.b.ID) {
		t.Fatalf("re-imported contact missing: %+v", list.Contacts)
	}

	// 11. B adds A back by id: mutual for both, and B (no email of A in its
	// row, A's email privacy nobody) never sees A's stand-in.
	if _, err := f.r.onContactsAddContact(f.ctx(f.b), &tg.ContactsAddContactRequest{ID: &tg.InputUser{UserID: f.a.ID, AccessHash: f.a.AccessHash}, FirstName: "onysd", Phone: f.a.Phone}); err != nil {
		t.Fatalf("b adds a: %v", err)
	}
	listB := f.contactsOf(t, f.b, 0)
	if u := identityV2User(t, "b contacts", listB.Users, f.a.ID); !u.MutualContact || u.Phone != "" {
		t.Fatalf("b sees a = mutual %v phone %q", u.MutualContact, u.Phone)
	}
	if u := identityV2User(t, "a contacts", f.contactsOf(t, f.a, 0).Users, f.b.ID); !u.MutualContact {
		t.Fatalf("a sees b mutual = %v", u.MutualContact)
	}
}

func TestEmailIdentityV2PhoneServerUnchanged(t *testing.T) {
	t.Cleanup(domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindPhone}))
	ctx := context.Background()
	users := memory.NewUserStore()
	t.Cleanup(userprojection.SetSignupEmailSourceForTest(users))
	a, _ := users.Create(ctx, domain.User{AccessHash: 1, Phone: "15550000301", FirstName: "A"})
	b, _ := users.Create(ctx, domain.User{AccessHash: 2, Phone: "15550000302", FirstName: "B", SignupEmail: "b@example.com"})
	contactsStore := memory.NewContactStore()
	privacy := appprivacy.NewService(memory.NewPrivacyStore(), contactsStore)
	updates := &exclusionTrackingUpdates{captureUpdates: &captureUpdates{reliableDispatch: true}}
	r := New(Config{}, Deps{
		Users:    appusers.NewService(users, appusers.WithContactStore(contactsStore), appusers.WithPrivacyEvaluator(privacy)),
		Contacts: appcontacts.NewService(contactsStore, users).Configure(appcontacts.WithPrivacyEvaluator(privacy)),
		Privacy:  privacy,
		Updates:  updates,
	}, zaptest.NewLogger(t), clock.System)
	actx := WithSessionID(WithAuthKeyID(WithUserID(ctx, a.ID), [8]byte{1}), identityV2SessionID)
	res, err := r.onContactsImportContacts(actx, []tg.InputPhoneContact{{ClientID: 1, Phone: "+" + b.Phone, FirstName: "Bee"}})
	if err != nil {
		t.Fatalf("importContacts: %v", err)
	}
	u := identityV2User(t, "phone import", res.Users, b.ID)
	if u.Phone != b.Phone || strings.HasPrefix(u.Phone, "888") {
		t.Fatalf("phone server import phone = %q, want the stock phone", u.Phone)
	}
	if len(updates.peerSettingsExcluded) != 1 || updates.peerSettingsExcluded[0] != identityV2SessionID {
		t.Fatalf("phone server peer_settings exclusions = %v, want the stock exclusion", updates.peerSettingsExcluded)
	}
	full, err := r.onUsersGetFullUser(actx, &tg.InputUser{UserID: b.ID, AccessHash: b.AccessHash})
	if err != nil {
		t.Fatalf("getFullUser: %v", err)
	}
	if got := identityV2User(t, "phone getFullUser", full.Users, b.ID); got.Phone != b.Phone {
		t.Fatalf("phone server getFullUser phone = %q, want the contact's number", got.Phone)
	}
}
