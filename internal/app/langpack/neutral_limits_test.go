package langpack

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
	"telesrv/internal/premiumtext"
	"telesrv/internal/store/memory"
)

// ratioWords matches wording that claims Premium doubles a limit, per
// seeded language. The coverage test checks every language with its own
// pattern and with the English one (English words leak into translations).
// A new seeded language without an entry here fails the coverage test.
var ratioWords = map[string]string{
	"en":      `\bdoubl|\btwice\b|\btwo times\b`,
	"uk":      `подво[їєю]|подвій|подвой|вдвічі|двічі|удвіч`,
	"ru":      `удво[иеё]|удвой|вдвое|в два раза|двукрат`,
	"be":      `ўдвоен|двайн|падво|падвая|удвая|у два разы|падваен|двойчы`,
	"de":      `verdopp|doppelt|zweimal|zweifach|doppel`,
	"fr":      `doubl|deux fois`,
	"es":      `dupli[cq]|\bdobl|doble|dos veces`,
	"ca":      `dupli[cq]|doble|dues vegades`,
	"pt-br":   `\bdobr|dupli[cq]|duas vezes`,
	"it":      `raddopp|doppi|due volte`,
	"pl":      `podwo|podwój|dwukrot|dwa razy`,
	"cs":      `zdvoj|dvojnás|dvakrát|dvojit`,
	"sk":      `zdvoj|dvojnás|dvakrát|dvojit|dvojí`,
	"hr":      `udvostru|dvostruk|duplo|dvaput|dva puta`,
	"sr":      `удвостру|двостру|дупло|двапут|два пута|udvostru|dvostruk`,
	"nl":      `verdubbel|dubbel|twee keer|tweemaal`,
	"nb":      `dobbel|\bdobl|\bdoble|to ganger`,
	"sv":      `dubbl|dubbel|två gånger`,
	"fi":      `kaksinkert|tupla|kaksi kertaa`,
	"ro":      `\bdubl|de două ori`,
	"tr":      `iki kat|ikiye kat|iki misli`,
	"hu":      `kétszer|dupl|megdupl`,
	"id":      `dua kali|lipat ganda|\bganda`,
	"ms":      `dua kali|dua kalai|\bganda`,
	"kk":      `екі есе|еселе|екі рет`,
	"uz":      `ikki baravar|ikki barobar|ikki marta|ikki hissa|икки баравар`,
	"ko":      `두 배|2배|두배`,
	"zh-hans": `翻为|翻倍|加倍|双倍|两倍`,
	"zh-hant": `翻為|翻倍|加倍|雙倍|兩倍`,
	"ar":      `ضعف|مضاعف|مرتين|يضاعف`,
	"fa":      `دو برابر|دوبرابر|دو‌برابر|دو چندان|دوچندان`,
	"he":      `מוכפל|כפול|להכפיל|פי שניים|פי 2|הכפל`,
	"vi":      `gấp đôi|hai lần|gấp 2`,
	"eo":      `duobl|dufoje`,
	"ml":      `ഇരട്ടി`,
	"ta":      `இரட்டி|இருமடங்`,
}

// ratioSymbols catches "2x" / "x2" in any language.
const ratioSymbols = `\b(?:2x|x2)\b|×2|2×`

// premiumLimitKeyRE selects the keys the coverage test treats as Premium
// limit copy.
var premiumLimitKeyRE = regexp.MustCompile(`(?i)limit|premium|double|toomanycommunities|removeexistingusernames`)

