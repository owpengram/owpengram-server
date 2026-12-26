package domain

import (
	"strings"
	"testing"
)

// canonicalEmailVectors pin CanonicalEmail. Its SQL twin
// public.owpg_email_canonical is compared with it in the postgres package
// (TestCanonicalEmailMatchesSQL).
var canonicalEmailVectors = []struct{ In, Want string }{
	// Gmail: dots and "+tag" ignored, googlemail.com is gmail.com.
	{"ijox.ut.ic.o.ya51@gmail.com", "ijoxuticoya51@gmail.com"},
	{"ijox.u.t.i.c.oya.5.1@gmail.com", "ijoxuticoya51@gmail.com"},
	{"ijoxuticoya51+x@gmail.com", "ijoxuticoya51@gmail.com"},
	{"  IjoxUticoya51@GMAIL.com ", "ijoxuticoya51@gmail.com"},
	{"ijox.uticoya51+a.b+c@googlemail.com", "ijoxuticoya51@gmail.com"},
	{"a.+b@gmail.com", "a@gmail.com"},
	// A local part that would become empty stays as typed.
	{"+tag@gmail.com", "+tag@gmail.com"},
	{"...@gmail.com", "...@gmail.com"},
	{".+x@googlemail.com", ".+x@gmail.com"},
	// "+tag" providers: tag dropped, dots kept.
	{"first.last+news@outlook.com", "first.last@outlook.com"},
	{"First.Last+x@Hotmail.com", "first.last@hotmail.com"},
	{"a.b+c@live.com", "a.b@live.com"},
	{"a+b@msn.com", "a@msn.com"},
	{"ivan.petrov+shop@yandex.ru", "ivan.petrov@yandex.ru"},
	{"ivan+1@ya.ru", "ivan@ya.ru"},
	{"x+y@yandex.com", "x@yandex.com"},
	{"x+y@yandex.by", "x@yandex.by"},
	{"x+y@yandex.kz", "x@yandex.kz"},
	{"x+y@yandex.ua", "x@yandex.ua"},
	{"p.q+r@proton.me", "p.q@proton.me"},
	{"p+r@protonmail.com", "p@protonmail.com"},
	{"p+r@protonmail.ch", "p@protonmail.ch"},
	{"p+r@pm.me", "p@pm.me"},
	{"j.appleseed+x@icloud.com", "j.appleseed@icloud.com"},
	{"j+x@me.com", "j@me.com"},
	{"j+x@mac.com", "j@mac.com"},
	{"f+x@fastmail.com", "f@fastmail.com"},
	{"f+x@fastmail.fm", "f@fastmail.fm"},
	// Everything else: only case and spaces.
	{"Some.One+x@Example.org", "some.one+x@example.org"},
	{"a.b@gmail.co.uk", "a.b@gmail.co.uk"},
	{"a.b+c@mail.ru", "a.b+c@mail.ru"},
	{"a.b+c@yahoo.com", "a.b+c@yahoo.com"},
	{"a.b@sub.gmail.com", "a.b@sub.gmail.com"},
	// Not an address: only case and spaces.
	{"", ""},
	{"  ", ""},
	{"nobody", "nobody"},
	{"@gmail.com", "@gmail.com"},
	{"a.b@", "a.b@"},
	// The last "@" splits local part and domain.
	{"a.b@c@gmail.com", "ab@c@gmail.com"},
}

func TestCanonicalEmail(t *testing.T) {
	for _, tc := range canonicalEmailVectors {
		if got := CanonicalEmail(tc.In); got != tc.Want {
			t.Errorf("CanonicalEmail(%q) = %q, want %q", tc.In, got, tc.Want)
		}
		// Canonical is a fixed point.
		if again := CanonicalEmail(tc.Want); again != tc.Want && tc.Want != "" {
			t.Errorf("CanonicalEmail(%q) = %q, not idempotent", tc.Want, again)
		}
	}
}

func TestCanonicalEmailSameInbox(t *testing.T) {
	same := [][2]string{
		{"ijox.ut.ic.o.ya51@gmail.com", "ijox.u.t.i.c.oya.5.1@gmail.com"},
		{"ijox.ut.ic.o.ya51@gmail.com", "ijoxuticoya51+x@gmail.com"},
		{"abc@gmail.com", "a.b.c@googlemail.com"},
		{"me@outlook.com", "Me+spam@Outlook.com"},
	}
	for _, p := range same {
		if CanonicalEmail(p[0]) != CanonicalEmail(p[1]) {
			t.Errorf("%q and %q should be one inbox", p[0], p[1])
		}
	}
	different := [][2]string{
		{"abc@gmail.com", "abd@gmail.com"},
		{"a.bc@example.org", "abc@example.org"},
		{"abc+x@example.org", "abc@example.org"},
		{"first.last@outlook.com", "firstlast@outlook.com"},
		{"abc@gmail.com", "abc@outlook.com"},
	}
	for _, p := range different {
		if CanonicalEmail(p[0]) == CanonicalEmail(p[1]) {
			t.Errorf("%q and %q should be different inboxes", p[0], p[1])
		}
	}
}

// Every "+tag" domain has a vector that strips a tag.
func TestCanonicalEmailVectorsCoverEveryPlusDomain(t *testing.T) {
	for _, d := range EmailPlusAliasDomains() {
		found := false
		for _, tc := range canonicalEmailVectors {
			if strings.HasSuffix(tc.Want, "@"+d) && strings.Contains(tc.In, "+") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("no canonicalEmailVectors case strips a +tag on %s", d)
		}
	}
}
