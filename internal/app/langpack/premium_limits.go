package langpack

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"telesrv/internal/premiumtext"
)

// Premium limit copy.
//
// The upstream langpacks are Telegram's own exports, so the Premium strings
// that carry a number baked into the text ("Up to 1000 channels, 30
// folders...", "4 GB per each document") describe Telegram's limits, not
// this server's. The work is split in two:
//
//   - at fetch time (ProcessSeedDirectory) every number such a string is
//     known to contain becomes a limit token that still carries the upstream
//     text: ⟦count:channels:1.000⟧, ⟦size:premium:4 GB⟧;
//   - at seed time (FillValues) each token becomes this server's number,
//     written in the digit script, grouping and unit spelling of the
//     upstream text it replaces.
//
// The rules below are keyed by string key and by the upstream number, not by
// the English sentence, so a new export never silently brings Telegram's
// numbers back: the coverage test runs them over every upstream language.
//
// Strings that take their numbers from app config through placeholders
// ({count}, %1$d, {limit}) need no rewrite and are not listed.

type limitSlot struct {
	// name is the slot in the count token (⟦count:<name>:<upstream>⟧).
	name string
	// originals are the numbers the upstream text uses for this limit.
	originals []int64
	// value returns this server's number; nil keeps the upstream number
	// (client-side limits such as the account count) and emits no token.
	value func(premiumtext.Limits) int64
}

type premiumLimitRule struct {
	// counts rewrites plain numbers ("1000 channels").
	counts []limitSlot
	// sizes rewrites file sizes ("2 GB" free, "4 GB" Premium).
	sizes bool
}

var (
	slotChannels = limitSlot{name: "channels", originals: []int64{1000}, value: func(l premiumtext.Limits) int64 { return int64(l.Channels.Premium) }}
	slotFolders  = limitSlot{name: "folders", originals: []int64{30, 20}, value: func(l premiumtext.Limits) int64 { return int64(l.DialogFilters.Premium) }}
	slotPins     = limitSlot{name: "pins", originals: []int64{10}, value: func(l premiumtext.Limits) int64 { return int64(l.DialogsPinned.Premium) }}
	slotLinks    = limitSlot{name: "links", originals: []int64{20}, value: func(l premiumtext.Limits) int64 { return int64(l.PublicChannels.Premium) }}
	slotGifs     = limitSlot{name: "gifs", originals: []int64{400}, value: func(l premiumtext.Limits) int64 { return int64(l.SavedGifs.Premium) }}
	slotStickers = limitSlot{name: "stickers", originals: []int64{10}, value: func(l premiumtext.Limits) int64 { return int64(l.FavedStickers.Premium) }}
	slotAccounts = limitSlot{name: "accounts", originals: []int64{4}}

	limitSlotsByName = map[string]limitSlot{
		slotChannels.name: slotChannels,
		slotFolders.name:  slotFolders,
		slotPins.name:     slotPins,
		slotLinks.name:    slotLinks,
		slotGifs.name:     slotGifs,
		slotStickers.name: slotStickers,
	}

	doubleLimitsRule = premiumLimitRule{counts: []limitSlot{slotChannels, slotFolders, slotPins, slotLinks, slotAccounts}}
	sizeRule         = premiumLimitRule{sizes: true}
)

// premiumLimitRules maps pack -> string key -> rule.
var premiumLimitRules = map[string]map[string]premiumLimitRule{
	"tdesktop": {
		"lng_premium_summary_about_double_limits": doubleLimitsRule,
		"lng_premium_summary_about_more_upload":   sizeRule,
	},
	"android": {
		"PremiumPreviewUploadsDescription":       sizeRule,
		"GalleryAccessAllowAccessTextNonPremium": sizeRule,
		"GalleryAccessAllowAccessTextPremium":    sizeRule,
	},
	"ios": {
		"Premium.DoubledLimitsInfo":              doubleLimitsRule,
		"Premium.Limits.GroupsAndChannelsInfo":   {counts: []limitSlot{slotChannels}},
		"Premium.Limits.FoldersInfo":             {counts: []limitSlot{slotFolders}},
		"Premium.Limits.PinnedChatsInfo":         {counts: []limitSlot{slotPins}},
		"Premium.Limits.PublicLinksInfo":         {counts: []limitSlot{slotLinks}},
		"Premium.Limits.SavedGifsInfo":           {counts: []limitSlot{slotGifs}},
		"Premium.Limits.FavedStickersInfo":       {counts: []limitSlot{slotStickers}},
		"Premium.UploadSizeInfo":                 sizeRule,
		"Conversation.UploadFileTooLarge":        sizeRule,
		"Conversation.PremiumUploadFileTooLarge": sizeRule,
		"Attachment.FilesIntro":                  sizeRule,
		"Attachment.MediaAccessText":             sizeRule,
		"Attachment.MediaAccessStoryText":        sizeRule,
		"SharedMedia.EmptyFilesText":             sizeRule,
	},
	// Web A strings fill keys missing from the Desktop/Android/iOS packs.
	"weba": {
		"PremiumPreviewUploadsDescription": sizeRule,
	},
}

