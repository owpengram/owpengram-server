// Package terms serves this server's own terms pages on the public Web
// host: /tos (general Terms of Service), /tos/stars (Stars terms) and
// /tos/premium (Premium terms). They replace Telegram's legal text
// (telegram.org/tos/...) that the apps would otherwise open: the app config
// (stars_tos_url, premium_tos_url, tos_url), the language packs' terms
// links, the Stars payment forms' terms_url and @premiumbot all point here.
//
// DRAFT: the built-in English text (assets/*.html) is a sober default for
// the server owner's legal review, not reviewed legal advice. An operator
// replaces any page with an HTML fragment in <TELESRV_IDENTITY_DIR>/terms/
// (tos.html, stars.html, premium.html) and sets the contact line with
// TELESRV_TERMS_CONTACT.
package terms

import (
	"net/url"
	"strings"
)

const (
	// TOSPath is the general Terms of Service.
	TOSPath = "/tos"
	// StarsPath is the Stars terms.
	StarsPath = "/tos/stars"
	// PremiumPath is the Premium terms.
	PremiumPath = "/tos/premium"
)

// URLs are the absolute terms page URLs of one server.
type URLs struct {
	TOS     string
	Stars   string
	Premium string
}

// Empty reports that the server publishes no terms pages.
func (u URLs) Empty() bool { return u.TOS == "" }

// URLsFor builds the page URLs under base ("" gives no URLs).
func URLsFor(base string) URLs {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return URLs{}
	}
	return URLs{TOS: base + TOSPath, Stars: base + StarsPath, Premium: base + PremiumPath}
}

// PublicURLInput is what PublicBaseURL derives the terms origin from: the
// map tile / mini app rule (internal/maptiles, internal/miniapps) for the
// server's own public address.
type PublicURLInput struct {
	// PublicBaseURL is TELESRV_PUBLIC_BASE_URL (already validated).
	PublicBaseURL string
	// PublicWebServed is true when this server runs the public link Web
	// listener (TELESRV_PUBLIC_LINK_WEB_ADDR), which PublicBaseURL is
	// expected to reach through the reverse proxy.
	PublicWebServed bool
	// DefaultPublicBaseURL is the code default of TELESRV_PUBLIC_BASE_URL:
	// the project website, which never serves an installation's pages.
	DefaultPublicBaseURL string
}

// PublicBaseURL is the absolute http(s) base the terms pages hang off, e.g.
// "https://me.owpengram.org", or "" when this installation does not serve
// them at a known public address.
func PublicBaseURL(in PublicURLInput) string {
	if !in.PublicWebServed {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(in.PublicBaseURL), "/")
	if base == "" {
		return ""
	}
	if def := strings.TrimRight(strings.TrimSpace(in.DefaultPublicBaseURL), "/"); def != "" && strings.EqualFold(base, def) {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return base
}
