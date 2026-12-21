package langpack

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Fetch-time brand rules.
//
// Telegram's text says "Telegram" both for the app/service the user is
// talking to (which, on this server, is this server) and, rarely, for
// Telegram itself: the company, its CEO, its API, its developer docs and
// translation platform. The process step turns the first kind into the
// ⟦name⟧ token and keeps the second, listed in brand_rules.json:
//
//   - keep_keys: string keys (per pack, all languages) whose every
//     "Telegram" means Telegram;
//   - keep_urls: official links that must stay official (host + path
//     prefix, case-insensitive); every other official host is moved: a
//     link to t.me / telegram.me / telegram.dog (the public-link hosts)
//     becomes ⟦url⟧ / ⟦host⟧, this server's public base URL, and a link to
//     the website telegram.org (any subdomain) becomes ⟦site⟧ / ⟦sitehost⟧,
//     the server's website (Telegram's own when none is configured);
//   - phrases: exact phrases with their own token ("Telegram Premium" ->
//     ⟦premium⟧), applied before the generic word;
//   - review: patterns the process report lists for a human (kept as the
//     product, flagged because a reader might disagree).
//
// When unsure, a string is the product: the same result the old per-request
// rebranding gave.

//go:embed brand_rules.json
var brandRulesJSON []byte

type reviewPattern struct {
	re     *regexp.Regexp
	reason string
}

type brandRules struct {
	keepKeys map[string]map[string]string
	keepURLs []string
	phrases  [][2]string
	review   []reviewPattern
}

var brandTexts = mustParseBrandRules(brandRulesJSON)

func mustParseBrandRules(raw []byte) brandRules {
	rules, err := parseBrandRules(raw)
	if err != nil {
		panic(err)
	}
	return rules
}

