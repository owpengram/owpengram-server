package langpack

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
	"telesrv/internal/premiumtext"
	"telesrv/internal/store/memory"
)

var (
	// upstreamRoot is the raw Telegram snapshot; seedRoot the processed
	// seed the server ships.
	upstreamRoot = filepath.Join("..", "..", "..", "data", "langpack-upstream")
	seedRoot     = filepath.Join("..", "..", "..", "data", "langpack")
)

// applyNeutral is the ratio-neutral rewrite of a whole pack (tests only).
func applyNeutral(pack domain.LangPack) domain.LangPack {
	keys := neutralLimitTexts.keys[pack.LangPack]
	lang := normalizeCode(pack.LangCode)
	for i := range pack.Strings {
		item := &pack.Strings[i]
		if !keys[item.Key] {
			continue
		}
		for _, value := range stringValuePointers(item) {
			if *value != "" {
				*value = neutralLimitTexts.rewrite(lang, *value)
			}
		}
	}
	return pack
}

// testBranding is the default identity, independent of any global
// branding.Configure another test may have run.
func testOptions(extra ...Option) []Option {
	return append([]Option{
		WithBranding(branding.DefaultConfig()),
		WithPublicBaseURL("https://owpengram.org"),
		WithPremiumLimits(premiumtext.DefaultLimits()),
	}, extra...)
}

type rawFile struct {
	pack, lang string
	version    int
	strings    [][2]string
}