// Upstream file sizes, in MB: Telegram's free limit (2 GB, some
// translations still say 1.5 GB / 1500 MB) and its Premium limit (4 GB).
var (
	upstreamFreeSizesMB    = []int64{1500, 1536, 2000, 2048}
	upstreamPremiumSizesMB = []int64{4000, 4096}
)

const (
	sizeTierFree    = "free"
	sizeTierPremium = "premium"
)

// tokenizePremiumLimits applies one rule to one upstream string at fetch
// time. matched reports whether every number the rule expects was found
// (the coverage test uses it to prove each language is covered).
func tokenizePremiumLimits(text string, rule premiumLimitRule) (string, bool) {
	if rule.sizes {
		return tokenizeSizes(text)
	}
	return tokenizeCounts(text, rule.counts)
}

// rewritePremiumLimits is tokenize then fill: the text a client gets for
// this upstream string on a server with these limits.
func rewritePremiumLimits(text string, rule premiumLimitRule, limits premiumtext.Limits) (string, bool) {
	tokenized, matched := tokenizePremiumLimits(text, rule)
	filled, err := FillValues{Limits: limits}.normalized().fill(tokenized)
	if err != nil {
		return text, false
	}
	return filled, matched
}

const (
	groupSeps = `.,\x{00A0}\x{202F}\x{066C} '`
	digitsRe  = `[0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]`
)

// numberRE matches a whole number, with optional thousands grouping
// ("1000", "1.000", "1 000", "١٠٠٠").
var numberRE = regexp.MustCompile(digitsRe + `{1,3}(?:[` + groupSeps + `]` + digitsRe + `{3})+|` + digitsRe + `+`)

type numberToken struct {
	start, end int
	value      int64
	text       string
}

func findNumbers(text string) []numberToken {
	var out []numberToken
	for _, loc := range numberRE.FindAllStringIndex(text, -1) {
		raw := text[loc[0]:loc[1]]
		// A digit right before or after belongs to a different number
		// shape (a decimal, "x10"); only whole numbers count.
		if loc[0] > 0 {
			if r, _ := utf8.DecodeLastRuneInString(text[:loc[0]]); isDigitRune(r) {
				continue
			}
		}
		value, ok := parseDigits(raw)
		if !ok {
			continue
		}
		out = append(out, numberToken{start: loc[0], end: loc[1], value: value, text: raw})
	}
	return out
}

func isDigitRune(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 0x0660 && r <= 0x0669) || (r >= 0x06F0 && r <= 0x06F9)
}

func digitValue(r rune) (int64, bool) {
	switch {
	case r >= '0' && r <= '9':
		return int64(r - '0'), true
	case r >= 0x0660 && r <= 0x0669:
		return int64(r - 0x0660), true
	case r >= 0x06F0 && r <= 0x06F9:
		return int64(r - 0x06F0), true
	}
	return 0, false
}

func parseDigits(raw string) (int64, bool) {
	var value int64
	digits := 0
	for _, r := range raw {
		d, ok := digitValue(r)
		if !ok {
			continue
		}
		value = value*10 + d
		digits++
		if digits > 12 {
			return 0, false
		}
	}
	return value, digits > 0
}