func parseBrandRules(raw []byte) (brandRules, error) {
	var table struct {
		KeepKeys map[string]map[string]string `json:"keep_keys"`
		KeepURLs map[string]string            `json:"keep_urls"`
		Phrases  [][]string                   `json:"phrases"`
		Review   []struct {
			Pattern string `json:"pattern"`
			Reason  string `json:"reason"`
		} `json:"review"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		return brandRules{}, fmt.Errorf("parse brand_rules.json: %w", err)
	}
	rules := brandRules{keepKeys: make(map[string]map[string]string, len(table.KeepKeys))}
	for pack, keys := range table.KeepKeys {
		for key, reason := range keys {
			if key == "" || strings.TrimSpace(reason) == "" {
				return brandRules{}, fmt.Errorf("brand_rules.json: %s: key %q needs a reason", pack, key)
			}
		}
		rules.keepKeys[pack] = keys
	}
	for prefix, reason := range table.KeepURLs {
		if prefix == "" || prefix != strings.ToLower(prefix) || strings.Contains(prefix, "://") || strings.TrimSpace(reason) == "" {
			return brandRules{}, fmt.Errorf("brand_rules.json: keep_urls %q must be a lowercase host/path prefix with a reason", prefix)
		}
		rules.keepURLs = append(rules.keepURLs, prefix)
	}
	sort.Strings(rules.keepURLs)
	for _, pair := range table.Phrases {
		if len(pair) != 2 || pair[0] == "" || pair[0] == pair[1] || !tokenRE.MatchString(pair[1]) {
			return brandRules{}, fmt.Errorf("brand_rules.json: invalid phrase %q", pair)
		}
		rules.phrases = append(rules.phrases, [2]string{pair[0], pair[1]})
	}
	for _, item := range table.Review {
		re, err := regexp.Compile(item.Pattern)
		if err != nil || strings.TrimSpace(item.Reason) == "" {
			return brandRules{}, fmt.Errorf("brand_rules.json: review pattern %q: %v", item.Pattern, err)
		}
		rules.review = append(rules.review, reviewPattern{re: re, reason: item.Reason})
	}
	return rules, nil
}

func (r brandRules) keepKey(pack, key string) bool {
	return r.keepKeys[pack][key] != ""
}

// keepURL reports whether a link (scheme already stripped) stays official.
func (r brandRules) keepURL(hostAndPath string) bool {
	lower := strings.ToLower(hostAndPath)
	for _, prefix := range r.keepURLs {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

var (
	// officialHostRE matches an official link or bare host; group 1 is the
	// optional scheme, group 2 the host, group 3 the character after it.
	officialHostRE = regexp.MustCompile(`(?i)(https?://)?((?:[a-z0-9-]+\.)*telegram\.(?:org|me|com|dog)|\bt\.me)([^a-z0-9]|$)`)
	// brandWordRE is the product name in every script the packs use,
	// with the spellings the translators chose (Arabic has three,
	// Malayalam is android_x's).
	brandWordRE = regexp.MustCompile(`(?i)telegram|телеграм[\p{L}]*|тэлеграм[\p{L}]*|تيليجرام|تليجرام|تلجرام|تلغرام|تلگرام|텔레그램|טלגרם|ടെലിഗ്രാം|டெலிகிராம்`)
	// technicalIDRE: dotted or underscored runtime identifiers carried as
	// values ("org.telegram.messenger"); changing them breaks clients.
	technicalIDRE = regexp.MustCompile(`^[A-Za-z0-9-]+(?:[._][A-Za-z0-9-]+)+$`)

	tokenSpanRE      = regexp.MustCompile(`⟦[^⟦⟧]*⟧`)
	bracePlaceholdRE = regexp.MustCompile(`\{[A-Za-z0-9_]+\}`)
	markdownTargetRE = regexp.MustCompile(`\]\([^)]*\)`)
	urlSpanRE        = regexp.MustCompile(`(?i)\b(?:https?|tg)://[^\s"'<>\]\)]*`)
	domainSpanRE     = regexp.MustCompile(`(?i)\b(?:[a-z0-9-]+\.)+(?:org|com|me|dog|net|io)\b(?:/[^\s"'<>\]\)]*)?`)
	schemePrefixRE   = regexp.MustCompile(`(?i)^(?:https?|tg)://`)
	// tokenLinkSpanRE is a link already moved to this server: its path is
	// not copy.
	tokenLinkSpanRE = regexp.MustCompile(`⟦(?:url|host|site|sitehost)(?::[a-z0-9.-]+)?⟧[^\s"'<>\]\)]*`)
)

// siteDomain is Telegram's website. Its pages (terms, privacy policy, FAQ,
// blog, downloads) are not public links: t.me-style resolution of
// "<public base URL>/tos/stars" would look up the username "tos".
const siteDomain = "telegram.org"

// siteToken returns the ⟦site⟧ / ⟦sitehost⟧ token for host when host is
// telegram.org or one of its subdomains. A subdomain other than www is
// kept as the token argument ("ads.telegram.org" -> ⟦site:ads⟧) so that,
// filled with Telegram's own site, the link stays exactly where it was.
func siteToken(host string, withScheme bool) (string, bool) {
	host = strings.ToLower(host)
	sub, ok := strings.CutSuffix(host, "."+siteDomain)
	if !ok {
		if host != siteDomain {
			return "", false
		}
		sub = ""
	}
	if sub == "www" {
		sub = ""
	}
	name := tokenSiteHost
	if withScheme {
		name = tokenSite
	}
	if sub == "" {
		return makeToken(name), true
	}
	return makeToken(name, sub), true
}

// tokenizeHosts turns official links and hosts, except the keep_urls ones,
// into tokens: telegram.org (website) links into ⟦site⟧ (with scheme) or
// ⟦sitehost⟧ (bare), every other official host into ⟦url⟧ / ⟦host⟧.
func (r brandRules) tokenizeHosts(value string) string {
	matches := officialHostRE.FindAllStringSubmatchIndex(value, -1)
	if len(matches) == 0 {
		return value
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		hostStart := m[4]
		if r.keepURL(value[hostStart:]) {
			continue
		}
		b.WriteString(value[last:m[0]])
		withScheme := m[2] >= 0
		if token, ok := siteToken(value[m[4]:m[5]], withScheme); ok {
			b.WriteString(token)
		} else if withScheme {
			b.WriteString(makeToken(tokenURL))
		} else {
			b.WriteString(makeToken(tokenHost))
		}
		b.WriteString(value[m[6]:m[7]])
		last = m[1]
	}
	b.WriteString(value[last:])
	return b.String()
}

type span struct{ start, end int }

func addSpans(spans []span, re *regexp.Regexp, value string, keep func(string) bool) []span {
	for _, loc := range re.FindAllStringIndex(value, -1) {
		if keep == nil || keep(value[loc[0]:loc[1]]) {
			spans = append(spans, span{loc[0], loc[1]})
		}
	}
	return spans
}

// replaceOutside applies fn to every part of value not covered by spans.
func replaceOutside(value string, spans []span, fn func(string) string) string {
	if len(spans) == 0 {
		return fn(value)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	var b strings.Builder
	pos := 0
	for _, s := range spans {
		if s.end <= pos {
			continue
		}
		if s.start > pos {
			b.WriteString(fn(value[pos:s.start]))
			pos = s.start
		}
		b.WriteString(value[pos:s.end])
		pos = s.end
	}
	b.WriteString(fn(value[pos:]))
	return b.String()
}

// keptLink reports a link/host span that must stay official.
func (r brandRules) keptLink(text string) bool {
	return r.keepURL(schemePrefixRE.ReplaceAllString(text, ""))
}

// tokenizeBrand applies the phrase and word rules to one value of a key
// that is not on the keep list.
func (r brandRules) tokenizeBrand(value string) string {
	if technicalIDRE.MatchString(value) {
		return value
	}
	// Phrases may reach into official links ("t.me/TelegramTips"), never
	// into kept links, placeholders or tokens.
	var spans []span
	spans = addSpans(spans, tokenSpanRE, value, nil)
	spans = addSpans(spans, bracePlaceholdRE, value, nil)
	spans = addSpans(spans, urlSpanRE, value, r.keptLink)
	spans = addSpans(spans, domainSpanRE, value, r.keptLink)
	value = replaceOutside(value, spans, func(part string) string {
		for _, pair := range r.phrases {
			part = strings.ReplaceAll(part, pair[0], pair[1])
		}
		return part
	})
	// The bare word never changes markup or link targets: placeholder
	// names ("{telegram}"), markdown targets ("[Cocoon](telegram)"), URL
	// paths and other domains ("github.com/telegramdesktop").
	spans = spans[:0]
	spans = addSpans(spans, tokenSpanRE, value, nil)
	spans = addSpans(spans, bracePlaceholdRE, value, nil)
	spans = addSpans(spans, markdownTargetRE, value, nil)
	spans = addSpans(spans, tokenLinkSpanRE, value, nil)
	spans = addSpans(spans, urlSpanRE, value, nil)
	spans = addSpans(spans, domainSpanRE, value, nil)
	return replaceOutside(value, spans, func(part string) string {
		return brandWordRE.ReplaceAllString(part, makeToken(tokenName))
	})
}
