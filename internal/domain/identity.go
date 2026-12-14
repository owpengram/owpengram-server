package domain

import (
	"strings"
	"sync/atomic"
)

// IdentityKind is what identifies a person on this server (see
// release/EMAIL_IDENTITY_CONTRACT.md). It is advertised to clients as the
// owpengram_identity app config key. Code asks "what is this server's
// identity kind", never "is this phone 888", so later kinds (login+password,
// mnemonic) plug in by adding a constant and its HidesPhone answer.
type IdentityKind string

const (
	// IdentityKindPhone is stock Telegram: the phone number is the identity.
	IdentityKindPhone IdentityKind = "phone"
	// IdentityKindEmail: the email is the identity and users.phone is only an
	// MTProto compatibility stand-in (NewEmailSignupDisplayPhone) that must
	// never reach other users, bots or sites.
	IdentityKindEmail IdentityKind = "email"
)

// IdentityKindFor derives the kind from the existing server config: email
// signup enabled means an email server. Auth presets set the same flag, so
// there is no separate setting to keep in sync.
func IdentityKindFor(emailSignupEnabled bool) IdentityKind {
	if emailSignupEnabled {
		return IdentityKindEmail
	}
	return IdentityKindPhone
}

// HidesPhone reports whether users.phone is a stand-in on this kind of server:
// no User object sent to anyone but its owner may carry it, and nothing may
// be found or shared through it.
func (k IdentityKind) HidesPhone() bool {
	return k != "" && k != IdentityKindPhone
}

// UsesEmail reports whether the email is what identifies (and finds) a person.
func (k IdentityKind) UsesEmail() bool {
	return k == IdentityKindEmail
}

// IdentityMethod is the process-wide identity method. It is configured once
// at startup from config (like branding) so every layer — projection, MTProto
// conversion, Bot API, OwpenGram Login — reads the same answer.
type IdentityMethod struct {
	Kind IdentityKind
	// StandInPrefixes are the digit prefixes of stand-in phones
	// (email_signup_phone_prefixes). Only meaningful when Kind.HidesPhone().
	StandInPrefixes []string
}

var currentIdentityMethod atomic.Pointer[IdentityMethod]

// ConfigureIdentityMethod sets the process-wide identity method. Tests that
// change it must restore the previous value (see SetIdentityMethodForTest).
func ConfigureIdentityMethod(identity IdentityMethod) {
	if identity.Kind == "" {
		identity.Kind = IdentityKindPhone
	}
	identity.StandInPrefixes = append([]string(nil), identity.StandInPrefixes...)
	currentIdentityMethod.Store(&identity)
}

// CurrentIdentityMethod returns the configured identity method; an
// unconfigured process (most unit tests) is a phone server.
func CurrentIdentityMethod() IdentityMethod {
	if p := currentIdentityMethod.Load(); p != nil {
		return *p
	}
	return IdentityMethod{Kind: IdentityKindPhone}
}

// ServerHidesPhone is CurrentIdentityMethod().Kind.HidesPhone().
func ServerHidesPhone() bool {
	return CurrentIdentityMethod().Kind.HidesPhone()
}

// SetIdentityMethodForTest sets the identity and returns a func restoring
// the previous one. Callers must not run in parallel with other tests of
// the same package that depend on the identity.
func SetIdentityMethodForTest(identity IdentityMethod) (restore func()) {
	prev := currentIdentityMethod.Load()
	ConfigureIdentityMethod(identity)
	return func() { currentIdentityMethod.Store(prev) }
}

// IsStandInPhone reports whether phone is an identity stand-in on this
// server: the server hides phones and the number's digits start with one of
// the configured stand-in prefixes, or it is an EncodeEmailPhone value.
// Always false on phone servers.
func (id IdentityMethod) IsStandInPhone(phone string) bool {
	if !id.Kind.HidesPhone() {
		return false
	}
	if IsEmailSignupPhone(phone) {
		return true
	}
	digits := PhoneDigits(phone)
	if digits == "" {
		return false
	}
	for _, prefix := range id.StandInPrefixes {
		if prefix != "" && strings.HasPrefix(digits, prefix) {
			return true
		}
	}
	return false
}

// SamePhone compares two phone values by their digits (or, for
// EncodeEmailPhone values, case-insensitively).
func SamePhone(a, b string) bool {
	na, nb := NormalizePhone(a), NormalizePhone(b)
	if na == "" || nb == "" {
		da, db := PhoneDigits(a), PhoneDigits(b)
		return da != "" && da == db
	}
	return na == nb
}
