package langpack

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
	"telesrv/internal/premiumtext"
)

// Seed-time tokens.
//
// The processed seed (data/langpack, written by `langpackfetch process`
// from the raw Telegram snapshot in data/langpack-upstream) carries tokens
// wherever the text depends on the server that serves it:
//
//	⟦name⟧                  this server's name (branding.ProductName)
//	⟦premium⟧               its Premium name (branding.PremiumName)
//	⟦stars⟧                 its Stars name (branding.StarsName)
//	⟦username⟧              its product username (branding.ProductUsername)
//	⟦url⟧                   its public base URL, no trailing slash (t.me,
//	                        telegram.me, telegram.dog links)
//	⟦host⟧                  the host of that URL
//	⟦site⟧, ⟦site:<sub>⟧    its website URL, no trailing slash
//	                        (TELESRV_PUBLIC_SITE_URL; telegram.org links:
//	                        terms, privacy policy, FAQ, blog, downloads).
//	                        Unset, it is https://telegram.org, and <sub>
//	                        (the original subdomain, "ads") is kept:
//	                        https://ads.telegram.org
//	⟦sitehost⟧, ⟦sitehost:<sub>⟧  the host of that URL, the same way
//	                        Exception: ⟦site:web⟧ / ⟦sitehost:web⟧ (Telegram's
//	                        web client, web.telegram.org) are this server's
//	                        web client (FillValues.WebClientURL) whenever
//	                        one is configured
//	                        Exception: the terms links ⟦site⟧/tos,
//	                        ⟦site⟧/tos/stars and ⟦site⟧/tos/premium (and
//	                        their ⟦sitehost⟧ forms) go to this server's own
//	                        terms pages (internal/terms) whenever it serves
//	                        them (FillValues.TermsBaseURL)
//	⟦count:<slot>:<n>⟧      a Premium limit count; <n> is the upstream number
//	⟦size:<tier>:<n unit>⟧  a free/Premium upload size; upstream text kept
//
// "⟦" (U+27E6) and "⟧" (U+27E7) never occur in Telegram's exports and are no
// client's placeholder or markup syntax ({count}, %1$@, %@, %s, un1, **,
// [text](url), [a href]); the process step refuses any upstream value that
// contains them. SeedDirectory fills every token once, when the pack is
// written to the database, so serving does no text rewriting at all.

const (
	tokenOpen  = "⟦"
	tokenClose = "⟧"

	tokenName     = "name"
	tokenPremium  = "premium"
	tokenStars    = "stars"
	tokenUsername = "username"
	tokenURL      = "url"
	tokenHost     = "host"
	tokenSite     = "site"
	tokenSiteHost = "sitehost"
	tokenCount    = "count"
	tokenSize     = "size"
)

// fillRevision must change whenever fill itself changes meaning, so every
// pack is re-seeded once and its version moves.
const fillRevision = "langpack-fill-v2"

// DefaultPublicSiteURL fills ⟦site⟧ when the server has no website of its
// own configured: Telegram's pages stay reachable.
const DefaultPublicSiteURL = "https://" + siteDomain

// tokenRE matches one token; group 1 is its name, group 2 its arguments.
var tokenRE = regexp.MustCompile(`⟦([a-z]+)(?::([^⟦⟧]*))?⟧`)

// siteSubdomainRE is the argument of ⟦site:<sub>⟧ / ⟦sitehost:<sub>⟧.
var siteSubdomainRE = regexp.MustCompile(`^[a-z0-9-]+(?:\.[a-z0-9-]+)*$`)

// makeToken renders a token; parts are joined with ':' after the name.
func makeToken(name string, args ...string) string {
	if len(args) == 0 {
		return tokenOpen + name + tokenClose
	}
	return tokenOpen + name + ":" + strings.Join(args, ":") + tokenClose
}

