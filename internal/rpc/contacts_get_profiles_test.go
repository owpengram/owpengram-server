package rpc

import (
	"encoding/hex"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
)

// An email-server contact added by user id with an empty phone, whose owner
// hides the email (phone_number privacy = nobody), must come back from
// contacts.getContacts on every wire profile, Android's 237 included.
func TestContactsGetContactsHiddenEmailContactEveryProfile(t *testing.T) {
	f := newEmailIdentityV2Fixture(t)
	f.setPrivacy(t, f.b, &tg.InputPrivacyKeyPhoneNumber{}, &tg.InputPrivacyValueDisallowAll{})
	if _, err := f.r.onContactsAddContact(f.ctx(f.a), &tg.ContactsAddContactRequest{ID: f.inputB(), FirstName: "notonysd"}); err != nil {
		t.Fatalf("contacts.addContact: %v", err)
	}
	got, err := f.r.onContactsGetContacts(f.ctx(f.a), 0)
	if err != nil {
		t.Fatalf("contacts.getContacts: %v", err)
	}
	list, ok := got.(*tg.ContactsContacts)
	if !ok {
		t.Fatalf("contacts.getContacts = %T", got)
	}
	if len(list.Contacts) != 1 || list.Contacts[0].UserID != f.b.ID {
		t.Fatalf("contacts.getContacts = %+v, want the hidden-email contact", list.Contacts)
	}
	var wires [][]byte
	for _, profile := range []tlprofile.Profile{tlprofile.Profile(236), tlprofile.ProfileCanonical} {
		var buf bin.Buffer
		if err := tlprofile.EncodeObject(profile, list, &buf); err != nil {
			t.Fatalf("profile %d encode: %v", profile, err)
		}
		decoded, err := tlprofile.DecodeObject(profile, &bin.Buffer{Buf: append([]byte(nil), buf.Buf...)}, tlprofile.Limits{})
		if err != nil {
			t.Fatalf("profile %d decode: %v", profile, err)
		}
		back, ok := decoded.(*tg.ContactsContacts)
		if !ok {
			t.Fatalf("profile %d decoded %T", profile, decoded)
		}
		if len(back.Contacts) != 1 || back.Contacts[0].UserID != f.b.ID {
			t.Fatalf("profile %d contacts = %+v", profile, back.Contacts)
		}
		identityV2User(t, "decoded", back.Users, f.b.ID)
		wires = append(wires, append([]byte(nil), buf.Buf...))
	}
	// contacts.contacts, contact and user#b1b8cc83 did not change between
	// Layers 236 and 237: Android (237) and iOS (236) must get the same bytes.
	if hex.EncodeToString(wires[0]) != hex.EncodeToString(wires[1]) {
		t.Fatalf("profile 236 and 237 wire differ:\n%x\n%x", wires[0], wires[1])
	}
}
