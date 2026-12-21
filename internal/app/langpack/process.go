package langpack

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Fetch-time processing.
//
// `langpackfetch all data/langpack-upstream` stores Telegram's exports as
// they are (the raw snapshot: never served, kept so the rules can be re-run
// and their diff reviewed). `langpackfetch process data/langpack-upstream
// data/langpack` then writes the processed seed the server ships, applying,
// in this order, to every value of every string:
//
//  1. the ratio-neutral Premium copy (neutral_limits.json);
//  2. Premium limit numbers -> ⟦count:…⟧ / ⟦size:…⟧ (premium_limits.go);
//  3. official links and hosts, except keep_urls: telegram.org (the
//     website) -> ⟦site⟧ / ⟦sitehost⟧, t.me and the other public-link
//     hosts -> ⟦url⟧ / ⟦host⟧;
//  4. unless the key is on the keep list: brand phrases (⟦premium⟧,
//     ⟦stars⟧, ⟦username⟧) and every other "Telegram" -> ⟦name⟧;
//  5. last, the product copy (product_copy.json): OwpenGram's own text
//     replaces Telegram's descriptive strings, so its literal "OwpenGram"
//     and "Telegram" survive the brand rules.
//
// Only the value bytes of changed strings are rewritten; keys, order,
// plural suffixes and line layout stay byte-identical, so the processed
// file diffs cleanly against the raw one. Processing is deterministic: the
// tests re-run it over the raw snapshot and require the committed seed.
// SeedDirectory fills the tokens (fill.go).

// ProcessReport summarizes one ProcessSeedDirectory run.
type ProcessReport struct {
	Files   int
	Written []string
	Removed []string
	// Tokens counts emitted tokens per pack and token name.
	Tokens map[string]map[string]int
	// Kept counts values per pack and keep-list key whose brand word stayed.
	Kept map[string]map[string]int
	// Review lists English upstream strings, per review reason, that became
	// the product but match a review pattern ("pack key").
	Review map[string][]string
	// Copied counts values per pack replaced by product copy.
	Copied map[string]int
}

func newProcessReport() *ProcessReport {
	return &ProcessReport{
		Tokens: map[string]map[string]int{},
		Kept:   map[string]map[string]int{},
		Review: map[string][]string{},
		Copied: map[string]int{},
	}
}

func (r *ProcessReport) countTokens(pack, value string) {
	for _, m := range tokenRE.FindAllStringSubmatch(value, -1) {
		if r.Tokens[pack] == nil {
			r.Tokens[pack] = map[string]int{}
		}
		r.Tokens[pack][m[1]]++
	}
}

// processValue applies every fetch-time rule to one upstream value.
func processValue(pack, lang, key, value string) (string, error) {
	if strings.ContainsAny(value, tokenOpen+tokenClose) {
		return "", fmt.Errorf("upstream value of %s contains the token delimiters %s%s", key, tokenOpen, tokenClose)
	}
	if neutralLimitTexts.keys[pack][key] {
		value = neutralLimitTexts.rewrite(lang, value)
	}
	if rule, ok := premiumLimitRules[pack][key]; ok {
		value, _ = tokenizePremiumLimits(value, rule)
	}
	value = brandTexts.tokenizeHosts(value)
	if brandTexts.keepKey(pack, key) {
		return value, nil
	}
	return brandTexts.tokenizeBrand(value), nil
}

// ProcessSeedFile processes one upstream .strings file of pack/lang.
func ProcessSeedFile(pack, lang string, data []byte) ([]byte, error) {
	return processSeedFile(pack, lang, data, nil)
}

func processSeedFile(pack, lang string, data []byte, report *ProcessReport) ([]byte, error) {
	text := string(data)
	matches := tdesktopStringRE.FindAllStringSubmatchIndex(text, -1)
	var b strings.Builder
	b.Grow(len(text) + len(text)/50)
	last := 0
	for _, m := range matches {
		rawKey, rawValue := text[m[2]:m[3]], text[m[4]:m[5]]
		key, err := strconv.Unquote(`"` + rawKey + `"`)
		if err != nil {
			return nil, fmt.Errorf("unquote key %q: %w", rawKey, err)
		}
		value, err := strconv.Unquote(`"` + rawValue + `"`)
		if err != nil {
			return nil, fmt.Errorf("unquote %s: %w", key, err)
		}
		base, plural := splitPluralKey(key)
		processed, err := processValue(pack, lang, base, value)
		if err != nil {
			return nil, err
		}
		copied := productCopy.has(pack, lang, base)
		if copied {
			if processed, err = productCopy.apply(pack, lang, base, plural, processed); err != nil {
				return nil, err
			}
		}
		if report != nil {
			report.countTokens(pack, processed)
		}
		if report != nil && copied {
			report.Copied[pack]++
		}
		if report != nil && !copied {
			if brandTexts.keepKey(pack, base) && brandWordRE.MatchString(processed) {
				if report.Kept[pack] == nil {
					report.Kept[pack] = map[string]int{}
				}
				report.Kept[pack][base]++
			}
			if lang == "en" && !brandTexts.keepKey(pack, base) && brandWordRE.MatchString(value) {
				for _, review := range brandTexts.review {
					if review.re.MatchString(value) {
						report.Review[review.reason] = append(report.Review[review.reason], pack+" "+key)
					}
				}
			}
		}
		if processed == value {
			continue
		}
		quoted := strconv.Quote(processed)
		b.WriteString(text[last:m[4]])
		b.WriteString(quoted[1 : len(quoted)-1])
		last = m[5]
	}
	if last == 0 {
		return data, nil
	}
	b.WriteString(text[last:])
	return []byte(b.String()), nil
}

// ProcessSeedDirectory processes every upstream .strings file under rawRoot
// (<pack>/<pack>_<lang>_v<version>.strings) into the same path under
// outRoot, and removes processed .strings files that no longer have an
// upstream file. Files whose processed bytes are unchanged are not
// rewritten.
func ProcessSeedDirectory(rawRoot, outRoot string) (*ProcessReport, error) {
	rawRoot, outRoot = filepath.Clean(rawRoot), filepath.Clean(outRoot)
	if rawRoot == outRoot {
		return nil, fmt.Errorf("raw and processed langpack directories must differ")
	}
	report := newProcessReport()
	produced := map[string]bool{}
	err := filepath.WalkDir(rawRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".strings") {
			return nil
		}
		rel, err := filepath.Rel(rawRoot, path)
		if err != nil {
			return err
		}
		meta, err := packFromFilename(path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out, err := processSeedFile(meta.LangPack, meta.LangCode, data, report)
		if err != nil {
			return fmt.Errorf("process %s: %w", rel, err)
		}
		report.Files++
		target := filepath.Join(outRoot, rel)
		produced[filepath.Clean(target)] = true
		if existing, err := os.ReadFile(target); err == nil && bytes.Equal(existing, out) {
			return nil
		}
		if err := writeFileReplacing(target, out); err != nil {
			return err
		}
		report.Written = append(report.Written, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(outRoot); err == nil {
		err = filepath.WalkDir(outRoot, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".strings") || produced[filepath.Clean(path)] {
				return nil
			}
			if err := os.Remove(path); err != nil {
				return err
			}
			rel, _ := filepath.Rel(outRoot, path)
			report.Removed = append(report.Removed, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for reason := range report.Review {
		sort.Strings(report.Review[reason])
	}
	return report, nil
}

func writeFileReplacing(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".langpack-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			return err
		}
		return os.Rename(tmpName, path)
	}
	return nil
}
