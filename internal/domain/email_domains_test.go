package domain

import "testing"

func TestEmailDomainAllowlist(t *testing.T) {
	off := NewEmailDomainAllowlist(nil)
	if off.Enabled() || !off.Allows("anyone@anything.example") {
		t.Fatal("empty allowlist must allow every address")
	}
	a := NewEmailDomainAllowlist([]string{"Gmail.com", "@proton.me", " ", "outlook.com."})
	for email, want := range map[string]bool{
		"alice@gmail.com":          true,
		"Alice@GMAIL.COM":          true,
		" bob@proton.me ":          true,
		"carol@outlook.com":        true,
		"carol@outlook.com.":       true,
		"eve@mail.gmail.com":       false,
		"eve@gmail.com.evil.test":  false,
		"eve@notgmail.com":         false,
		"eve@tempmail.example":     false,
		"no-at-sign":               false,
		"trailing@":                false,
		"weird@x@gmail.com":        true,
		"weird@gmail.com@evil.org": false,
	} {
		if got := a.Allows(email); got != want {
			t.Errorf("Allows(%q) = %v, want %v", email, got, want)
		}
	}
}