// FillValues are this server's values for the seed tokens.
type FillValues struct {
	ServerName    string
	PremiumName   string
	StarsName     string
	Username      string
	PublicBaseURL string
	// PublicSiteURL is the server's website (⟦site⟧); empty means
	// DefaultPublicSiteURL.
	PublicSiteURL string
	// TermsBaseURL is the base this server's own terms pages hang off
	// (terms.PublicBaseURL); empty leaves the terms links on ⟦site⟧.
	TermsBaseURL string
	// WebClientURL is this server's web client (TELESRV_PUBLIC_WEB_BASE_URL):
	// it fills ⟦site:web⟧ / ⟦sitehost:web⟧ ("Go to web.telegram.org to get
	// a QR code"). Empty leaves them on the website.
	WebClientURL string
	Limits       premiumtext.Limits
}

// DefaultFillValues reads the process-wide branding (Server identity name,
// configured at startup) and the enforced Premium limits.
func DefaultFillValues() FillValues {
	cfg := branding.Current()
	return FillValues{
		ServerName:    cfg.ProductName,
		PremiumName:   cfg.PremiumName,
		StarsName:     cfg.StarsName,
		Username:      cfg.ProductUsername,
		PublicBaseURL: cfg.PublicBaseURL,
		Limits:        premiumtext.Current(),
	}
}

// normalized fills every empty value from the defaults.
func (v FillValues) normalized() FillValues {
	def := branding.DefaultConfig()
	if strings.TrimSpace(v.ServerName) == "" {
		v.ServerName = def.ProductName
	}
	if strings.TrimSpace(v.PremiumName) == "" {
		v.PremiumName = def.PremiumName
	}
	if strings.TrimSpace(v.StarsName) == "" {
		v.StarsName = def.StarsName
	}
	if strings.TrimSpace(v.Username) == "" {
		v.Username = def.ProductUsername
	}
	v.PublicBaseURL = strings.TrimRight(strings.TrimSpace(v.PublicBaseURL), "/")
	if parsed, err := url.Parse(v.PublicBaseURL); err != nil || parsed.Scheme == "" || parsed.Host == "" {
		v.PublicBaseURL = strings.TrimRight(def.PublicBaseURL, "/")
	}
	v.PublicSiteURL = strings.TrimRight(strings.TrimSpace(v.PublicSiteURL), "/")
	if parsed, err := url.Parse(v.PublicSiteURL); err != nil || parsed.Scheme == "" || parsed.Host == "" {
		v.PublicSiteURL = DefaultPublicSiteURL
	}
	v.TermsBaseURL = strings.TrimRight(strings.TrimSpace(v.TermsBaseURL), "/")
	if parsed, err := url.Parse(v.TermsBaseURL); err != nil || parsed.Scheme == "" || parsed.Host == "" {
		v.TermsBaseURL = ""
	}
	v.WebClientURL = strings.TrimRight(strings.TrimSpace(v.WebClientURL), "/")
	if parsed, err := url.Parse(v.WebClientURL); err != nil || parsed.Scheme == "" || parsed.Host == "" {
		v.WebClientURL = ""
	}
	v.Limits = v.Limits.Normalized()
	return v
}

// termsLinkRE matches a website terms link the server serves itself:
// ⟦site⟧/tos, ⟦site⟧/tos/stars, ⟦site⟧/tos/premium (or ⟦sitehost⟧...),
// with an optional trailing slash, not followed by more path
// (⟦site⟧/tos/mini-apps stays on the website). Group 1 is the token name,
// group 2 the sub-page, group 3 the character after the link.
var termsLinkRE = regexp.MustCompile(`⟦(site|sitehost)⟧/tos(/stars|/premium)?/?([^A-Za-z0-9_/-]|$)`)

// termsLinks points the terms links of value at TermsBaseURL. v must be
// normalized.
func (v FillValues) termsLinks(value string) string {
	if v.TermsBaseURL == "" || !strings.Contains(value, "/tos") {
		return value
	}
	host := v.TermsBaseURL
	if parsed, err := url.Parse(v.TermsBaseURL); err == nil {
		host = parsed.Host + strings.TrimRight(parsed.Path, "/")
	}
	return termsLinkRE.ReplaceAllStringFunc(value, func(match string) string {
		m := termsLinkRE.FindStringSubmatch(match)
		base := v.TermsBaseURL
		if m[1] == tokenSiteHost {
			base = host
		}
		return base + "/tos" + m[2] + m[3]
	})
}