// writeUpstream writes raw files in langpackfetch's format.
func writeUpstream(t *testing.T, dir string, files ...rawFile) {
	t.Helper()
	for _, file := range files {
		var b strings.Builder
		for _, kv := range file.strings {
			fmt.Fprintf(&b, "%s = %s;\n", strconv.Quote(kv[0]), strconv.Quote(kv[1]))
		}
		path := filepath.Join(dir, file.pack, fmt.Sprintf("%s_%s_v%d.strings", file.pack, file.lang, file.version))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func processFixture(t *testing.T, rawDir, seedDir string) {
	t.Helper()
	if _, err := ProcessSeedDirectory(rawDir, seedDir); err != nil {
		t.Fatalf("process: %v", err)
	}
}

func seedWith(t *testing.T, packs *memory.LangPackStore, seedDir string, opts ...Option) (*Service, int) {
	t.Helper()
	svc := NewService(packs, testOptions(opts...)...)
	seeded, err := svc.SeedDirectory(context.Background(), seedDir)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	return svc, seeded
}

func TestProcessValueRules(t *testing.T) {
	for _, tc := range []struct {
		pack, lang, key, in, want string
	}{
		{"tdesktop", "en", "lng_x", "Telegram is fast. TELEGRAM, telegram.", "⟦name⟧ is fast. ⟦name⟧, ⟦name⟧."},
		{"tdesktop", "pl", "lng_x", "w Telegramie", "w ⟦name⟧ie"},
		{"tdesktop", "uk", "lng_x", "у Телеграмі та Телеграм", "у ⟦name⟧ та ⟦name⟧"},
		{"tdesktop", "fa", "lng_x", "تلگرام", "⟦name⟧"},
		{"android", "ar", "x", "مستخدمي تليجرام في تلجرام", "مستخدمي ⟦name⟧ في ⟦name⟧"},
		{"android_x", "ml", "x", "ടെലിഗ്രാം X", "⟦name⟧ X"},
		{"tdesktop", "en", "lng_x", "Subscribe to **Telegram Premium** for Telegram Stars.", "Subscribe to **⟦premium⟧** for ⟦stars⟧."},
		{"tdesktop", "en", "lng_x", "https://t.me/TelegramTips", "⟦url⟧/⟦username⟧Tips"},
		{"ios", "en", "Settings.TipsUsername", "TelegramTips", "⟦username⟧Tips"},
		// Placeholders and link targets are markup, never copy.
		{"tdesktop", "id", "lng_mac_menu_quit_telegram", "Keluar {telegram}", "Keluar {telegram}"},
		{"ios", "en", "x", "Any developer can use [Cocoon](telegram) in Telegram.", "Any developer can use [Cocoon](telegram) in ⟦name⟧."},
		// Official links move to this server, except the kept ones:
		// public links (t.me) to its public URL, website pages
		// (telegram.org) to its website.
		{"tdesktop", "en", "x", "[Terms](https://telegram.org/tos) of Telegram", "[Terms](⟦site⟧/tos) of ⟦name⟧"},
		{"tdesktop", "en", "lng_x", "https://telegram.org/tos/stars", "⟦site⟧/tos/stars"},
		{"tdesktop", "en", "x", "[Terms](https://www.telegram.org/privacy) and http://Telegram.org/faq#passport", "[Terms](⟦site⟧/privacy) and ⟦site⟧/faq#passport"},
		{"tdesktop", "en", "x", "Open https://t.me/foo or telegram.me/bar or https://telegram.dog/baz", "Open ⟦url⟧/foo or ⟦host⟧/bar or ⟦url⟧/baz"},
		{"tdesktop", "en", "x", "See https://core.telegram.org/bots/webapps or telegram.org/faq", "See https://core.telegram.org/bots/webapps or ⟦sitehost⟧/faq"},
		{"android", "en", "EmojiSuggestionsUrl", "https://translations.telegram.org/%1$s/emoji", "https://translations.telegram.org/%1$s/emoji"},
		{"android", "en", "CocoonFooter", "Reach out at **t.me/cocoon?direct**", "Reach out at **t.me/cocoon?direct**"},
		{"tdesktop", "en", "x", "Go to getdesktop.telegram.org or https://web.telegram.org/", "Go to ⟦sitehost:getdesktop⟧ or ⟦site:web⟧/"},
		{"android", "en", "x", "Contact recover@telegram.org", "Contact recover@⟦sitehost⟧"},
		{"tdesktop", "en", "x", "https://telegram.org/blog/telegram-stars", "⟦site⟧/blog/telegram-stars"},
		{"tdesktop", "en", "x", "Telegram Ad Platform at https://ads.telegram.org/getting-started", "⟦name⟧ Ad Platform at ⟦site:ads⟧/getting-started"},
		{"tdesktop", "en", "x", "Source: [a href=\"https://github.com/telegramdesktop/tdesktop\"]GitHub[/a], Telegram Desktop", "Source: [a href=\"https://github.com/telegramdesktop/tdesktop\"]GitHub[/a], ⟦name⟧ Desktop"},
		{"android", "en", "x", "org.telegram.messenger", "org.telegram.messenger"},
		// Keep list: the key means Telegram itself.
		{"tdesktop", "en", "lng_about_text1_api", "Telegram API", "Telegram API"},
		{"tdesktop", "uk", "cloud_lng_about_psa_psa", "Це офіційне повідомлення від CEO Telegram.", "Це офіційне повідомлення від CEO Telegram."},
		// Premium copy: neutral wording, then limit tokens, then brand.
		{"tdesktop", "en", "lng_file_size_limit2",
			"You can double this limit to {size} per document by subscribing to **Telegram Premium**.",
			"You can increase this limit to {size} per document by subscribing to **⟦premium⟧**."},
		{"tdesktop", "en", "lng_premium_summary_about_double_limits",
			"Up to 1000 channels, 30 folders, 10 pins, 20 public links, 4 accounts and more.",
			"Up to ⟦count:channels:1000⟧ channels, ⟦count:folders:30⟧ folders, ⟦count:pins:10⟧ pins, ⟦count:links:20⟧ public links, 4 accounts and more."},
		{"ios", "en", "Conversation.UploadFileTooLarge", "larger than 2 GB, Telegram", "larger than ⟦size:free:2 GB⟧, ⟦name⟧"},
	} {
		got, err := processValue(tc.pack, tc.lang, tc.key, tc.in)
		if err != nil {
			t.Errorf("%s %s: %v", tc.pack, tc.key, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s/%s %s\n in: %q\ngot: %q\nwant: %q", tc.pack, tc.lang, tc.key, tc.in, got, tc.want)
		}
	}
	if _, err := processValue("tdesktop", "en", "x", "already ⟦name⟧"); err == nil {
		t.Fatal("an upstream value with token delimiters must be refused")
	}
}

func TestFillValues(t *testing.T) {
	v := FillValues{
		ServerName: "Acme Chat", PremiumName: "Acme Premium", StarsName: "Acme Stars", Username: "acmechat",
		PublicBaseURL: "https://chat.example/root/", Limits: customLimits(),
	}.normalized()
	got, err := v.fill("⟦name⟧|⟦premium⟧|⟦stars⟧|⟦username⟧Tips|⟦url⟧/tos|⟦host⟧|⟦count:channels:1.000⟧|⟦count:links:٢٠⟧|⟦size:premium:4 GB⟧|⟦size:free:2\ngigatavun⟧")
	if err != nil {
		t.Fatal(err)
	}
	want := "Acme Chat|Acme Premium|Acme Stars|acmechatTips|https://chat.example/root/tos|chat.example|1.111|٢٢|3 GB|300\nmegatavun"
	if got != want {
		t.Fatalf("fill\n got: %q\nwant: %q", got, want)
	}

	// Website links: Telegram's own pages (subdomains kept) until the
	// server has a website, then that website; t.me links stay on the
	// public URL either way.
	const siteLinks = "⟦site⟧/tos/stars|⟦sitehost⟧|⟦site:ads⟧/x|⟦sitehost:getdesktop⟧|⟦url⟧/foo"
	if got, err := v.fill(siteLinks); err != nil || got != "https://telegram.org/tos/stars|telegram.org|https://ads.telegram.org/x|getdesktop.telegram.org|https://chat.example/root/foo" {
		t.Fatalf("default site fill = %q, %v", got, err)
	}
	site := v
	site.PublicSiteURL = " https://acme.example/ "
	site = site.normalized()
	if got, err := site.fill(siteLinks); err != nil || got != "https://acme.example/tos/stars|acme.example|https://acme.example/x|acme.example|https://chat.example/root/foo" {
		t.Fatalf("configured site fill = %q, %v", got, err)
	}
	if site.Fingerprint() == v.Fingerprint() {
		t.Fatal("fingerprint must cover the website URL")
	}

	for _, bad := range []string{"⟦bogus⟧", "⟦count:nope:10⟧", "⟦size:premium:7 GB⟧", "⟦count:channels⟧", "⟦site:Bad Sub⟧", "⟦sitehost:a/b⟧", "stray ⟧", "⟦name"} {
		if out, err := v.fill(bad); err == nil {
			t.Errorf("fill(%q) = %q, want an error", bad, out)
		}
	}
	if (FillValues{}).Fingerprint() != (FillValues{}).normalized().Fingerprint() {
		t.Fatal("fingerprint must not depend on normalization")
	}
	other := v
	other.ServerName = "Other"
	if other.Fingerprint() == v.Fingerprint() {
		t.Fatal("fingerprint must cover the server name")
	}
}

// clientPlaceholderREs are the placeholder and markup syntaxes the clients
// parse: tdesktop/Web {name}, Android %1$s / %d, iOS/macOS %@ / %1$@, Web K
// un1, markdown and tdesktop tags.
var clientPlaceholderREs = []*regexp.Regexp{
	placeholderRE,
	regexp.MustCompile(`\{[^{}]*\}`),
	regexp.MustCompile(`%(?:\d+\$)?[@sdfuxlc]`),
	regexp.MustCompile(`\bun\d+`),
	regexp.MustCompile(`\[[^\]]*\]\([^)]*\)|\[/?[a-z]+[^\]]*\]`),
	regexp.MustCompile(`</?[a-zA-Z][^>]*>`),
}

func TestTokensDoNotCollideWithClientPlaceholders(t *testing.T) {
	tokens := []string{
		makeToken(tokenName), makeToken(tokenPremium), makeToken(tokenStars), makeToken(tokenUsername),
		makeToken(tokenURL), makeToken(tokenHost), makeToken(tokenSite), makeToken(tokenSite, "ads"),
		makeToken(tokenSiteHost), makeToken(tokenSiteHost, "getdesktop"), makeToken(tokenCount, "channels", "1.000"),
		makeToken(tokenSize, sizeTierPremium, "4 GB"),
	}
	for _, token := range tokens {
		if !tokenRE.MatchString(token) {
			t.Errorf("token %q does not match tokenRE", token)
		}
		for _, re := range clientPlaceholderREs {
			if loc := re.FindStringIndex("x" + token + "x"); loc != nil {
				t.Errorf("token %q contains client syntax %q (%s)", token, ("x" + token + "x")[loc[0]:loc[1]], re)
			}
		}
	}
}

// TestProcessedSeedIsReproducible re-runs the process step over the raw
// snapshot: the committed seed must be exactly its output.
func TestProcessedSeedIsReproducible(t *testing.T) {
	if _, err := os.Stat(upstreamRoot); err != nil {
		t.Skipf("no raw langpack snapshot at %s: %v", upstreamRoot, err)
	}
	out := t.TempDir()
	report, err := ProcessSeedDirectory(upstreamRoot, out)
	if err != nil {
		t.Fatal(err)
	}
	if report.Files < 100 {
		t.Fatalf("processed %d files, want the full catalog", report.Files)
	}
	var problems []string
	committed := map[string]bool{}
	_ = filepath.WalkDir(seedRoot, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.HasSuffix(entry.Name(), ".strings") {
			rel, _ := filepath.Rel(seedRoot, path)
			committed[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	_ = filepath.WalkDir(out, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(out, path)
		rel = filepath.ToSlash(rel)
		if !committed[rel] {
			problems = append(problems, "missing from data/langpack: "+rel)
			return nil
		}
		delete(committed, rel)
		want, _ := os.ReadFile(path)
		got, _ := os.ReadFile(filepath.Join(seedRoot, filepath.FromSlash(rel)))
		if !bytes.Equal(normalizeEOL(got), normalizeEOL(want)) {
			problems = append(problems, "differs from the processed raw snapshot: "+rel)
		}
		return nil
	})
	for rel := range committed {
		problems = append(problems, "no raw counterpart: "+rel)
	}
	sort.Strings(problems)
	if len(problems) > 0 {
		t.Fatalf("data/langpack is not `langpackfetch process data/langpack-upstream data/langpack`:\n%s", strings.Join(problems, "\n"))
	}
	t.Logf("tokens: %v", report.Tokens)
}

// normalizeEOL ignores a CRLF checkout.
func normalizeEOL(data []byte) []byte {
	return bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
}

type parsedPair struct {
	file           string
	raw, processed domain.LangPack
}

func parsedSeedPairs(t *testing.T) []parsedPair {
	t.Helper()
	if _, err := os.Stat(upstreamRoot); err != nil {
		t.Skipf("no raw langpack snapshot at %s: %v", upstreamRoot, err)
	}
	var pairs []parsedPair
	err := filepath.WalkDir(upstreamRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(entry.Name(), ".strings") {
			return err
		}
		rel, _ := filepath.Rel(upstreamRoot, path)
		raw, err := ParseTDesktopFile(path)
		if err != nil {
			return err
		}
		processed, err := ParseTDesktopFile(filepath.Join(seedRoot, rel))
		if err != nil {
			return err
		}
		pairs = append(pairs, parsedPair{file: filepath.ToSlash(rel), raw: raw, processed: processed})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return pairs
}

var (
	bracePlaceholderListRE = regexp.MustCompile(`\{[^{}\s]*\}`)
	markdownTargetListRE   = regexp.MustCompile(`\]\(([^)]*)\)`)
)

// TestProcessedSeedKeepsPlaceholdersAndMarkup: processing never adds,
// drops or edits a placeholder, a markup token or a non-official link
// target, in any string of any language (product copy aside).
func TestProcessedSeedKeepsPlaceholdersAndMarkup(t *testing.T) {
	var failures []string
	changed := 0
	for _, pair := range parsedSeedPairs(t) {
		if len(pair.raw.Strings) != len(pair.processed.Strings) {
			failures = append(failures, pair.file+": string count changed")
			continue
		}
		for i := range pair.raw.Strings {
			raw, processed := pair.raw.Strings[i], pair.processed.Strings[i]
			if raw.Key != processed.Key {
				failures = append(failures, pair.file+": key order changed at "+raw.Key)
				break
			}
			rawForms, processedForms := stringValuePointers(&raw), stringValuePointers(&processed)
			for f := range rawForms {
				a, b := *rawForms[f], *processedForms[f]
				if a == b {
					continue
				}
				changed++
				if productCopy.has(pair.raw.LangPack, normalizeCode(pair.raw.LangCode), raw.Key) {
					// Our own text: TestProductCopyMatchesUpstream checks
					// its placeholders.
					continue
				}
				if !samePlaceholders(a, b) {
					failures = append(failures, fmt.Sprintf("%s %s: placeholders %v -> %v", pair.file, raw.Key, placeholders(a), placeholders(b)))
				}
				if x, y := bracePlaceholderListRE.FindAllString(a, -1), bracePlaceholderListRE.FindAllString(b, -1); strings.Join(x, "|") != strings.Join(y, "|") {
					failures = append(failures, fmt.Sprintf("%s %s: {placeholders} %v -> %v", pair.file, raw.Key, x, y))
				}
				x, y := markdownTargetListRE.FindAllStringSubmatch(a, -1), markdownTargetListRE.FindAllStringSubmatch(b, -1)
				if len(x) != len(y) {
					failures = append(failures, fmt.Sprintf("%s %s: link targets %d -> %d", pair.file, raw.Key, len(x), len(y)))
					continue
				}
				for j := range x {
					if !officialHostRE.MatchString(x[j][1]) && x[j][1] != y[j][1] {
						failures = append(failures, fmt.Sprintf("%s %s: link target %q -> %q", pair.file, raw.Key, x[j][1], y[j][1]))
					}
				}
			}
		}
	}
	sort.Strings(failures)
	if len(failures) > 0 {
		t.Fatalf("%d markup problems:\n%s", len(failures), strings.Join(failures, "\n"))
	}
	t.Logf("%d processed values changed", changed)
}

// TestProcessedSeedHasNoLeftoverTelegram: outside the keep list, "Telegram"
// may survive only where it is not copy: a placeholder name, a link target,
// a URL or domain, or a runtime identifier.
func TestProcessedSeedHasNoLeftoverTelegram(t *testing.T) {
	contexts := map[string]int{}
	kept := map[string]int{}
	var failures []string
	for _, pair := range parsedSeedPairs(t) {
		pack := pair.processed.LangPack
		for _, item := range pair.processed.Strings {
			for _, value := range stringForms(item) {
				if !brandWordRE.MatchString(value) {
					continue
				}
				if brandTexts.keepKey(pack, item.Key) {
					kept[pack]++
					continue
				}
				if productCopy.has(pack, normalizeCode(pair.processed.LangCode), item.Key) {
					// Our own text: "Telegram" there is the network.
					contexts["product copy"]++
					continue
				}
				if technicalIDRE.MatchString(value) {
					contexts["runtime identifier"]++
					continue
				}
				var spans []span
				named := map[*regexp.Regexp]string{
					bracePlaceholdRE: "placeholder name", markdownTargetRE: "link target", urlSpanRE: "URL",
					domainSpanRE: "domain", tokenLinkSpanRE: "path of a moved link",
				}
				owner := map[span]string{}
				for re, name := range named {
					for _, loc := range re.FindAllStringIndex(value, -1) {
						s := span{loc[0], loc[1]}
						spans = append(spans, s)
						owner[s] = name
					}
				}
				for _, loc := range brandWordRE.FindAllStringIndex(value, -1) {
					where := ""
					for _, s := range spans {
						if loc[0] >= s.start && loc[1] <= s.end {
							where = owner[s]
							break
						}
					}
					if where == "" {
						failures = append(failures, fmt.Sprintf("%s %s: %q", pair.file, item.Key, value))
						break
					}
					contexts[where]++
				}
			}
		}
	}
	sort.Strings(failures)
	if len(failures) > 0 {
		t.Fatalf("%d values still say Telegram outside the keep list:\n%s", len(failures), strings.Join(failures, "\n"))
	}
	t.Logf("kept as Telegram per pack (keep_keys): %v", kept)
	t.Logf("non-copy occurrences left: %v", contexts)
}

// TestProcessedSeedFillsCompletely fills every processed value with an
// unusual identity: no token survives and nothing fails.
func TestProcessedSeedFillsCompletely(t *testing.T) {
	v := FillValues{
		ServerName: "Ünïcode & Co", PremiumName: "Ünïcode Premium", StarsName: "Ünïcode Stars", Username: "unicode_co",
		PublicBaseURL: "https://chat.example/x", Limits: customLimits(),
	}.normalized()
	filledNames := 0
	for _, pair := range parsedSeedPairs(t) {
		filled, err := v.fillPack(pair.processed)
		if err != nil {
			t.Fatalf("%s: %v", pair.file, err)
		}
		for _, item := range filled.Strings {
			for _, value := range stringForms(item) {
				if strings.ContainsAny(value, tokenOpen+tokenClose) {
					t.Fatalf("%s %s: unfilled %q", pair.file, item.Key, value)
				}
				filledNames += strings.Count(value, v.ServerName)
			}
		}
	}
	if filledNames < 1000 {
		t.Fatalf("server name filled %d times, want the whole catalog", filledNames)
	}
}

// TestBrandRulesMatchUpstream: every rule is used, so a new export that
// renames a key fails here instead of silently rebranding a Telegram string.
func TestBrandRulesMatchUpstream(t *testing.T) {
	if _, err := parseBrandRules(brandRulesJSON); err != nil {
		t.Fatal(err)
	}
	seenKey := map[string]bool{}
	seenURL := map[string]bool{}
	seenPhrase := map[string]bool{}
	for _, pair := range parsedSeedPairs(t) {
		pack := pair.raw.LangPack
		for _, item := range pair.raw.Strings {
			for _, value := range stringForms(item) {
				if pair.raw.LangCode == "en" && brandTexts.keepKey(pack, item.Key) && brandWordRE.MatchString(value) {
					seenKey[pack+" "+item.Key] = true
				}
				lower := strings.ToLower(value)
				for _, prefix := range brandTexts.keepURLs {
					if strings.Contains(lower, prefix) {
						seenURL[prefix] = true
					}
				}
				for _, phrase := range brandTexts.phrases {
					if strings.Contains(value, phrase[0]) {
						seenPhrase[phrase[0]] = true
					}
				}
			}
		}
	}
	var failures []string
	for pack, keys := range brandTexts.keepKeys {
		for key := range keys {
			if !seenKey[pack+" "+key] {
				failures = append(failures, "keep key missing or without Telegram in English: "+pack+" "+key)
			}
		}
	}
	for _, prefix := range brandTexts.keepURLs {
		if !seenURL[prefix] {
			failures = append(failures, "unused keep URL: "+prefix)
		}
	}
	for _, phrase := range brandTexts.phrases {
		if !seenPhrase[phrase[0]] {
			failures = append(failures, "unused phrase: "+phrase[0])
		}
	}
	sort.Strings(failures)
	if len(failures) > 0 {
		t.Fatalf("%d stale brand rules:\n%s", len(failures), strings.Join(failures, "\n"))
	}
}

func TestSeedFillsTokensAndBumpsVersionsOncePerChange(t *testing.T) {
	ctx := context.Background()
	raw, seedDir := t.TempDir(), filepath.Join(t.TempDir(), "langpack")
	writeUpstream(t, raw,
		rawFile{"tdesktop", "en", 100, [][2]string{
			{"lng_welcome", "Welcome to Telegram. See https://telegram.org/faq and https://t.me/news"},
			{"lng_premium_summary_about_more_upload", "4 GB per each document, unlimited storage."},
			{"lng_language_name", "English"},
		}},
		rawFile{"tdesktop", "uk", 90, [][2]string{{"lng_welcome", "Ласкаво просимо до Телеграму"}}},
		rawFile{"android", "en", 200, [][2]string{{"LanguageName", "English"}}},
	)
	processFixture(t, raw, seedDir)
	packs := memory.NewLangPackStore()

	type want struct {
		pack, code string
		version    int
		key, value string
	}
	check := func(svc *Service, wants ...want) {
		t.Helper()
		for _, w := range wants {
			full, err := svc.GetLangPack(ctx, w.pack, w.code)
			if err != nil {
				t.Fatalf("%s/%s: %v", w.pack, w.code, err)
			}
			if full.Version != w.version {
				t.Errorf("%s/%s version = %d, want %d", w.pack, w.code, full.Version, w.version)
			}
			if w.key != "" {
				if got := stringValue(full.Strings, w.key); got != w.value {
					t.Errorf("%s/%s %s = %q, want %q", w.pack, w.code, w.key, got, w.value)
				}
			}
		}
	}

	svc, seeded := seedWith(t, packs, seedDir)
	if seeded == 0 {
		t.Fatal("first seed wrote nothing")
	}
	check(svc,
		want{"tdesktop", "en", 100, "lng_welcome", "Welcome to OwpenGram. See https://telegram.org/faq and https://owpengram.org/news"},
		want{"tdesktop", "en", 100, "lng_premium_summary_about_more_upload", "1 GB per each document, unlimited storage."},
		want{"tdesktop", "uk", 90, "lng_welcome", "Ласкаво просимо до OwpenGram"},
		want{"android", "en", 200, "LanguageName", "English"},
	)

	// A restart with the same values touches nothing.
	svc, seeded = seedWith(t, packs, seedDir)
	if seeded != 0 {
		t.Fatalf("unchanged restart wrote %d strings", seeded)
	}
	check(svc, want{"tdesktop", "en", 100, "", ""}, want{"tdesktop", "uk", 90, "", ""})

	// The operator renames the server: one re-seed, one bump, only where
	// the text changed.
	renamed := branding.DefaultConfig()
	renamed.ProductName = "Acme Chat"
	svc, seeded = seedWith(t, packs, seedDir, WithBranding(renamed), WithPublicBaseURL("https://chat.example/"))
	if seeded == 0 {
		t.Fatal("rename did not re-seed")
	}
	check(svc,
		want{"tdesktop", "en", 101, "lng_welcome", "Welcome to Acme Chat. See https://telegram.org/faq and https://chat.example/news"},
		want{"tdesktop", "uk", 91, "lng_welcome", "Ласкаво просимо до Acme Chat"},
		want{"android", "en", 200, "LanguageName", "English"},
	)
	diff, err := svc.GetDifference(ctx, "tdesktop", "en", 100)
	if err != nil || diff.Version != 101 || stringValue(diff.Strings, "lng_welcome") == "" {
		t.Fatalf("difference from the old name = %+v, %v", diff, err)
	}
	if diff, err := svc.GetDifference(ctx, "tdesktop", "en", 101); err != nil || len(diff.Strings) != 0 {
		t.Fatalf("difference from current = %d strings, %v", len(diff.Strings), err)
	}
	svc, seeded = seedWith(t, packs, seedDir, WithBranding(renamed), WithPublicBaseURL("https://chat.example/"))
	if seeded != 0 {
		t.Fatalf("restart after rename wrote %d strings", seeded)
	}
	check(svc, want{"tdesktop", "en", 101, "", ""})

	// New Premium limits: only the pack with a limit token moves.
	svc, _ = seedWith(t, packs, seedDir, WithBranding(renamed), WithPublicBaseURL("https://chat.example/"), WithPremiumLimits(customLimits()))
	check(svc,
		want{"tdesktop", "en", 102, "lng_premium_summary_about_more_upload", "3 GB per each document, unlimited storage."},
		want{"tdesktop", "uk", 91, "", ""},
		want{"android", "en", 200, "", ""},
	)

	// The operator configures a website: the telegram.org link moves (one
	// bump), the t.me link stays on the public URL.
	svc, _ = seedWith(t, packs, seedDir, WithBranding(renamed), WithPublicBaseURL("https://chat.example/"), WithPremiumLimits(customLimits()), WithPublicSiteURL("https://acme.example/"))
	check(svc,
		want{"tdesktop", "en", 103, "lng_welcome", "Welcome to Acme Chat. See https://acme.example/faq and https://chat.example/news"},
		want{"tdesktop", "uk", 91, "", ""},
		want{"android", "en", 200, "", ""},
	)

	// A newer upstream export takes its own (higher) version.
	writeUpstream(t, raw, rawFile{"tdesktop", "en", 150, [][2]string{{"lng_welcome", "Welcome back to Telegram"}}})
	if err := os.Remove(filepath.Join(raw, "tdesktop", "tdesktop_en_v100.strings")); err != nil {
		t.Fatal(err)
	}
	processFixture(t, raw, seedDir)
	if _, err := os.Stat(filepath.Join(seedDir, "tdesktop", "tdesktop_en_v100.strings")); !os.IsNotExist(err) {
		t.Fatalf("stale processed file kept: %v", err)
	}
	svc, _ = seedWith(t, packs, seedDir, WithBranding(renamed), WithPublicBaseURL("https://chat.example/"), WithPremiumLimits(customLimits()))
	check(svc, want{"tdesktop", "en", 150, "lng_welcome", "Welcome back to Acme Chat"})

	// Re-processed text under the same upstream version still moves up.
	writeUpstream(t, raw, rawFile{"tdesktop", "en", 150, [][2]string{{"lng_welcome", "Welcome back to Telegram!"}}})
	processFixture(t, raw, seedDir)
	svc, _ = seedWith(t, packs, seedDir, WithBranding(renamed), WithPublicBaseURL("https://chat.example/"), WithPremiumLimits(customLimits()))
	check(svc, want{"tdesktop", "en", 151, "lng_welcome", "Welcome back to Acme Chat!"})
}

// TestSeedUpgradesFromPerRequestProjection: packs served by the old
// per-request projection had its epoch added to their version; the first
// pipeline seed must serve every pack above that.
func TestSeedUpgradesFromPerRequestProjection(t *testing.T) {
	ctx := context.Background()
	raw, seedDir := t.TempDir(), filepath.Join(t.TempDir(), "langpack")
	writeUpstream(t, raw,
		rawFile{"tdesktop", "en", 100, [][2]string{{"lng_welcome", "Welcome to Telegram"}}},
		rawFile{"android", "en", 200, [][2]string{{"LanguageName", "English"}}},
	)
	processFixture(t, raw, seedDir)
	packs := memory.NewLangPackStore()
	// The old release: raw text stored at the file version, catalog
	// entries without seed_version, epoch 2 added at serve time.
	legacy := domain.LangPackSeed{Catalog: "langpack", Scopes: []string{"android", "tdesktop"}}
	for _, pack := range []domain.LangPack{
		{LangPack: "tdesktop", LangCode: "en", Version: 100, Strings: []domain.LangPackString{{Key: "lng_welcome", Value: "Welcome to Telegram"}}},
		{LangPack: "android", LangCode: "en", Version: 200, Strings: []domain.LangPackString{{Key: "LanguageName", Value: "English"}}},
	} {
		legacy.Packs = append(legacy.Packs, domain.LangPackSeedEntry{Pack: pack, SourceHash: "old", ContentHash: "old", StringsCount: 1, ContentLoaded: true})
	}
	if _, err := packs.ReconcileSeed(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	if err := packs.PutLangPackProjectionState(ctx, legacyProjectionStateKey, `{"fingerprint":"premium-limits-v2:x","epoch":2}`); err != nil {
		t.Fatal(err)
	}

	svc, seeded := seedWith(t, packs, seedDir)
	if seeded == 0 {
		t.Fatal("upgrade did not re-seed")
	}
	for pack, wantVersion := range map[string]int{"tdesktop": 103, "android": 203} {
		full, err := svc.GetLangPack(ctx, pack, "en")
		if err != nil || full.Version != wantVersion {
			t.Fatalf("%s version = %d, %v; want %d", pack, full.Version, err, wantVersion)
		}
	}
	// A client on the old projection (100 + epoch 2) gets the new text.
	diff, err := svc.GetDifference(ctx, "tdesktop", "en", 102)
	if err != nil || stringValue(diff.Strings, "lng_welcome") != "Welcome to OwpenGram" {
		t.Fatalf("difference from the old projection = %+v, %v", diff, err)
	}
	if _, seeded := seedWith(t, packs, seedDir); seeded != 0 {
		t.Fatalf("second start after upgrade wrote %d strings", seeded)
	}
}

// TestSeedWithoutCatalogStaysAboveStoredVersion: a stored pack without a
// catalog entry (manual import) is never rolled back.
func TestSeedWithoutCatalogStaysAboveStoredVersion(t *testing.T) {
	ctx := context.Background()
	raw, seedDir := t.TempDir(), filepath.Join(t.TempDir(), "langpack")
	writeUpstream(t, raw, rawFile{"tdesktop", "en", 100, [][2]string{{"lng_welcome", "Welcome to Telegram"}}})
	processFixture(t, raw, seedDir)
	packs := memory.NewLangPackStore()
	if err := packs.UpsertPack(ctx, domain.LangPack{LangPack: "tdesktop", LangCode: "en", Version: 500, Strings: []domain.LangPackString{{Key: "lng_welcome", Value: "manual"}}}); err != nil {
		t.Fatal(err)
	}
	svc, _ := seedWith(t, packs, seedDir)
	full, err := svc.GetLangPack(ctx, "tdesktop", "en")
	if err != nil || full.Version != 501 || stringValue(full.Strings, "lng_welcome") != "Welcome to OwpenGram" {
		t.Fatalf("pack = v%d %q, %v; want v501", full.Version, stringValue(full.Strings, "lng_welcome"), err)
	}
}

// TestFillTermsLinks: with the server's own terms pages, the website's
// /tos, /tos/stars and /tos/premium links go there (whatever the website),
// every other website link stays on it.
func TestFillTermsLinks(t *testing.T) {
	base := FillValues{PublicBaseURL: "https://chat.example/root/"}.normalized()
	const value = "[Terms](⟦site⟧/tos). ⟦site⟧/tos/stars|⟦site⟧/tos/stars/|(⟦site⟧/tos/premium)|⟦sitehost⟧/tos/stars|⟦site⟧/tos/mini-apps|⟦site⟧/tos/bot-developers#6|⟦site⟧/tos/starsx|⟦site⟧/privacy|⟦site⟧/tos"
	if got, err := base.fill(value); err != nil || got != "[Terms](https://telegram.org/tos). https://telegram.org/tos/stars|https://telegram.org/tos/stars/|(https://telegram.org/tos/premium)|telegram.org/tos/stars|https://telegram.org/tos/mini-apps|https://telegram.org/tos/bot-developers#6|https://telegram.org/tos/starsx|https://telegram.org/privacy|https://telegram.org/tos" {
		t.Fatalf("no terms pages: %q, %v", got, err)
	}
	for _, site := range []string{"", "https://acme.example"} {
		v := base
		v.PublicSiteURL = site
		v.TermsBaseURL = " https://me.example/pages/ "
		v = v.normalized()
		siteURL := v.PublicSiteURL
		want := "[Terms](https://me.example/pages/tos). https://me.example/pages/tos/stars|https://me.example/pages/tos/stars|(https://me.example/pages/tos/premium)|me.example/pages/tos/stars|" +
			siteURL + "/tos/mini-apps|" + siteURL + "/tos/bot-developers#6|" + siteURL + "/tos/starsx|" + siteURL + "/privacy|https://me.example/pages/tos"
		if got, err := v.fill(value); err != nil || got != want {
			t.Fatalf("site %q:\n got: %q, %v\nwant: %q", site, got, err, want)
		}
		if v.Fingerprint() == base.Fingerprint() {
			t.Fatal("fingerprint must cover the terms base URL")
		}
	}
	bad := base
	bad.TermsBaseURL = "not a url"
	if bad.normalized().TermsBaseURL != "" || bad.normalized().Fingerprint() != base.Fingerprint() {
		t.Fatal("an invalid terms base must count as none")
	}
}

// TestFillWebClientURL: Telegram's web client (web.telegram.org) becomes
// this server's when one is configured, whatever the website is; without
// one it stays a website link as before.
func TestFillWebClientURL(t *testing.T) {
	const links = "⟦site:web⟧/|⟦sitehost:web⟧|⟦sitehost:getdesktop⟧|⟦site⟧/#faq"
	for _, tc := range []struct {
		site, web, want string
	}{
		{"", "", "https://web.telegram.org/|web.telegram.org|getdesktop.telegram.org|https://telegram.org/#faq"},
		{"https://owpengram.org", "", "https://owpengram.org/|owpengram.org|owpengram.org|https://owpengram.org/#faq"},
		{"https://owpengram.org", "https://web.owpengram.org/", "https://web.owpengram.org/|web.owpengram.org|owpengram.org|https://owpengram.org/#faq"},
		{"", "https://chat.example:8443", "https://chat.example:8443/|chat.example:8443|getdesktop.telegram.org|https://telegram.org/#faq"},
		{"", "not a url", "https://web.telegram.org/|web.telegram.org|getdesktop.telegram.org|https://telegram.org/#faq"},
	} {
		v := FillValues{PublicSiteURL: tc.site, WebClientURL: tc.web}.normalized()
		if got, err := v.fill(links); err != nil || got != tc.want {
			t.Errorf("site %q web %q: fill = %q, %v; want %q", tc.site, tc.web, got, err, tc.want)
		}
	}
	plain := FillValues{PublicSiteURL: "https://owpengram.org"}
	withWeb := plain
	withWeb.WebClientURL = "https://web.owpengram.org"
	if plain.Fingerprint() == withWeb.Fingerprint() {
		t.Fatal("fingerprint must cover the web client URL")
	}
}
