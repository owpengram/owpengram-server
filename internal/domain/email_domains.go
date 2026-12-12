package domain

import "strings"

// EmailDomainAllowlist is the set of email domains new email identities may
// use (config TELESRV_EMAIL_ALLOWED_DOMAINS): signing up with an email and
// binding/changing a login email. It is an anti-abuse gate against throwaway
// and self-hosted mail domains, so matching is deliberately strict -- the
// lowercased part after the last "@" must equal a listed domain exactly;
// subdomains of a listed domain do not match.
//
// A nil/empty allowlist means the feature is off and every domain is
// allowed. Existing accounts are never re-checked: the gate applies only
// where a new address is accepted.
type EmailDomainAllowlist map[string]bool

// NewEmailDomainAllowlist builds an allowlist from config entries. Entries
// are trimmed, lowercased and may carry a leading "@" or a trailing ".";
// empty entries are dropped.
func NewEmailDomainAllowlist(domains []string) EmailDomainAllowlist {
	set := make(EmailDomainAllowlist, len(domains))
	for _, d := range domains {
		if d = NormalizeEmailDomain(d); d != "" {
			set[d] = true
		}
	}
	return set
}

// NormalizeEmailDomain lowercases a domain and strips surrounding spaces, a
// leading "@" and a trailing "." (fully-qualified form).
func NormalizeEmailDomain(d string) string {
	d = strings.ToLower(strings.TrimSpace(d))
	d = strings.TrimPrefix(d, "@")
	d = strings.TrimSuffix(d, ".")
	return d
}

// Enabled reports whether the allowlist restricts anything.
func (a EmailDomainAllowlist) Enabled() bool { return len(a) > 0 }

// Allows reports whether email's domain is allowed. With the allowlist off
// every address is allowed (syntax is validated elsewhere); with it on an
// address without a domain part is refused.
func (a EmailDomainAllowlist) Allows(email string) bool {
	if len(a) == 0 {
		return true
	}
	email = strings.TrimSpace(email)
	at := strings.LastIndex(email, "@")
	if at < 0 || at == len(email)-1 {
		return false
	}
	return a[NormalizeEmailDomain(email[at+1:])]
}
