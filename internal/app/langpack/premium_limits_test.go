package langpack

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/premiumtext"
	"telesrv/internal/store/memory"
)

// customLimits differs from Telegram's number in every slot, so a missed
// rewrite always shows.
func customLimits() premiumtext.Limits {
	l := premiumtext.DefaultLimits()
	l.Channels.Premium = 1111
	l.DialogFilters.Premium = 33
	l.DialogsPinned.Premium = 11
	l.PublicChannels.Premium = 22
	l.SavedGifs.Premium = 444
	l.FavedStickers.Premium = 12
	l.UploadMaxFileBytes.Default = 300 << 20
	l.UploadMaxFileBytes.Premium = 3 << 30
	return l
}

func TestRewritePremiumLimitStrings(t *testing.T) {
	defaults := premiumtext.DefaultLimits()
	custom := customLimits()
	cases := []struct {
		name   string
		rule   premiumLimitRule
		limits premiumtext.Limits
		in     string
		want   string
	}{
		{"desktop double limits, defaults", doubleLimitsRule, defaults,
			"Up to 1000 channels, 30 folders, 10 pins, 20 public links, 4 accounts and more.",
			"Up to 1000 channels, 30 folders, 10 pins, 20 public links, 4 accounts and more."},
		{"desktop double limits, custom", doubleLimitsRule, custom,
			"Up to 1000 channels, 30 folders, 10 pins, 20 public links, 4 accounts and more.",
			"Up to 1111 channels, 33 folders, 11 pins, 22 public links, 4 accounts and more."},
		{"grouped thousands keep their separator", doubleLimitsRule, custom,
			"Bis zu 1.000 Kanäle, 30 Ordner, 10 Pins, 20 öffentliche Links, 4 Konten und mehr.",
			"Bis zu 1.111 Kanäle, 33 Ordner, 11 Pins, 22 öffentliche Links, 4 Konten und mehr."},
		{"reordered list maps by number", doubleLimitsRule, custom,
			"До 1 000 канала, 10 закачених ћаскања, 30 фасцикли, 20 јавних веза, 4 налога",
			"До 1 111 канала, 11 закачених ћаскања, 33 фасцикли, 22 јавних веза, 4 налога"},
		{"old 20 folders and 20 links", doubleLimitsRule, custom,
			"Up to 1000 channels, 20 folders, 10 pins, 20 public links",
			"Up to 1111 channels, 33 folders, 11 pins, 22 public links"},
		{"arabic-indic digits", doubleLimitsRule, custom,
			"ما يصل إلى ١٠٠٠ قناة و ٣٠ مجلدًا و١٠ تثبيتات و٢٠ رابطًا عامًا و٤ حسابات",
			"ما يصل إلى ١١١١ قناة و ٣٣ مجلدًا و١١ تثبيتات و٢٢ رابطًا عامًا و٤ حسابات"},
		{"single iOS limit", premiumLimitRule{counts: []limitSlot{slotGifs}}, custom,
			"Save up to 400 GIFs in your Favorite GIFs", "Save up to 444 GIFs in your Favorite GIFs"},
		{"premium size to whole GB", sizeRule, custom,
			"4 GB per each document, unlimited storage for your chats and media overall.",
			"3 GB per each document, unlimited storage for your chats and media overall."},
		{"default sizes", sizeRule, defaults,
			"4 GB per each document, unlimited storage.", "1 GB per each document, unlimited storage."},
		{"free and premium in one string", sizeRule, defaults,
			"Erhöhung der Upload-Größe von 2 GB auf 4 GB pro Datei.", "Erhöhung der Upload-Größe von 256 MB auf 1 GB pro Datei."},
		{"cyrillic unit to MB", sizeRule, defaults,
			"Не удалось отправить файл, так как он больше 2 ГБ: {name}", "Не удалось отправить файл, так как он больше 256 МБ: {name}"},
		{"french Go", sizeRule, defaults, "jusqu'à 2 Go chacune.", "jusqu'à 256 Mo chacune."},
		{"finnish word unit across a newline", sizeRule, defaults, "korkeintaan 2\ngigatavun kokoisia", "korkeintaan 256\nmegatavun kokoisia"},
		{"turkish suffix", sizeRule, defaults, "2 GB'dan büyük", "256 MB'dan büyük"},
		{"korean, no space", sizeRule, defaults, "각 문서당 4GB, 전체", "각 문서당 1GB, 전체"},
		{"arabic unit and digits", sizeRule, defaults, "حتى ٢ ج.ب لكل", "حتى ٢٥٦ م.ب لكل"},
		{"persian unit", sizeRule, defaults, "حجم هر یک\n2 گیگابایت", "حجم هر یک\n256 مگابایت"},
		{"megabyte upstream", sizeRule, defaults, "超过 1500 MB，每个文件必须小于 2 GB。", "超过 256 MB，每个文件必须小于 256 MB。"},
		{"nbsp before unit", sizeRule, defaults, "up to 2 GB each", "up to 256 MB each"},
		{"spelled-out cyrillic unit", sizeRule, defaults, "Файл має розмір понад 2 гігабайти, тому", "Файл має розмір понад 256 МБ, тому"},
		{"spelled-out cyrillic unit stays GB", sizeRule, defaults, "перевищує 4 гігабайти", "перевищує 1 ГБ"},
		{"spelled-out arabic unit", sizeRule, defaults, "أكبر من ٤ جيجابايت.", "أكبر من ١ جيجابايت."},
		{"spelled-out arabic unit to MB", sizeRule, defaults, "حتى 2 جيجابايت", "حتى 256 ميجابايت"},
		{"hebrew unit", sizeRule, defaults, "עד 2 ג\"ב כל אחד", "עד 256 מ\"ב כל אחד"},
		{"decimal and a lone G", sizeRule, defaults, "最大为1.5G的任意格式的文件", "最大为256M的任意格式的文件"},
		{"plain words after numbers stay", sizeRule, defaults, "Select up to 4 gifts", "Select up to 4 gifts"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := rewritePremiumLimits(tc.in, tc.rule, tc.limits.Normalized())
			if got != tc.want {
				t.Fatalf("rewrite\n in: %q\ngot: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestPremiumLimitRulesCoverEverySeededLanguage runs every rule over every
// language file this server ships and requires each Premium limit string to
// be fully rewritten: a new upstream export that changes a number shape
// fails here instead of shipping Telegram's numbers.
func TestPremiumLimitRulesCoverEverySeededLanguage(t *testing.T) {
	root := filepath.Join("..", "..", "..", "data", "langpack")
	if _, err := os.Stat(root); err != nil {
		t.Skipf("no seeded langpacks at %s: %v", root, err)
	}
	limits := customLimits().Normalized()
	var failures []string
	rewritten := map[string]int{}
	for pack, rules := range premiumLimitRules {
		files, err := filepath.Glob(filepath.Join(root, pack, "*.strings"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no %s langpacks (%v)", pack, err)
		}
		seenKeys := map[string]bool{}
		for _, file := range files {
			parsed, err := ParseTDesktopFile(file)
			if err != nil {
				t.Fatalf("parse %s: %v", file, err)
			}
			for _, item := range parsed.Strings {
				rule, ok := rules[item.Key]
				if !ok {
					continue
				}
				seenKeys[item.Key] = true
				for _, value := range []string{item.Value, item.ZeroValue, item.OneValue, item.TwoValue, item.FewValue, item.ManyValue, item.OtherValue} {
					if value == "" {
						continue
					}
					got, matched := rewritePremiumLimits(value, rule, limits)
					if !matched || got == value {
						failures = append(failures, filepath.Base(file)+" "+item.Key+": "+value)
						continue
					}
					rewritten[pack]++
				}
			}
		}
		for key := range rules {
			if !seenKeys[key] {
				failures = append(failures, pack+": rule for missing key "+key)
			}
		}
	}
	sort.Strings(failures)
	if len(failures) > 0 {
		t.Fatalf("%d Premium limit strings not rewritten:\n%s", len(failures), strings.Join(failures, "\n"))
	}
	t.Logf("rewritten strings per pack: %v", rewritten)
}

func seedPremiumPacks(t *testing.T, packs *memory.LangPackStore) {
	t.Helper()
	for _, pack := range []domain.LangPack{
		{LangPack: "tdesktop", LangCode: "en", Version: 100, Strings: []domain.LangPackString{
			{Key: "lng_premium_summary_about_double_limits", Value: "Up to 1000 channels, 30 folders, 10 pins, 20 public links, 4 accounts and more."},
			{Key: "lng_premium_summary_about_more_upload", Value: "4 GB per each document, unlimited storage for your chats and media overall."},
			{Key: "lng_settings_language", Value: "Language"},
		}},
		{LangPack: "tdesktop", LangCode: "uk", Version: 90, Strings: []domain.LangPackString{
			{Key: "lng_premium_summary_about_double_limits", Value: "1000 каналів, 30 папок, 10 прикріплених чатів, 20 посилань та більше."},
			{Key: "lng_premium_summary_about_more_upload", Value: "4 ГБ на один файл, необмежене сховище для ваших чатів і медіа."},
		}},
		{LangPack: "android", LangCode: "en", Version: 200, Strings: []domain.LangPackString{
			{Key: "PremiumPreviewUploadsDescription", Value: "4 GB per each document, unlimited storage for your chats and media overall."},
			{Key: "GalleryAccessAllowAccessTextNonPremium", Value: "Share an unlimited number of photos\nand videos of up to 2 GB each."},
		}},
		{LangPack: "ios", LangCode: "en", Version: 300, Strings: []domain.LangPackString{
			{Key: "Premium.Limits.GroupsAndChannelsInfo", Value: "Join up to 1000 channels and large groups"},
			{Key: "Conversation.UploadFileTooLarge", Value: "File could not be sent, because it is larger than 2 GB.\n\nYou can send as many files as you like, but each must be smaller than 2 GB."},
		}},
		{LangPack: "webk", LangCode: "en", Version: 400, Strings: []domain.LangPackString{
			{Key: "Premium.Boarding.Double.Info", Value: "Up to %1$@ channels, %2$@ folders, %3$@ pins, %4$@ public links and more."},
		}},
	} {
		if err := packs.UpsertPack(context.Background(), pack); err != nil {
			t.Fatalf("seed %s/%s: %v", pack.LangPack, pack.LangCode, err)
		}
	}
}

func TestServiceServesConfiguredPremiumLimitsPerPlatform(t *testing.T) {
	ctx := context.Background()
	packs := memory.NewLangPackStore()
	seedPremiumPacks(t, packs)

	svc := NewService(packs, WithPremiumLimits(premiumtext.DefaultLimits()))
	if bump, err := svc.SyncPremiumLimitsVersion(ctx); err != nil || bump != 1 {
		t.Fatalf("first sync = %d, %v; want 1", bump, err)
	}
	for _, tc := range []struct {
		pack, code, key, want string
		version               int
	}{
		{"tdesktop", "en", "lng_premium_summary_about_more_upload", "1 GB per each document, unlimited storage for your chats and media overall.", 101},
		{"tdesktop", "en", "lng_premium_summary_about_double_limits", "Up to 1000 channels, 30 folders, 10 pins, 20 public links, 4 accounts and more.", 101},
		{"tdesktop", "uk", "lng_premium_summary_about_more_upload", "1 ГБ на один файл, необмежене сховище для ваших чатів і медіа.", 91},
		{"android", "en", "PremiumPreviewUploadsDescription", "1 GB per each document, unlimited storage for your chats and media overall.", 201},
		{"android", "en", "GalleryAccessAllowAccessTextNonPremium", "Share an unlimited number of photos\nand videos of up to 256 MB each.", 201},
		{"ios", "en", "Conversation.UploadFileTooLarge", "File could not be sent, because it is larger than 256 MB.\n\nYou can send as many files as you like, but each must be smaller than 256 MB.", 301},
		{"webk", "en", "Premium.Boarding.Double.Info", "Up to %1$@ channels, %2$@ folders, %3$@ pins, %4$@ public links and more.", 401},
	} {
		full, err := svc.GetLangPack(ctx, tc.pack, tc.code)
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.pack, tc.code, err)
		}
		if got := stringValue(full.Strings, tc.key); got != tc.want {
			t.Errorf("%s/%s %s = %q, want %q", tc.pack, tc.code, tc.key, got, tc.want)
		}
		if full.Version != tc.version {
			t.Errorf("%s/%s version = %d, want %d", tc.pack, tc.code, full.Version, tc.version)
		}
		selected, err := svc.GetStrings(ctx, tc.pack, tc.code, []string{tc.key})
		if err != nil || stringValue(selected.Strings, tc.key) != tc.want {
			t.Errorf("%s/%s getStrings %s = %q, %v", tc.pack, tc.code, tc.key, stringValue(selected.Strings, tc.key), err)
		}
	}

	// A client holding the upstream text (version 100) gets the rewrite.
	diff, err := svc.GetDifference(ctx, "tdesktop", "en", 100)
	if err != nil || diff.Version != 101 || stringValue(diff.Strings, "lng_premium_summary_about_more_upload") == "" {
		t.Fatalf("difference from upstream = %+v, %v", diff, err)
	}
	if diff, err := svc.GetDifference(ctx, "tdesktop", "en", 101); err != nil || len(diff.Strings) != 0 {
		t.Fatalf("difference from current = %d strings, %v", len(diff.Strings), err)
	}

	// Same limits after a restart: same versions.
	restarted := NewService(packs, WithPremiumLimits(premiumtext.DefaultLimits()))
	if bump, err := restarted.SyncPremiumLimitsVersion(ctx); err != nil || bump != 1 {
		t.Fatalf("restart sync = %d, %v; want 1", bump, err)
	}

	// The operator changes the limits: numbers follow, versions move up,
	// and clients on the previous rewrite get the new text.
	changed := customLimits()
	reconfigured := NewService(packs, WithPremiumLimits(changed))
	if bump, err := reconfigured.SyncPremiumLimitsVersion(ctx); err != nil || bump != 2 {
		t.Fatalf("reconfigured sync = %d, %v; want 2", bump, err)
	}
	diff, err = reconfigured.GetDifference(ctx, "tdesktop", "en", 101)
	if err != nil || diff.Version != 102 {
		t.Fatalf("difference after reconfigure = %+v, %v", diff, err)
	}
	for key, want := range map[string]string{
		"lng_premium_summary_about_double_limits": "Up to 1111 channels, 33 folders, 11 pins, 22 public links, 4 accounts and more.",
		"lng_premium_summary_about_more_upload":   "3 GB per each document, unlimited storage for your chats and media overall.",
	} {
		if got := stringValue(diff.Strings, key); got != want {
			t.Errorf("reconfigured %s = %q, want %q", key, got, want)
		}
	}
	uk, err := reconfigured.GetLangPack(ctx, "tdesktop", "uk")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := stringValue(uk.Strings, "lng_premium_summary_about_double_limits"), "1111 каналів, 33 папок, 11 прикріплених чатів, 22 посилань та більше."; got != want {
		t.Errorf("uk double limits = %q, want %q", got, want)
	}
	ios, err := reconfigured.GetLangPack(ctx, "ios", "en")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := stringValue(ios.Strings, "Conversation.UploadFileTooLarge"), "File could not be sent, because it is larger than 300 MB.\n\nYou can send as many files as you like, but each must be smaller than 300 MB."; got != want {
		t.Errorf("ios upload too large = %q, want %q", got, want)
	}

	// Without the option nothing is rewritten and versions stay upstream.
	plain := NewService(packs)
	full, err := plain.GetLangPack(ctx, "tdesktop", "en")
	if err != nil || full.Version != 100 || !strings.HasPrefix(stringValue(full.Strings, "lng_premium_summary_about_more_upload"), "4 GB") {
		t.Fatalf("plain service = v%d %q, %v", full.Version, stringValue(full.Strings, "lng_premium_summary_about_more_upload"), err)
	}
}
