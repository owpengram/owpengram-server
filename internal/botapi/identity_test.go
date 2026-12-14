package botapi

import (
	"testing"

	"telesrv/internal/domain"
)

func identityContactMessage(contact domain.MessageContact) domain.Message {
	return domain.Message{
		ID:   7,
		Date: 1700000000,
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 101},
		From: domain.Peer{Type: domain.PeerTypeUser, ID: 101},
		Media: &domain.MessageMedia{
			Kind:    domain.MessageMediaKindContact,
			Contact: &contact,
		},
	}
}

func apiContactOf(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	contact, ok := out["contact"].(map[string]any)
	if !ok {
		t.Fatalf("message has no contact: %#v", out)
	}
	return contact
}

func TestBotAPIContactOwnShareCarriesEmailOnEmailServer(t *testing.T) {
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindEmail, StandInPrefixes: []string{"888"}})
	defer restore()
	users := []domain.User{{ID: 101, FirstName: "Ann"}}

	own := apiContactOf(t, apiMessage(identityContactMessage(domain.MessageContact{
		FirstName: "Ann", UserID: 101, Vcard: domain.OwnIdentityVcard("Ann", "", "ann@example.com"),
	}), users))
	if own["phone_number"] != "" || own["user_id"] != int64(101) || own["email"] != "ann@example.com" {
		t.Fatalf("own share contact = %#v, want phone \"\", user_id 101, email", own)
	}

	// Someone else's card (stored with a stand-in by an old client): no phone,
	// and never an email field, even if the vcard has one.
	other := apiContactOf(t, apiMessage(identityContactMessage(domain.MessageContact{
		PhoneNumber: "88800000102", FirstName: "Bob", UserID: 102,
		Vcard: "BEGIN:VCARD\nTEL:88800000102\nEMAIL:bob@example.com\nEND:VCARD",
	}), users))
	if other["phone_number"] != "" {
		t.Fatalf("other contact phone = %#v, want blank", other["phone_number"])
	}
	if _, has := other["email"]; has {
		t.Fatalf("other contact got an email field: %#v", other)
	}
}

func TestBotAPIContactPhoneServerUnchanged(t *testing.T) {
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindPhone})
	defer restore()
	contact := apiContactOf(t, apiMessage(identityContactMessage(domain.MessageContact{
		PhoneNumber: "15551234567", FirstName: "Ann", UserID: 101, Vcard: "BEGIN:VCARD\nEMAIL:ann@example.com\nEND:VCARD",
	}), []domain.User{{ID: 101, FirstName: "Ann"}}))
	if contact["phone_number"] != "15551234567" {
		t.Fatalf("phone server contact phone = %#v", contact["phone_number"])
	}
	if _, has := contact["email"]; has {
		t.Fatalf("phone server contact got an email field: %#v", contact)
	}
}