// formatLike renders value in the digit script and thousands separator of
// the upstream token it replaces.
func formatLike(value int64, like string) string {
	var zero rune = '0'
	var sep string
	for _, r := range like {
		if r >= 0x0660 && r <= 0x0669 {
			zero = 0x0660
		} else if r >= 0x06F0 && r <= 0x06F9 {
			zero = 0x06F0
		} else if !isDigitRune(r) && sep == "" {
			sep = string(r)
		}
	}
	plain := strconv.FormatInt(value, 10)
	if sep != "" && len(plain) > 3 {
		var b strings.Builder
		lead := len(plain) % 3
		if lead == 0 {
			lead = 3
		}
		b.WriteString(plain[:lead])
		for i := lead; i < len(plain); i += 3 {
			b.WriteString(sep)
			b.WriteString(plain[i : i+3])
		}
		plain = b.String()
	}
	if zero == '0' {
		return plain
	}
	var b strings.Builder
	for _, r := range plain {
		if r >= '0' && r <= '9' {
			b.WriteRune(zero + (r - '0'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func containsValue(values []int64, v int64) bool {
	for _, candidate := range values {
		if candidate == v {
			return true
		}
	}
	return false
}

// tokenizeCounts maps the numbers found in text onto the rule's slots. A
// number that fits exactly one slot is assigned first; the rest take the
// first free slot they fit, in slot order, so a translation that reorders
// the list or repeats a number ("20 folders ... 20 links") still maps right.
// Each assigned number of a slot this server sets becomes a count token.
func tokenizeCounts(text string, slots []limitSlot) (string, bool) {
	tokens := findNumbers(text)
	assigned := make([]int, len(tokens))
	for i := range assigned {
		assigned[i] = -1
	}
	used := make([]bool, len(slots))
	for i, tok := range tokens {
		only := -1
		for j, slot := range slots {
			if containsValue(slot.originals, tok.value) {
				if only != -1 {
					only = -2
					break
				}
				only = j
			}
		}
		if only >= 0 && !used[only] {
			assigned[i] = only
			used[only] = true
		}
	}
	for i, tok := range tokens {
		if assigned[i] != -1 {
			continue
		}
		for j, slot := range slots {
			if !used[j] && containsValue(slot.originals, tok.value) {
				assigned[i] = j
				used[j] = true
				break
			}
		}
	}
	// Every slot this server sets must be found; kept slots (accounts) may
	// be missing from a translation.
	matched := true
	for j, ok := range used {
		if slots[j].value != nil {
			matched = matched && ok
		}
	}
	var b strings.Builder
	last := 0
	for i, tok := range tokens {
		j := assigned[i]
		if j < 0 || slots[j].value == nil {
			continue
		}
		b.WriteString(text[last:tok.start])
		b.WriteString(makeToken(tokenCount, slots[j].name, tok.text))
		last = tok.end
	}
	if last == 0 {
		return text, matched
	}
	b.WriteString(text[last:])
	return b.String(), matched
}

// fillCount renders a count token: this server's number for the slot in
// the shape of the upstream number.
func fillCount(slotName, upstream string, limits premiumtext.Limits) (string, bool) {
	slot, ok := limitSlotsByName[slotName]
	if !ok || slot.value == nil {
		return "", false
	}
	original, ok := parseDigits(upstream)
	if !ok {
		return "", false
	}
	next := slot.value(limits)
	if next <= 0 || next == original {
		return upstream, true
	}
	return formatLike(next, upstream), true
}

// sizeRE matches a number followed by a size unit: "4 GB", "4GB", "2 Go",
// "٤ ج.ب", "2 ג\"ב", "2\ngigatavun", "1.5G", "1500 MB".
var sizeRE = regexp.MustCompile(`(` + digitsRe + `+(?:[.,]` + digitsRe + `+)?)([\s\x{00A0}\x{202F}]*)([\p{L}][\p{L}."]*)`)

// sizeExactRE is sizeRE anchored to a whole size token's upstream text.
var sizeExactRE = regexp.MustCompile(`^` + sizeRE.String() + `$`)

// unitPrefixes maps the gigabyte spelling of a unit to the megabyte one,
// longest first. Matching is on the start of the unit word, so suffixes
// stay ("GB'dan" -> "MB'dan", "GB보다" -> "MB보다").
var unitPrefixes = [][2]string{
	{"giga", "mega"}, {"Giga", "Mega"}, {"гига", "мега"}, {"Гига", "Мега"}, {"гіга", "мега"},
	{"گیگا", "مگا"}, {"جيجا", "ميجا"}, {"ج.ب", "م.ب"}, {"ג\"ב", "מ\"ב"},
	{"G", "M"}, {"g", "m"}, {"Г", "М"}, {"г", "м"},
}

// unitScale returns 1024 for a gigabyte unit and 1 for a megabyte unit.
// Abbreviations must be exactly two Latin or Cyrillic letters ("GB", "Go",
// "Gt", "ГБ", "MB") or a lone capital G/M ("1.5G"), so an ordinary word
// after a number ("4 gifts") is never taken for a size.
func unitScale(unit string) (int64, bool) {
	lower := strings.ToLower(unit)
	for _, p := range unitPrefixes {
		if utf8.RuneCountInString(p[0]) < 2 {
			continue
		}
		if strings.HasPrefix(lower, strings.ToLower(p[0])) {
			return 1024, true
		}
		if strings.HasPrefix(lower, strings.ToLower(p[1])) {
			return 1, true
		}
	}
	var abbr []rune
	for _, r := range unit {
		if !unicode.In(r, unicode.Latin, unicode.Cyrillic) {
			break
		}
		abbr = append(abbr, r)
	}
	if len(abbr) == 1 && (abbr[0] == 'G' || abbr[0] == 'M') {
		abbr = append(abbr, 'B')
	}
	if len(abbr) != 2 {
		return 0, false
	}
	switch unicode.ToLower(abbr[0]) {
	case 'g', 'г':
		return 1024, true
	case 'm', 'м':
		return 1, true
	}
	return 0, false
}

// convertUnit turns a GB unit word into the MB one (toMB) or back.
func convertUnit(unit string, toMB bool) string {
	for _, p := range unitPrefixes {
		from, to := p[0], p[1]
		if !toMB {
			from, to = to, from
		}
		if strings.HasPrefix(unit, from) {
			return to + unit[len(from):]
		}
	}
	return unit
}

// cyrillicSizeWord reports a spelled-out Cyrillic unit ("гігабайти").
func cyrillicSizeWord(unit string) bool {
	lower := strings.ToLower(unit)
	for _, prefix := range []string{"гига", "гіга", "мега"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func parseSizeMB(number, unit string) (int64, bool) {
	scale, ok := unitScale(unit)
	if !ok {
		return 0, false
	}
	whole, frac := number, ""
	if i := strings.IndexAny(number, ".,"); i >= 0 {
		whole, frac = number[:i], number[i+1:]
	}
	w, ok := parseDigits(whole)
	if !ok {
		return 0, false
	}
	mb := w * scale
	if frac != "" {
		f, ok := parseDigits(frac)
		if !ok {
			return 0, false
		}
		div := int64(1)
		for range utf8.RuneCountInString(frac) {
			div *= 10
		}
		mb += f * scale / div
	}
	return mb, true
}

// upstreamSizeTier classifies an upstream size: Telegram's free limit or
// its Premium limit.
func upstreamSizeTier(number, unit string) (string, bool) {
	mb, ok := parseSizeMB(number, unit)
	if !ok {
		return "", false
	}
	switch {
	case containsValue(upstreamFreeSizesMB, mb):
		return sizeTierFree, true
	case containsValue(upstreamPremiumSizesMB, mb):
		return sizeTierPremium, true
	}
	return "", false
}

// tokenizeSizes turns Telegram's free (2 GB) and Premium (4 GB) file-size
// limits into size tokens that keep the upstream number and unit.
func tokenizeSizes(text string) (string, bool) {
	matches := sizeRE.FindAllStringSubmatchIndex(text, -1)
	var b strings.Builder
	last := 0
	found := false
	for _, m := range matches {
		number, unit := text[m[2]:m[3]], text[m[6]:m[7]]
		if m[0] > 0 {
			if r, _ := utf8.DecodeLastRuneInString(text[:m[0]]); isDigitRune(r) {
				continue
			}
		}
		tier, ok := upstreamSizeTier(number, unit)
		if !ok {
			continue
		}
		found = true
		b.WriteString(text[last:m[0]])
		b.WriteString(makeToken(tokenSize, tier, text[m[0]:m[1]]))
		last = m[1]
	}
	if last == 0 {
		return text, found
	}
	b.WriteString(text[last:])
	return b.String(), found
}

// fillSize renders a size token: this server's limit for the tier, keeping
// the unit spelling of the language and switching it to megabytes when the
// new size is not whole gigabytes.
func fillSize(tier, upstream string, limits premiumtext.Limits) (string, bool) {
	m := sizeExactRE.FindStringSubmatch(upstream)
	if m == nil {
		return "", false
	}
	number, space, unit := m[1], m[2], m[3]
	upstreamTier, ok := upstreamSizeTier(number, unit)
	if !ok || upstreamTier != tier {
		return "", false
	}
	next := limits.UploadMaxFileBytes.Default
	if tier == sizeTierPremium {
		next = limits.UploadMaxFileBytes.Premium
	}
	num, nextUnit := premiumtext.SizeParts(next)
	wasGB, _ := unitScale(unit)
	newUnit := unit
	switch {
	case cyrillicSizeWord(unit):
		// "гігабайти", "гигабайта": the word agrees with the number,
		// so a new number gets the neutral abbreviation instead.
		newUnit = "ГБ"
		if nextUnit == "MB" {
			newUnit = "МБ"
		}
	case (nextUnit == "MB") != (wasGB == 1):
		newUnit = convertUnit(unit, nextUnit == "MB")
	}
	n, _ := strconv.ParseInt(num, 10, 64)
	return formatLike(n, number) + space + newUnit, true
}
