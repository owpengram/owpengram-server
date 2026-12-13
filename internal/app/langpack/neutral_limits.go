package langpack

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

// Ratio-neutral Premium limit copy.
//
// Telegram's strings say Premium "doubles" a limit ("You can double this
// limit to {size}", "Doubled Limits"). On this server the ratio is whatever
// the operator configures (256 MB -> 1 GB is x4, 5 -> 20 public links is x4,
// 10 -> 30 folders is x3), so every such string is rewritten in every
// language to say the limit is increased / raised instead. The rewrite does
// not depend on the configured numbers: the text never states a ratio, even
// when Premium happens to double a limit.
//
// The rules live in neutral_limits.json, one table: per pack the keys whose
// upstream text claims a ratio, per language the ordered exact replacements
// applied to those keys (every plural form). They run once, at fetch time
// (`langpackfetch process`), on Telegram's own wording before any other
// rule. Replacements never touch placeholders or markup; the tests enforce
// that, cover every upstream language, and fail on any new "double" string
// in a Premium limit key. Editing the JSON means re-running the process
// step: the processed files change, so the next start re-seeds them with a
// higher version and clients refetch through langpack.getDifference.

//go:embed neutral_limits.json
var neutralLimitTextsJSON []byte

type neutralLimitRules struct {
	// keys maps pack -> string key -> true.
	keys map[string]map[string]bool
	// phrases maps language code -> ordered {from, to} replacements.
	phrases map[string][][2]string
}

var neutralLimitTexts = mustParseNeutralLimitRules(neutralLimitTextsJSON)

func mustParseNeutralLimitRules(raw []byte) neutralLimitRules {
	rules, err := parseNeutralLimitRules(raw)
	if err != nil {
		panic(err)
	}
	return rules
}

func parseNeutralLimitRules(raw []byte) (neutralLimitRules, error) {
	var table struct {
		Keys    map[string][]string   `json:"keys"`
		Phrases map[string][][]string `json:"phrases"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		return neutralLimitRules{}, fmt.Errorf("parse neutral_limits.json: %w", err)
	}
	rules := neutralLimitRules{
		keys:    make(map[string]map[string]bool, len(table.Keys)),
		phrases: make(map[string][][2]string, len(table.Phrases)),
	}
	for pack, keys := range table.Keys {
		set := make(map[string]bool, len(keys))
		for _, key := range keys {
			if key == "" || set[key] {
				return neutralLimitRules{}, fmt.Errorf("neutral_limits.json: pack %s: empty or duplicate key %q", pack, key)
			}
			set[key] = true
		}
		rules.keys[pack] = set
	}
	for lang, pairs := range table.Phrases {
		if lang != normalizeCode(lang) {
			return neutralLimitRules{}, fmt.Errorf("neutral_limits.json: language %q is not a normalized code", lang)
		}
		list := make([][2]string, 0, len(pairs))
		for _, pair := range pairs {
			if len(pair) != 2 || pair[0] == "" || pair[0] == pair[1] {
				return neutralLimitRules{}, fmt.Errorf("neutral_limits.json: %s: invalid phrase %q", lang, pair)
			}
			list = append(list, [2]string{pair[0], pair[1]})
		}
		rules.phrases[lang] = list
	}
	return rules, nil
}

// rewrite applies the language's replacements to one string value.
func (r neutralLimitRules) rewrite(lang, value string) string {
	for _, pair := range r.phrases[lang] {
		value = strings.ReplaceAll(value, pair[0], pair[1])
	}
	return value
}
