package domain

import (
	"strings"
	"testing"
)

func TestIdentityKindFromEmailSignup(t *testing.T) {
	if IdentityKindFor(true) != IdentityKindEmail || !IdentityKindEmail.HidesPhone() || !IdentityKindEmail.UsesEmail() {
		t.Fatal("email signup must be an email server that hides phones")
	}
	if IdentityKindFor(false) != IdentityKindPhone || IdentityKindPhone.HidesPhone() {
		t.Fatal("phone server must not hide phones")
	}
}

func TestIsStandInPhone(t *testing.T) {
	email := IdentityMethod{Kind: IdentityKindEmail, StandInPrefixes: []string{"888", "777"}}
	encoded, _ := EncodeEmailPhone("a@b.c")
	for _, phone := range []string{"88812345678", "+888 1234 5678", "77712345678", encoded} {
		if !email.IsStandInPhone(phone) {
			t.Errorf("IsStandInPhone(%q) = false on email server", phone)
		}
	}
	for _, phone := range []string{"", "15551234567", "+44 20 7946 0000"} {
		if email.IsStandInPhone(phone) {
			t.Errorf("IsStandInPhone(%q) = true", phone)
		}
	}
	phone := IdentityMethod{Kind: IdentityKindPhone, StandInPrefixes: []string{"888"}}
	if phone.IsStandInPhone("88812345678") {
		t.Error("phone server treats 888 numbers as stand-ins")
	}
}

func TestIdentityVcardHelpers(t *testing.T) {
	vcard := OwnIdentityVcard("Ann; Jr", "Lee", "Ann@Example.com")
	if got := VcardEmail(vcard); got != "ann@example.com" {
		t.Fatalf("VcardEmail = %q (vcard %q)", got, vcard)
	}
	if !strings.Contains(vcard, "N:Lee;Ann\\; Jr;;;") || strings.Contains(vcard, "TEL") {
		t.Fatalf("own vcard = %q", vcard)
	}
	identity := IdentityMethod{Kind: IdentityKindEmail, StandInPrefixes: []string{"888"}}
	in := "BEGIN:VCARD\nVERSION:3.0\nFN:Bob\nTEL;TYPE=CELL:+888 1234 5678\nitem2.TEL:+15551234567\nEND:VCARD"
	out := identity.StripStandInVcardPhones(in)
	if strings.Contains(out, "888") || !strings.Contains(out, "+15551234567") || !strings.Contains(out, "FN:Bob") {
		t.Fatalf("StripStandInVcardPhones = %q", out)
	}
	if got := (IdentityMethod{Kind: IdentityKindPhone}).StripStandInVcardPhones(in); got != in {
		t.Fatalf("phone server changed the vcard: %q", got)
	}
}