// unrelatedRatioKeys are Premium/limit keys whose "double" or "x times" is
// not a claim about Premium limits: double tap, story resolution, speed
// multipliers from a placeholder, AI edit quotas, a playback speed.
var unrelatedRatioKeys = map[string][]string{
	"android":   {"AIEditorLimitText", "CaptionPremiumSubtitle", "DoubleTapPreviewRational", "DownloadSpeedLimitedMessage", "PremiumStoriesQualityDescription"},
	"android_x": {"DoubleShort"},
	"ios":       {"Chat.SpeedLimitAlert.Download.Text", "Chat.SpeedLimitAlert.Upload.Text", "Premium.Stories.Quality.Text", "TextProcessing.LimitToast.Text"},
	"macos":     {"Chat.DownloadLimit.Text", "Chat.UploadLimit.Text", "PremiumBoarding.Stories.HighQuality.Info"},
	"tdesktop":  {"lng_limit_download_increase_times", "lng_limit_upload_increase_times"},
	"webk":      {"Chat.DownloadLimit.Text", "Chat.UploadLimit.Text"},
}

// placeholderRE matches everything a client substitutes or renders as
// markup; a rewrite must keep the exact multiset.
var placeholderRE = regexp.MustCompile(`\{[A-Za-z0-9_]+\}|%\d+\$[@dsf]|%[@dsf]|\*\*|\*|__|\[|\]|\(\)|\x{2068}|\x{2069}|\n|un\d`)

func placeholders(value string) []string {
	out := placeholderRE.FindAllString(value, -1)
	sort.Strings(out)
	return out
}

func samePlaceholders(a, b string) bool {
	pa, pb := placeholders(a), placeholders(b)
	if len(pa) != len(pb) {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return false
		}
	}
	return true
}

