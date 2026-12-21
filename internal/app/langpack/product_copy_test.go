package langpack

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"telesrv/internal/store/memory"
)

// substitutionRE matches what a client substitutes into a string: the
// product copy may change markup (**bold**, line breaks, links) but never
// these.
var substitutionRE = regexp.MustCompile(`\{[A-Za-z0-9_]+\}|%\d+\$[@dsf]|%[@dsf]|\bun\d`)

func substitutions(value string) string {
	out := substitutionRE.FindAllString(value, -1)
	sort.Strings(out)
	return strings.Join(out, " ")
}

func TestProductCopyTableIsWellFormed(t *testing.T) {
	if _, err := parseProductCopy(productCopyJSON); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`{"tdesktop": {"k": {"EN": "x"}}}`,
		`{"tdesktop": {"k": {"en": ""}}}`,
		`{"tdesktop": {"k": {"en": "⟦bogus⟧"}}}`,
		`{"tdesktop": {"k": {"en": "⟦name:x⟧"}}}`,
		`{"tdesktop": {"k": {"en": "stray ⟧"}}}`,
		`{"tdesktop": {"k": {"en": {"several": "x"}}}}`,
		`{"tdesktop": {"k#one": {"en": "x"}}}`,
		`{"tdesktop": {"k": {}}}`,
	} {
		if _, err := parseProductCopy([]byte(bad)); err == nil {
			t.Errorf("parseProductCopy(%s) accepted", bad)
		}
	}
	if _, err := parseProductCopy([]byte(`{"_doc": "x", "ios": {"k": {"*": "⟦site⟧/#faq", "uk": {"one": "⟦sitehost:web⟧", "other": "⟦name⟧"}}}}`)); err != nil {
		t.Fatal(err)
	}
}

