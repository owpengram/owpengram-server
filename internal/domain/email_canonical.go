package domain

import (
	"sort"
	"strings"
)

// Canonical email form: the key that decides whether two addresses are the
// same inbox, so one inbox can only ever be one account identity (sign-up
// email, login email). The address the user typed is still what gets stored,
// shown and mailed; only lookups and "already taken" checks compare the
// canonical form.
//
// Rules (all of them are mirrored, rule for rule, by the SQL function
// public.owpg_email_canonical from migration 20261231000000_email_canonical;
// TestCanonicalEmailMatchesSQL keeps the two in step -- change both or
// neither, and an index rebuild is needed after changing the SQL one):
//
//   - lower case, surrounding spaces trimmed;
//   - gmail.com and googlemail.com (one service): googlemail.com becomes
//     gmail.com, dots in the local part are dropped and so is everything
//     from the first "+" on;
//   - providers that document "+" sub-addressing as delivery to the same
//     inbox (emailPlusAliasDomains): everything from the first "+" on is
//     dropped, dots are kept (they are significant there);
//   - every other domain: only lower case and trimming. Unknown providers may
//     treat "+" as an ordinary character of a different mailbox, so it stays.
//
// A local part that would become empty (e.g. "+x@gmail.com") is kept as
// typed rather than collapsing several odd addresses into "@gmail.com".
func CanonicalEmail(email string) string {
	e := strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndexByte(e, '@')
	if at <= 0 || at == len(e)-1 {
		return e
	}
	local, dom := e[:at], e[at+1:]
	if dom == "googlemail.com" {
		dom = "gmail.com"
	}
	canon := local
	switch {
	case dom == "gmail.com":
		canon = strings.ReplaceAll(cutEmailPlusTag(local), ".", "")
	case emailPlusAliasDomains[dom]:
		canon = cutEmailPlusTag(local)
	}
	if canon == "" {
		canon = local
	}
	return canon + "@" + dom
}

func cutEmailPlusTag(local string) string {
	if plus := strings.IndexByte(local, '+'); plus >= 0 {
		return local[:plus]
	}
	return local
}

// emailPlusAliasDomains are the mail providers whose own documentation says
// "name+anything@domain" is delivered to name@domain. Only the providers'
// main consumer domains are listed; when unsure a domain stays out (a missing
// one only means two addresses of one inbox count as two, an extra one would
// merge two different people). Keep public.owpg_email_canonical in step.
var emailPlusAliasDomains = map[string]bool{
	// Microsoft consumer mail (Outlook.com): plus addressing.
	"outlook.com": true,
	"hotmail.com": true,
	"live.com":    true,
	"msn.com":     true,
	// Yandex Mail: "login+tag" sub-addresses.
	"yandex.ru":  true,
	"yandex.com": true,
	"yandex.by":  true,
	"yandex.kz":  true,
	"yandex.ua":  true,
	"ya.ru":      true,
	// Proton Mail: "+" aliases.
	"proton.me":      true,
	"protonmail.com": true,
	"protonmail.ch":  true,
	"pm.me":          true,
	// iCloud Mail: plus addressing.
	"icloud.com": true,
	"me.com":     true,
	"mac.com":    true,
	// Fastmail: plus addressing.
	"fastmail.com": true,
	"fastmail.fm":  true,
}

// EmailPlusAliasDomains returns the domains whose "+tag" CanonicalEmail drops
// (besides gmail.com/googlemail.com), sorted, for tests and documentation.
func EmailPlusAliasDomains() []string {
	out := make([]string, 0, len(emailPlusAliasDomains))
	for d := range emailPlusAliasDomains {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}