func (v FillValues) publicHost() string {
	parsed, err := url.Parse(v.PublicBaseURL)
	if err != nil {
		return ""
	}
	return parsed.Host
}

// webClientSubdomain is Telegram's web client host, web.telegram.org.
const webClientSubdomain = "web"

// siteURL fills ⟦site⟧ / ⟦site:<sub>⟧. A subdomain survives only on
// Telegram's own site: the server's website has no "ads." counterpart.
// Telegram's web client becomes this server's, when it has one.
func (v FillValues) siteURL(sub string) string {
	if sub == webClientSubdomain && v.WebClientURL != "" {
		return v.WebClientURL
	}
	if sub == "" || !strings.EqualFold(v.PublicSiteURL, DefaultPublicSiteURL) {
		return v.PublicSiteURL
	}
	return "https://" + sub + "." + siteDomain
}

func (v FillValues) siteHost(sub string) string {
	parsed, err := url.Parse(v.siteURL(sub))
	if err != nil {
		return ""
	}
	return parsed.Host
}

// Fingerprint identifies the filled text: it is part of every seed source
// hash, so a change re-seeds each affected pack exactly once.
func (v FillValues) Fingerprint() string {
	v = v.normalized()
	encoded, _ := json.Marshal(struct {
		Revision, Name, Premium, Stars, Username, URL, Site, Limits string
		Terms                                                       string `json:",omitempty"`
		Web                                                         string `json:",omitempty"`
	}{fillRevision, v.ServerName, v.PremiumName, v.StarsName, v.Username, v.PublicBaseURL, v.PublicSiteURL, v.Limits.Fingerprint(), v.TermsBaseURL, v.WebClientURL})
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:16])
}

// fill replaces every token of one value. v must be normalized.
func (v FillValues) fill(value string) (string, error) {
	if !strings.Contains(value, tokenOpen) {
		if strings.Contains(value, tokenClose) {
			return "", fmt.Errorf("stray %q in %q", tokenClose, value)
		}
		return value, nil
	}
	value = v.termsLinks(value)
	var fillErr error
	out := tokenRE.ReplaceAllStringFunc(value, func(token string) string {
		m := tokenRE.FindStringSubmatch(token)
		name, args := m[1], m[2]
		switch name {
		case tokenName:
			return v.ServerName
		case tokenPremium:
			return v.PremiumName
		case tokenStars:
			return v.StarsName
		case tokenUsername:
			return v.Username
		case tokenURL:
			return v.PublicBaseURL
		case tokenHost:
			return v.publicHost()
		case tokenSite, tokenSiteHost:
			if args == "" || siteSubdomainRE.MatchString(args) {
				if name == tokenSite {
					return v.siteURL(args)
				}
				return v.siteHost(args)
			}
		case tokenCount, tokenSize:
			slot, upstream, ok := strings.Cut(args, ":")
			if ok {
				var filled string
				if name == tokenCount {
					filled, ok = fillCount(slot, upstream, v.Limits)
				} else {
					filled, ok = fillSize(slot, upstream, v.Limits)
				}
				if ok {
					return filled
				}
			}
		}
		if fillErr == nil {
			fillErr = fmt.Errorf("unknown langpack token %q", token)
		}
		return token
	})
	if fillErr != nil {
		return "", fillErr
	}
	if strings.ContainsAny(out, tokenOpen+tokenClose) {
		return "", fmt.Errorf("unfilled langpack token in %q", out)
	}
	return out, nil
}

// fillPack fills every value form of every string of a pack.
func (v FillValues) fillPack(pack domain.LangPack) (domain.LangPack, error) {
	for i := range pack.Strings {
		item := &pack.Strings[i]
		for _, value := range stringValuePointers(item) {
			if *value == "" {
				continue
			}
			filled, err := v.fill(*value)
			if err != nil {
				return domain.LangPack{}, fmt.Errorf("%s: %w", item.Key, err)
			}
			*value = filled
		}
	}
	return pack, nil
}

func stringValuePointers(item *domain.LangPackString) []*string {
	return []*string{&item.Value, &item.ZeroValue, &item.OneValue, &item.TwoValue, &item.FewValue, &item.ManyValue, &item.OtherValue}
}