func TestProcessAppliesProductCopyLast(t *testing.T) {
	rules, err := parseProductCopy([]byte(`{"android": {
		"Intro": {"en": "**OwpenGram** works with Telegram on ⟦name⟧."},
		"Invite": {"uk": {"one": "%1$d контакт: %2$s", "few": "%1$d контакти: %2$s", "other": "%1$d контактів: %2$s"}},
		"FaqUrl": {"*": "⟦site⟧/#faq"}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	saved := productCopy
	productCopy = rules
	defer func() { productCopy = saved }()

	raw, seedDir := t.TempDir(), filepath.Join(t.TempDir(), "langpack")
	writeUpstream(t, raw,
		rawFile{"android", "en", 10, [][2]string{
			{"Intro", "Telegram is the fastest."},
			{"FaqUrl", "https://telegram.org/faq"},
			{"Other", "Telegram stays the product."},
		}},
		rawFile{"android", "uk", 11, [][2]string{
			{"Intro", "Telegram найшвидший."},
			{"Invite#one", "%1$d наш контакт у Telegram: %2$s"},
			{"Invite#few", "%1$d наші контакти у Telegram: %2$s"},
			{"Invite#other", "%1$d наших контактів у Telegram: %2$s"},
			{"FaqUrl", "https://telegram.org/faq/uk"},
		}},
	)
	report, err := ProcessSeedDirectory(raw, seedDir)
	if err != nil {
		t.Fatal(err)
	}
	if report.Copied["android"] != 6 {
		t.Fatalf("copied = %v, want 6 android values", report.Copied)
	}
	svc, _ := seedWith(t, memory.NewLangPackStore(), seedDir, WithPublicSiteURL("https://owpengram.org"))
	ctx := context.Background()
	en, err := svc.GetStrings(ctx, "android", "en", []string{"Intro", "FaqUrl", "Other"})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		// Literal OwpenGram/Telegram survive; ⟦name⟧ is still filled.
		"Intro":  "**OwpenGram** works with Telegram on OwpenGram.",
		"FaqUrl": "https://owpengram.org/#faq",
		"Other":  "OwpenGram stays the product.",
	} {
		if got := stringValue(en.Strings, key); got != want {
			t.Errorf("en %s = %q, want %q", key, got, want)
		}
	}
	uk, err := svc.GetStrings(ctx, "android", "uk", []string{"Intro", "Invite", "FaqUrl"})
	if err != nil {
		t.Fatal(err)
	}
	// No uk entry for Intro: Telegram's translation, rebranded.
	if got := stringValue(uk.Strings, "Intro"); got != "OwpenGram найшвидший." {
		t.Errorf("uk Intro = %q", got)
	}
	if got := stringValue(uk.Strings, "FaqUrl"); got != "https://owpengram.org/#faq" {
		t.Errorf("uk FaqUrl = %q", got)
	}
	for _, item := range uk.Strings {
		if item.Key == "Invite" && (item.OneValue != "%1$d контакт: %2$s" || item.FewValue != "%1$d контакти: %2$s" || item.OtherValue != "%1$d контактів: %2$s") {
			t.Errorf("uk Invite = %+v", item)
		}
	}

	// A plural object that misses a form upstream has is refused.
	writeUpstream(t, raw, rawFile{"android", "uk", 11, [][2]string{{"Invite#many", "%1$d: %2$s"}}})
	if _, err := ProcessSeedDirectory(raw, seedDir); err == nil {
		t.Fatal("a missing plural form must fail processing")
	}
}

// TestProductCopyMatchesUpstream: every rule is used by the snapshot (a
// renamed key fails here instead of silently serving Telegram's copy), a
// language entry covers every plural form upstream has, and the copy keeps
// exactly the upstream substitution placeholders of every form.
func TestProductCopyMatchesUpstream(t *testing.T) {
	used := map[string]bool{}
	var failures []string
	for _, pair := range parsedSeedPairs(t) {
		pack, lang := pair.raw.LangPack, normalizeCode(pair.raw.LangCode)
		for i, raw := range pair.raw.Strings {
			rule, ok := productCopy.rule(pack, lang, raw.Key)
			if !ok {
				continue
			}
			if _, own := productCopy.values[pack][raw.Key][lang]; own {
				used[pack+" "+raw.Key+" "+lang] = true
			} else {
				used[pack+" "+raw.Key+" "+productCopyAnyLang] = true
			}
			processed := pair.processed.Strings[i]
			rawForms, processedForms := stringValuePointers(&raw), stringValuePointers(&processed)
			for f := range rawForms {
				if *rawForms[f] == "" {
					continue
				}
				if got, want := substitutions(*processedForms[f]), substitutions(*rawForms[f]); got != want {
					failures = append(failures, fmt.Sprintf("%s %s: placeholders %q, upstream %q", pair.file, raw.Key, got, want))
				}
				if rule.forms == nil && *processedForms[f] != rule.all {
					failures = append(failures, fmt.Sprintf("%s %s: not the product copy: %q", pair.file, raw.Key, *processedForms[f]))
				}
			}
		}
	}
	for _, key := range productCopy.keys() {
		if !used[key] {
			failures = append(failures, "rule not used by the upstream snapshot: "+key)
		}
	}
	sort.Strings(failures)
	if len(failures) > 0 {
		t.Fatalf("%d product copy problems:\n%s", len(failures), strings.Join(failures, "\n"))
	}
}

// TestSeedServesProductCopy: the shipped seed serves OwpenGram's own copy
// (literal app name and Telegram mention kept, server name and site filled)
// through langpack.getStrings.
func TestSeedServesProductCopy(t *testing.T) {
	ctx := context.Background()
	svc, _ := seedWith(t, memory.NewLangPackStore(), seedRoot,
		WithPublicSiteURL("https://owpengram.org"), WithPublicWebClientURL("https://web.owpengram.org"))
	for _, tc := range []struct {
		pack, lang, key, want string
	}{
		{"tdesktop", "en", "lng_intro_about", "Your messenger. Your server. Your rules.\nOpen source, free and Telegram-compatible."},
		{"tdesktop", "uk", "lng_intro_about", "Ваш месенджер. Ваш сервер. Ваші правила.\nВідкритий, безплатний і сумісний з Telegram."},
		{"tdesktop", "uk", "lng_about_text1", "Безплатний месенджер з відкритим кодом на базі {api_link}\nдля власного сервера, публічного чи Telegram."},
		{"tdesktop", "de", "lng_settings_faq_link", "https://owpengram.org/#faq"},
		{"android", "en", "Page1Title", "OwpenGram"},
		{"android", "ru", "Page1Title", "OwpenGram"},
		{"android", "uk", "Page6Title", "Усе в одному"},
		{"android", "en", "Page5Message", "Run your own server, join a public one\nor use your Telegram account."},
		{"android", "en", "InviteText2", "Hi! Let's chat on OwpenGram: it's free and open source. Get it here: %1$s"},
		{"android", "en", "AuthAnotherClientInfo5", "Open *OwpenGram* on your computer or *web.owpengram.org* to get a QR code."},
		{"android", "uk", "AuthAnotherClientInfo1", "Завантажте OwpenGram на компʼютер з *owpengram.org*."},
		{"android", "es", "AuthAnotherClientDownloadClientUrl", "https://owpengram.org/#download"},
		{"android", "fr", "AuthAnotherWebClientUrl", "https://web.owpengram.org/"},
		{"ios", "uk", "Tour.Title5", "Усе в одному"},
		{"android", "ru", "Page5Message", "Запустите свой сервер, выберите публичный\nили войдите с аккаунтом Telegram."},
		{"android", "ar", "Page6Title", "الكل في واحد"},
		{"ios", "pt-br", "Tour.Title6", "Aberto"},
		{"ios", "es", "Tour.Text3", "Crea tu propio servidor, únete a uno público\no usa tu cuenta de Telegram."},
		{"webk", "uk", "Deactivated.Version.Title", "OwpenGram Web оновився..."},
		{"ios", "en", "InviteText.URL", "https://owpengram.org/#download"},
		{"ios", "en", "AuthSessions.AddDevice.ScanInstallInfo", "Open [OwpenGram](desktop) on your computer or [web.owpengram.org](web) to get the QR code"},
		{"webk", "en", "Message.Unsupported.Mobile", "__This message is not supported in the web app yet. Open it in the OwpenGram app: [owpengram.org](https://owpengram.org/#download)__"},
		{"android", "zh-hans", "AllowBackgroundActivityInfo", "这将会提高收到的通知和OwpenGram呼叫的可靠性"},
	} {
		pack, err := svc.GetStrings(ctx, tc.pack, tc.lang, []string{tc.key})
		if err != nil {
			t.Fatalf("%s %s: %v", tc.pack, tc.lang, err)
		}
		if got := stringValue(pack.Strings, tc.key); got != tc.want {
			t.Errorf("%s/%s %s\n got: %q\nwant: %q", tc.pack, tc.lang, tc.key, got, tc.want)
		}
	}
	uk, err := svc.GetStrings(ctx, "android", "uk", []string{"InviteTextNum"})
	if err != nil {
		t.Fatal(err)
	}
	if len(uk.Strings) != 1 || uk.Strings[0].FewValue != "Привіт! Давай спілкуватися в OwpenGram, тут уже %1$d наші контакти. Завантажити: %2$s" {
		t.Fatalf("uk InviteTextNum = %+v", uk.Strings)
	}
}

// TestProductCopyKeepsAndroidLinkFragments: Android's CameraScanActivity
// turns the starred fragments of AuthAnotherClientInfo5 into links in order
// (first = desktop download, second = web client), so the copy must keep
// upstream's number of starred fragments.
func TestProductCopyKeepsAndroidLinkFragments(t *testing.T) {
	for _, pair := range parsedSeedPairs(t) {
		if pair.raw.LangPack != "android" {
			continue
		}
		for i, raw := range pair.raw.Strings {
			if raw.Key != "AuthAnotherClientInfo5" || !productCopy.has("android", normalizeCode(pair.raw.LangCode), raw.Key) {
				continue
			}
			if got, want := strings.Count(pair.processed.Strings[i].Value, "*"), strings.Count(raw.Value, "*"); got != want {
				t.Errorf("%s %s: %d asterisks, upstream %d: %q", pair.file, raw.Key, got, want, pair.processed.Strings[i].Value)
			}
		}
	}
}