func ratioDetectors(t *testing.T, lang string) []*regexp.Regexp {
	t.Helper()
	own, ok := ratioWords[lang]
	if !ok {
		return nil
	}
	return []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:` + own + `)|` + ratioSymbols),
		regexp.MustCompile(`(?i)(?:` + ratioWords["en"] + `)`),
	}
}

func matchesAny(res []*regexp.Regexp, value string) bool {
	for _, re := range res {
		if re.MatchString(value) {
			return true
		}
	}
	return false
}

func stringForms(item domain.LangPackString) []string {
	var out []string
	for _, value := range []string{item.Value, item.ZeroValue, item.OneValue, item.TwoValue, item.FewValue, item.ManyValue, item.OtherValue} {
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

var brandWordRE = regexp.MustCompile(`(?i)telegram|телеграм|تيليجرام|تلگرام|텔레그램|טלגרם`)

func TestNeutralLimitTableIsWellFormed(t *testing.T) {
	if _, err := parseNeutralLimitRules(neutralLimitTextsJSON); err != nil {
		t.Fatal(err)
	}
	if len(neutralLimitTexts.keys) == 0 || len(neutralLimitTexts.phrases) == 0 {
		t.Fatal("empty neutral limit table")
	}
	for lang, pairs := range neutralLimitTexts.phrases {
		if _, ok := ratioWords[lang]; !ok {
			t.Errorf("%s: phrases for a language without a ratio detector", lang)
		}
		detect := ratioDetectors(t, lang)
		for _, pair := range pairs {
			// Phrases run before branding, so they must not span the
			// product name the branding layer rewrites afterwards.
			if brandWordRE.MatchString(pair[0]) || brandWordRE.MatchString(pair[1]) {
				t.Errorf("%s: phrase %q -> %q contains the product name", lang, pair[0], pair[1])
			}
			if !samePlaceholders(pair[0], pair[1]) {
				t.Errorf("%s: phrase %q -> %q changes placeholders %v -> %v", lang, pair[0], pair[1], placeholders(pair[0]), placeholders(pair[1]))
			}
			if matchesAny(detect, pair[1]) {
				t.Errorf("%s: replacement %q still claims a ratio", lang, pair[1])
			}
		}
	}
	for pack, keys := range unrelatedRatioKeys {
		for _, key := range keys {
			if neutralLimitTexts.keys[pack][key] {
				t.Errorf("%s %s is both rewritten and allow-listed", pack, key)
			}
		}
	}
}

func TestPlaceholderCheckCatchesMismatch(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"double the limit to **{count}** chats", "increase the limit to **{count}** chats", true},
		{"double the limit to **{count}** chats", "increase the limit to **{size}** chats", false},
		{"to **%2$d** chats", "to **%1$d** chats", false},
		{"to **%2$d** chats", "to %2$d chats", false},
		{"to %@ per file", "to per file", false},
		{"Doble\nAumentados", "Límites\nAumentados", true},
		{"ל**⁨%2$@⁩**", "ל**%2$@**", false},
	} {
		if got := samePlaceholders(tc.a, tc.b); got != tc.same {
			t.Errorf("samePlaceholders(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.same)
		}
	}
}

// TestNeutralLimitTextsCoverEverySeededString runs the table over every
// seeded pack and language. It fails when
//   - a listed string still claims a ratio after the rewrite, or a rewrite
//     changes its placeholders or markup;
//   - any other Premium/limit string claims a ratio and is not allow-listed
//     as unrelated (a new upstream export brought new "double" copy);
//   - a listed key no longer exists, or a phrase is never used (dead rule);
//   - a seeded language has no ratio detector.
func TestNeutralLimitTextsCoverEverySeededString(t *testing.T) {
	root := filepath.Join("..", "..", "..", "data", "langpack")
	if _, err := os.Stat(root); err != nil {
		t.Skipf("no seeded langpacks at %s: %v", root, err)
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{}
	for pack, keys := range unrelatedRatioKeys {
		for _, key := range keys {
			allowed[pack+"\x00"+key] = true
		}
	}
	var failures []string
	seenKeys := map[string]bool{}
	usedPhrases := map[string]bool{}
	allowUsed := map[string]bool{}
	rewritten := map[string]int{}
	packsSeen := map[string]bool{}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		pack := dir.Name()
		packsSeen[pack] = true
		files, err := filepath.Glob(filepath.Join(root, pack, "*.strings"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			parsed, err := ParseTDesktopFile(file)
			if err != nil {
				t.Fatalf("parse %s: %v", file, err)
			}
			lang := normalizeCode(parsed.LangCode)
			detect := ratioDetectors(t, lang)
			if detect == nil {
				failures = append(failures, filepath.Base(file)+": no ratio detector for language "+lang)
				continue
			}
			for _, item := range parsed.Strings {
				if neutralLimitTexts.keys[pack][item.Key] {
					seenKeys[pack+"\x00"+item.Key] = true
					for _, value := range stringForms(item) {
						for _, pair := range neutralLimitTexts.phrases[lang] {
							if strings.Contains(value, pair[0]) {
								usedPhrases[lang+"\x00"+pair[0]] = true
							}
						}
						got := neutralLimitTexts.rewrite(lang, value)
						if matchesAny(detect, got) {
							failures = append(failures, "not rewritten: "+filepath.Base(file)+" "+item.Key+": "+got)
						}
						if !samePlaceholders(value, got) {
							failures = append(failures, "placeholders changed: "+filepath.Base(file)+" "+item.Key+": "+value+" -> "+got)
						}
						if got != value {
							rewritten[pack]++
						}
					}
					continue
				}
				if !premiumLimitKeyRE.MatchString(item.Key) {
					continue
				}
				for _, value := range stringForms(item) {
					if !matchesAny(detect, value) {
						continue
					}
					if allowed[pack+"\x00"+item.Key] {
						allowUsed[pack+"\x00"+item.Key] = true
						continue
					}
					failures = append(failures, "unlisted ratio claim: "+filepath.Base(file)+" "+item.Key+": "+value)
				}
			}
		}
	}
	for pack, keys := range neutralLimitTexts.keys {
		if !packsSeen[pack] {
			failures = append(failures, "table pack without seed: "+pack)
			continue
		}
		for key := range keys {
			if !seenKeys[pack+"\x00"+key] {
				failures = append(failures, "table key missing from seed: "+pack+" "+key)
			}
		}
	}
	for lang, pairs := range neutralLimitTexts.phrases {
		for _, pair := range pairs {
			if !usedPhrases[lang+"\x00"+pair[0]] {
				failures = append(failures, "unused phrase: "+lang+" "+pair[0])
			}
		}
	}
	for key := range allowed {
		if pack, _, _ := strings.Cut(key, "\x00"); packsSeen[pack] && !allowUsed[key] {
			failures = append(failures, "stale allow-list entry: "+strings.ReplaceAll(key, "\x00", " "))
		}
	}
	sort.Strings(failures)
	if len(failures) > 0 {
		t.Fatalf("%d neutral limit text problems:\n%s", len(failures), strings.Join(failures, "\n"))
	}
	t.Logf("rewritten values per pack: %v", rewritten)
}

func TestNeutralLimitTextsPerPlatformAndLanguage(t *testing.T) {
	for _, tc := range []struct {
		pack, lang, key, in, want string
	}{
		{"tdesktop", "en", "lng_file_size_limit2",
			"You can double this limit to {size} per document by subscribing to **Telegram Premium**.",
			"You can increase this limit to {size} per document by subscribing to **Telegram Premium**."},
		{"tdesktop", "uk", "lng_file_size_limit2",
			"Ви можете подвоїти цей ліміт до {size} на файл із підпискою на **Telegram Premium**.",
			"Ви можете збільшити цей ліміт до {size} на файл із підпискою на **Telegram Premium**."},
		{"tdesktop", "de", "lng_file_size_limit2",
			"Du kannst dieses Limit auf {size} je Datei verdoppeln, indem du **Telegram Premium** abonnierst.",
			"Du kannst dieses Limit auf {size} je Datei erhöhen, indem du **Telegram Premium** abonnierst."},
		{"tdesktop", "es", "lng_file_size_limit2",
			"Puedes duplicar este límite a {size} por archivo suscribiéndote a **Telegram Premium**.",
			"Puedes aumentar este límite a {size} por archivo suscribiéndote a **Telegram Premium**."},
		{"tdesktop", "ru", "lng_premium_summary_subtitle_double_limits", "Удвоенные лимиты", "Увеличенные лимиты"},
		{"tdesktop", "uk", "lng_premium_summary_subtitle_double_limits", "Подвоєння лімітів", "Збільшені ліміти"},
		{"tdesktop", "uk", "lng_channels_limit2",
			"Покиньте деякі з них або підпишіться на **Telegram Premium** і подвойте ліміт до **{count}** груп і каналів.",
			"Покиньте деякі з них або підпишіться на **Telegram Premium** і збільште ліміт до **{count}** груп і каналів."},
		{"android", "en", "PremiumPreviewLimits", "Doubled Limits", "Increased Limits"},
		{"android", "de", "LimitReachedFolders",
			"Du hast das Limit von **%1$d** Ordnern erreicht. Du kannst das Limit auf **%2$d** Ordner verdoppeln, indem du **Telegram Premium** abonnierst.",
			"Du hast das Limit von **%1$d** Ordnern erreicht. Du kannst das Limit auf **%2$d** Ordner erhöhen, indem du **Telegram Premium** abonnierst."},
		{"android", "de", "PremiumPreviewUploadsDescription",
			"Verdopplung der Upload-Größe auf 4 GB pro Datei, kein Speicherplatz-Limit.",
			"Erhöhung der Upload-Größe auf 4 GB pro Datei, kein Speicherplatz-Limit."},
		{"android_x", "fr", "PremiumLimitCreateFolder",
			"Vous pouvez doubler la limite à %2$s en vous abonnant à **Telegram Premium**",
			"Vous pouvez augmenter la limite à %2$s en vous abonnant à **Telegram Premium**"},
		{"ios", "en", "Premium.MaxFileSizeText",
			"Double this limit to %@ per file by subscribing to **Telegram Premium**.",
			"Increase this limit to %@ per file by subscribing to **Telegram Premium**."},
		{"ios", "es", "Premium.Limits.Title", "Límites duplicados", "Límites aumentados"},
		{"macos", "en", "Premium.GetPremium.Double", "Double the Limit", "Increase the Limit"},
		{"weba", "pl", "PremiumPreviewLimits", "Podwojone limity", "Zwiększone limity"},
		{"webk", "zh-hans", "Premium.Boarding.Double.Title", "双倍上限", "更高上限"},
		{"webk", "en", "LimitReachedSharedFolderInvites",
			"You have reached the limit of **%1$d** links. You can double the limit to **%2$d** links by subscribing to **Telegram Premium**.",
			"You have reached the limit of **%1$d** links. You can increase the limit to **%2$d** links by subscribing to **Telegram Premium**."},
		// A key outside the table is never touched, even in a listed pack.
		{"ios", "en", "Premium.Stories.Quality.Text", "View video stories in double the resolution.", "View video stories in double the resolution."},
		// A language without phrases is left as is.
		{"tdesktop", "xx", "lng_file_size_limit2", "double", "double"},
	} {
		pack := domain.LangPack{LangPack: tc.pack, LangCode: tc.lang, Strings: []domain.LangPackString{
			{Key: tc.key, Value: tc.in},
			{Key: tc.key + "_plural", Pluralized: true, OneValue: tc.in, OtherValue: tc.in},
		}}
		got := neutralLimitTexts.apply(pack)
		if got.Strings[0].Value != tc.want {
			t.Errorf("%s/%s %s\n got: %q\nwant: %q", tc.pack, tc.lang, tc.key, got.Strings[0].Value, tc.want)
		}
	}

	// Every plural form is rewritten.
	plural := neutralLimitTexts.apply(domain.LangPack{LangPack: "tdesktop", LangCode: "pl", Strings: []domain.LangPackString{{
		Key: "lng_filters_limit2", Pluralized: true,
		OneValue:   "Możesz podwoić ten limit do **{count}** folderów, subskrybując **Telegram Premium**.",
		FewValue:   "Możesz podwoić ten limit do **{count}** folderów, subskrybując **Telegram Premium**.",
		ManyValue:  "Możesz podwoić ten limit do **{count}** folderów, subskrybując **Telegram Premium**.",
		OtherValue: "Możesz podwoić ten limit do **{count}** folderów, subskrybując **Telegram Premium**.",
	}}})
	want := "Możesz zwiększyć ten limit do **{count}** folderów, subskrybując **Telegram Premium**."
	item := plural.Strings[0]
	for _, got := range []string{item.OneValue, item.FewValue, item.ManyValue, item.OtherValue} {
		if got != want {
			t.Errorf("plural form = %q, want %q", got, want)
		}
	}
}

func TestServiceServesNeutralLimitTextsAndBumpsVersion(t *testing.T) {
	ctx := context.Background()
	packs := memory.NewLangPackStore()
	for _, pack := range []domain.LangPack{
		{LangPack: "tdesktop", LangCode: "en", Version: 100, Strings: []domain.LangPackString{
			{Key: "lng_file_size_limit2", Value: "You can double this limit to {size} per document by subscribing to **Telegram Premium**."},
			{Key: "lng_premium_summary_subtitle_double_limits", Value: "Doubled Limits"},
			{Key: "lng_settings_chat_quick_action_reply", Value: "Reply with double click"},
		}},
		{LangPack: "tdesktop", LangCode: "uk", Version: 90, Strings: []domain.LangPackString{
			{Key: "lng_file_size_limit2", Value: "Ви можете подвоїти цей ліміт до {size} на файл із підпискою на **Telegram Premium**."},
			{Key: "lng_premium_summary_subtitle_double_limits", Value: "Подвоєння лімітів"},
		}},
		{LangPack: "android", LangCode: "de", Version: 200, Strings: []domain.LangPackString{
			{Key: "PremiumPreviewLimits", Value: "Limits verdoppelt"},
			{Key: "PremiumPreviewUploadsDescription", Value: "Verdopplung der Upload-Größe auf 4 GB pro Datei, kein Speicherplatz-Limit."},
		}},
	} {
		if err := packs.UpsertPack(ctx, pack); err != nil {
			t.Fatal(err)
		}
	}
	// The previous release stored its epoch under the v1 rules.
	old, _ := json.Marshal(premiumLimitsState{Fingerprint: "premium-limits-v1:" + premiumtext.DefaultLimits().Normalized().Fingerprint(), Epoch: 1})
	if err := packs.PutLangPackProjectionState(ctx, premiumLimitsStateKey, string(old)); err != nil {
		t.Fatal(err)
	}

	svc := NewService(packs, WithPremiumLimits(premiumtext.DefaultLimits()))
	if bump, err := svc.SyncPremiumLimitsVersion(ctx); err != nil || bump != 2 {
		t.Fatalf("sync after rule change = %d, %v; want 2", bump, err)
	}
	brand := func(s string) string { return branding.UserVisibleText(s, branding.PublicBaseURL()) }

	// A client still on the v1 projection (version 101) gets the new copy.
	diff, err := svc.GetDifference(ctx, "tdesktop", "en", 101)
	if err != nil || diff.Version != 102 {
		t.Fatalf("difference from v1 projection = %+v, %v", diff, err)
	}
	for key, want := range map[string]string{
		"lng_file_size_limit2":                       brand("You can increase this limit to {size} per document by subscribing to **Telegram Premium**."),
		"lng_premium_summary_subtitle_double_limits": "Increased Limits",
		"lng_settings_chat_quick_action_reply":       "Reply with double click",
	} {
		if got := stringValue(diff.Strings, key); got != want {
			t.Errorf("en %s = %q, want %q", key, got, want)
		}
	}
	if diff, err := svc.GetDifference(ctx, "tdesktop", "en", 102); err != nil || len(diff.Strings) != 0 {
		t.Fatalf("difference from current = %d strings, %v", len(diff.Strings), err)
	}

	uk, err := svc.GetStrings(ctx, "tdesktop", "uk", []string{"lng_file_size_limit2", "lng_premium_summary_subtitle_double_limits"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := stringValue(uk.Strings, "lng_file_size_limit2"), brand("Ви можете збільшити цей ліміт до {size} на файл із підпискою на **Telegram Premium**."); got != want {
		t.Errorf("uk file size = %q, want %q", got, want)
	}
	if got := stringValue(uk.Strings, "lng_premium_summary_subtitle_double_limits"); got != "Збільшені ліміти" {
		t.Errorf("uk title = %q", got)
	}

	// The ratio-neutral copy and the configured numbers combine.
	de, err := svc.GetLangPack(ctx, "android", "de")
	if err != nil {
		t.Fatal(err)
	}
	if got := stringValue(de.Strings, "PremiumPreviewLimits"); got != "Erhöhte Limits" {
		t.Errorf("de title = %q", got)
	}
	if got, want := stringValue(de.Strings, "PremiumPreviewUploadsDescription"), "Erhöhung der Upload-Größe auf 1 GB pro Datei, kein Speicherplatz-Limit."; got != want {
		t.Errorf("de uploads = %q, want %q", got, want)
	}

	// Same rules after a restart: no further bump.
	restarted := NewService(packs, WithPremiumLimits(premiumtext.DefaultLimits()))
	if bump, err := restarted.SyncPremiumLimitsVersion(ctx); err != nil || bump != 2 {
		t.Fatalf("restart sync = %d, %v; want 2", bump, err)
	}

	// The fingerprint carries the table digest, so editing the table bumps.
	if !strings.Contains(premiumLimitRulesFingerprint(premiumtext.DefaultLimits().Normalized()), neutralLimitTexts.digest) {
		t.Fatal("fingerprint does not cover the neutral limit table")
	}

	// Without the Premium copy projection nothing is rewritten.
	plain := NewService(packs)
	full, err := plain.GetLangPack(ctx, "tdesktop", "en")
	if err != nil || full.Version != 100 || stringValue(full.Strings, "lng_premium_summary_subtitle_double_limits") != "Doubled Limits" {
		t.Fatalf("plain service = v%d %q, %v", full.Version, stringValue(full.Strings, "lng_premium_summary_subtitle_double_limits"), err)
	}
}
