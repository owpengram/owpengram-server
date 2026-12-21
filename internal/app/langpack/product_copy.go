package langpack

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Product copy: our own text for Telegram's descriptive strings.
//
// Telegram's welcome screens, intro slides, about box, invite and help
// texts describe Telegram ("The world's fastest messaging app", "Official
// free messaging app", "Support is done by volunteers"). The brand rules
// only swap the name, so the server would serve Telegram's claims with this
// server's name in them. product_copy.json replaces such values outright:
//
//	pack -> key -> language -> value
//
// A value is either one string (every plural form gets it) or an object of
// plural forms ("one", "few", "many", "other", ...); the object must cover
// every form the upstream file has. The language "*" applies to every
// language without its own entry (links such as the FAQ URL). The rule runs
// as the LAST fetch-time step, after the brand rules, so a literal
// "OwpenGram" (the app, the same on every server) or "Telegram" (the
// network the app is compatible with) survives; seed tokens (⟦name⟧ for
// this server, ⟦site⟧ for its website, ...) are still filled at seed time.
// Client substitution placeholders (%1$s, %@, {url}, ...) must stay exactly
// as upstream has them; the tests enforce that and that every rule is used.

//go:embed product_copy.json
var productCopyJSON []byte

// productCopyAnyLang is the language entry that applies to every language.
const productCopyAnyLang = "*"

// productCopyValue is one language's replacement: all forms, or per form.
type productCopyValue struct {
	all   string
	forms map[string]string
}

type productCopyRules struct {
	// values maps pack -> key -> language -> value.
	values map[string]map[string]map[string]productCopyValue
}

var productCopy = mustParseProductCopy(productCopyJSON)

func mustParseProductCopy(raw []byte) productCopyRules {
	rules, err := parseProductCopy(raw)
	if err != nil {
		panic(err)
	}
	return rules
}

// productCopyTokens are the seed tokens a copy value may use.
var productCopyTokens = map[string]bool{
	tokenName: true, tokenPremium: true, tokenStars: true, tokenUsername: true,
	tokenURL: true, tokenHost: true, tokenSite: true, tokenSiteHost: true,
}

var pluralFormNames = map[string]bool{"zero": true, "one": true, "two": true, "few": true, "many": true, "other": true}

func parseProductCopy(raw []byte) (productCopyRules, error) {
	var table map[string]json.RawMessage
	if err := json.Unmarshal(raw, &table); err != nil {
		return productCopyRules{}, fmt.Errorf("parse product_copy.json: %w", err)
	}
	rules := productCopyRules{values: map[string]map[string]map[string]productCopyValue{}}
	for pack, rawKeys := range table {
		if strings.HasPrefix(pack, "_") {
			continue
		}
		var keys map[string]map[string]json.RawMessage
		if err := json.Unmarshal(rawKeys, &keys); err != nil {
			return productCopyRules{}, fmt.Errorf("product_copy.json: pack %s: %w", pack, err)
		}
		packRules := make(map[string]map[string]productCopyValue, len(keys))
		for key, langs := range keys {
			if key == "" || len(langs) == 0 {
				return productCopyRules{}, fmt.Errorf("product_copy.json: %s: empty key or no languages for %q", pack, key)
			}
			if base, plural := splitPluralKey(key); plural != "" || base != key {
				return productCopyRules{}, fmt.Errorf("product_copy.json: %s %s: use the base key and per-form values", pack, key)
			}
			keyRules := make(map[string]productCopyValue, len(langs))
			for lang, rawValue := range langs {
				if lang != productCopyAnyLang && lang != normalizeCode(lang) {
					return productCopyRules{}, fmt.Errorf("product_copy.json: %s %s: language %q is not a normalized code", pack, key, lang)
				}
				value, err := parseProductCopyValue(rawValue)
				if err != nil {
					return productCopyRules{}, fmt.Errorf("product_copy.json: %s %s %s: %w", pack, key, lang, err)
				}
				keyRules[lang] = value
			}
			packRules[key] = keyRules
		}
		rules.values[pack] = packRules
	}
	return rules, nil
}

func parseProductCopyValue(raw json.RawMessage) (productCopyValue, error) {
	var all string
	if err := json.Unmarshal(raw, &all); err == nil {
		if err := checkProductCopyText(all); err != nil {
			return productCopyValue{}, err
		}
		return productCopyValue{all: all}, nil
	}
	var forms map[string]string
	if err := json.Unmarshal(raw, &forms); err != nil {
		return productCopyValue{}, fmt.Errorf("value must be a string or an object of plural forms")
	}
	if len(forms) == 0 {
		return productCopyValue{}, fmt.Errorf("no plural forms")
	}
	for form, text := range forms {
		if !pluralFormNames[form] {
			return productCopyValue{}, fmt.Errorf("unknown plural form %q", form)
		}
		if err := checkProductCopyText(text); err != nil {
			return productCopyValue{}, fmt.Errorf("form %s: %w", form, err)
		}
	}
	return productCopyValue{forms: forms}, nil
}

// checkProductCopyText refuses empty text and anything in token brackets
// that is not a known seed token.
func checkProductCopyText(text string) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("empty value")
	}
	rest := tokenRE.ReplaceAllStringFunc(text, func(token string) string {
		m := tokenRE.FindStringSubmatch(token)
		if !productCopyTokens[m[1]] {
			return tokenOpen
		}
		if (m[1] == tokenSite || m[1] == tokenSiteHost) && m[2] != "" && !siteSubdomainRE.MatchString(m[2]) {
			return tokenOpen
		}
		if m[1] != tokenSite && m[1] != tokenSiteHost && m[2] != "" {
			return tokenOpen
		}
		return ""
	})
	if strings.ContainsAny(rest, tokenOpen+tokenClose) {
		return fmt.Errorf("unknown or malformed token in %q", text)
	}
	return nil
}

// rule returns the copy of pack/key for lang, the language entry first.
func (r productCopyRules) rule(pack, lang, key string) (productCopyValue, bool) {
	langs := r.values[pack][key]
	if langs == nil {
		return productCopyValue{}, false
	}
	if value, ok := langs[lang]; ok {
		return value, true
	}
	value, ok := langs[productCopyAnyLang]
	return value, ok
}

// has reports whether lang's value of pack/key is product copy.
func (r productCopyRules) has(pack, lang, key string) bool {
	_, ok := r.rule(pack, lang, key)
	return ok
}

// apply returns the copy for one form ("" for a non-plural string) of
// pack/key in lang, or value unchanged when there is no rule.
func (r productCopyRules) apply(pack, lang, key, plural, value string) (string, error) {
	rule, ok := r.rule(pack, lang, key)
	if !ok {
		return value, nil
	}
	if rule.forms == nil {
		return rule.all, nil
	}
	if plural == "" {
		return "", fmt.Errorf("product copy of %s %s (%s) has plural forms, the string has none", pack, key, lang)
	}
	text, ok := rule.forms[plural]
	if !ok {
		return "", fmt.Errorf("product copy of %s %s (%s) has no %q form", pack, key, lang, plural)
	}
	return text, nil
}

// keys lists "pack key lang" for every rule (tests and reports).
func (r productCopyRules) keys() []string {
	var out []string
	for pack, keys := range r.values {
		for key, langs := range keys {
			for lang := range langs {
				out = append(out, pack+" "+key+" "+lang)
			}
		}
	}
	sort.Strings(out)
	return out
}
