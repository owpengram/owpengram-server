package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	appcontacts "telesrv/internal/app/contacts"
	appprivacy "telesrv/internal/app/privacy"
	"telesrv/internal/app/userprojection"
	"telesrv/internal/domain"
)

// TestContactsAddByEmailPostgres runs the email-server add-by-email cycle
// (EMAIL_IDENTITY_CONTRACT v2) on the real schema: the owner-local encoded
// email fits contacts.contact_phone (wider than the 32 chars sized for
// phones), partial contact/search rows get the account email filled in,
// search matches the local name, a full email and nothing after a delete.
func TestContactsAddByEmailPostgres(t *testing.T) {
	pool := testPool(t)
	t.Cleanup(domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindEmail, StandInPrefixes: []string{"888"}}))
	ctx := context.Background()
	users := NewUserStore(pool)
	t.Cleanup(userprojection.SetSignupEmailSourceForTest(users))
	suffix := time.Now().UnixNano() % 1_000_000_000

	owner, err := users.Create(ctx, domain.User{AccessHash: 1, Phone: fmt.Sprintf("8881%d", suffix), FirstName: "onysd", SignupEmail: fmt.Sprintf("owner%d@example.com", suffix)})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	// Long enough that the encoded form exceeds the old 32-char column.
	email := fmt.Sprintf("not.onysd.long.address.%d@example-domain.com", suffix)
	target, err := users.Create(ctx, domain.User{AccessHash: 2, Phone: fmt.Sprintf("8882%d", suffix), FirstName: fmt.Sprintf("notonysd%d", suffix), SignupEmail: email})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	stranger, err := users.Create(ctx, domain.User{AccessHash: 3, Phone: fmt.Sprintf("8883%d", suffix), FirstName: "Stranger", SignupEmail: fmt.Sprintf("stranger%d@example.com", suffix)})
	if err != nil {
		t.Fatalf("create stranger: %v", err)
	}
	ids := []int64{owner.ID, target.ID, stranger.ID}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, "DELETE FROM contacts WHERE user_id = ANY($1::bigint[]) OR contact_user_id = ANY($1::bigint[])", ids)
		_, _ = pool.Exec(bg, "DELETE FROM users WHERE id = ANY($1::bigint[])", ids)
	})
	encoded, ok := domain.EncodeEmailPhone(email)
	if !ok || len(encoded) <= 32 {
		t.Fatalf("encoded email %q (ok=%v) must be longer than 32 chars for this test", encoded, ok)
	}

	contacts := NewContactStore(pool)
	privacy := appprivacy.NewService(NewPrivacyStore(pool), contacts)
	svc := appcontacts.NewService(contacts, users).Configure(appcontacts.WithPrivacyEvaluator(privacy))
	localName := fmt.Sprintf("Kskak%d", suffix)

	res, err := svc.ImportContacts(ctx, owner.ID, []domain.ContactInput{{ClientID: 7, Phone: encoded, FirstName: localName}})
	if err != nil {
		t.Fatalf("import by email: %v", err)
	}
	if len(res.Contacts) != 1 || res.Contacts[0].User.Phone != encoded || res.Contacts[0].User.FirstName != localName || !res.Contacts[0].User.Contact {
		t.Fatalf("import result = %+v, want the contact with local name and encoded email", res.Contacts)
	}
	row, found, err := contacts.Get(ctx, owner.ID, target.ID)
	if err != nil || !found || row.Phone != encoded {
		t.Fatalf("stored row = %+v found=%v err=%v, want contact_phone = encoded email", row, found, err)
	}

	list, _, err := svc.GetContacts(ctx, owner.ID, 0)
	if err != nil {
		t.Fatalf("get contacts: %v", err)
	}
	if len(list.Contacts) != 1 || list.Contacts[0].User.Phone != encoded {
		t.Fatalf("contact list = %+v, want b with the encoded email", list.Contacts)
	}

	searchHas := func(viewer int64, q string, mine bool) bool {
		t.Helper()
		got, err := svc.Search(ctx, viewer, q, 20)
		if err != nil {
			t.Fatalf("search %q: %v", q, err)
		}
		set := got.Results
		if mine {
			set = got.MyResults
		}
		for _, u := range append(append([]domain.User{}, got.MyResults...), got.Results...) {
			if u.ID != viewer && u.Phone != "" && !domain.IsEmailSignupPhone(u.Phone) {
				t.Fatalf("search %q leaked stand-in %q of %d", q, u.Phone, u.ID)
			}
		}
		for _, u := range set {
			if u.ID == target.ID {
				return true
			}
		}
		return false
	}
	if !searchHas(owner.ID, localName, true) {
		t.Fatalf("search by local name misses the contact")
	}
	if !searchHas(owner.ID, email, true) {
		t.Fatalf("search by full email misses the contact")
	}
	if !searchHas(stranger.ID, email, false) {
		t.Fatalf("stranger search by full email misses b (find-by-email defaults to everybody)")
	}
	if searchHas(stranger.ID, email[:len(email)-4], false) {
		t.Fatalf("partial email matched")
	}

	if _, err := svc.DeleteContacts(ctx, owner.ID, []int64{target.ID}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if searchHas(owner.ID, localName, true) || searchHas(owner.ID, localName, false) {
		t.Fatalf("deleted local name still searchable")
	}
	list, _, err = svc.GetContacts(ctx, owner.ID, 0)
	if err != nil || len(list.Contacts) != 0 {
		t.Fatalf("contacts after delete = %+v err=%v", list.Contacts, err)
	}

	// addContact with the person's email keeps it; another address is dropped.
	added, err := svc.AddContact(ctx, owner.ID, domain.ContactInput{ContactUserID: target.ID, FirstName: localName, Phone: encoded})
	if err != nil || added.User.Phone != encoded {
		t.Fatalf("addContact with email = %+v err=%v", added, err)
	}
}
