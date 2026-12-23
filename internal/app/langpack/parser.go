package langpack

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

var langPackNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
var langCodeRE = regexp.MustCompile(`^[a-z0-9]{1,16}(?:-[a-z0-9]{1,16})*$`)

// ParseTDesktopFile 解析客户端 .strings 文件为 domain 语言包。
func ParseTDesktopFile(path string) (domain.LangPack, error) {
	pack, err := packFromFilename(path)
	if err != nil {
		return domain.LangPack{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return domain.LangPack{}, fmt.Errorf("read langpack %q: %w", path, err)
	}

	plain := make([]domain.LangPackString, 0)
	plurals := make(map[string]*domain.LangPackString)
	pluralOrder := make([]string, 0)
	text := string(data)
	for _, m := range tdesktopStringIndexes(text) {
		key := unquoteTDesktop(text[m[2]:m[3]])
		value := unquoteTDesktop(text[m[4]:m[5]])
		base, plural := splitPluralKey(key)
		if plural == "" {
			plain = append(plain, domain.LangPackString{Key: key, Value: value})
			continue
		}
		item, ok := plurals[base]
		if !ok {
			plurals[base] = &domain.LangPackString{Key: base, Pluralized: true}
			item = plurals[base]
			pluralOrder = append(pluralOrder, base)
		}
		setPluralValue(item, plural, value)
	}

	pack.Strings = make([]domain.LangPackString, 0, len(plain)+len(pluralOrder))
	pack.Strings = append(pack.Strings, plain...)
	for _, key := range pluralOrder {
		pack.Strings = append(pack.Strings, *plurals[key])
	}
	return pack, nil
}

// tdesktopStringIndexes finds every `"key" = "value";` pair of a .strings
// file and returns, per pair, the same index slice that
// regexp.FindAllStringSubmatchIndex gives for
//
//	(?s)"((?:\\.|[^"\\])*)"\s*=\s*"((?:\\.|[^"\\])*)";
//
// (whole match, raw key, raw value), which is what was used here before. It
// is a plain byte scan because that regexp took about 80% of a fresh
// server's langpack seed (1.5M strings): roughly 17 s of 22 on a 4-thread
// laptop. A pair can only start at a quote; when the text from one quote is
// not a pair, the scan goes on from the next quote, as the regexp's
// leftmost-first search does. TestTDesktopStringIndexesMatchRegexp holds it
// to the regexp.
func tdesktopStringIndexes(text string) [][]int {
	matches := make([][]int, 0, strings.Count(text, "\n")+1)
	for i := 0; ; {
		open := strings.IndexByte(text[i:], '"')
		if open < 0 {
			return matches
		}
		open += i
		if m, ok := tdesktopStringAt(text, open); ok {
			matches = append(matches, m)
			i = m[1]
			continue
		}
		i = open + 1
	}
}

// tdesktopStringAt matches one pair whose key's opening quote is at open.
func tdesktopStringAt(text string, open int) ([]int, bool) {
	keyEnd := tdesktopLiteralEnd(text, open+1)
	if keyEnd < 0 {
		return nil, false
	}
	j := skipRegexpSpace(text, keyEnd+1)
	if j >= len(text) || text[j] != '=' {
		return nil, false
	}
	j = skipRegexpSpace(text, j+1)
	if j >= len(text) || text[j] != '"' {
		return nil, false
	}
	valueEnd := tdesktopLiteralEnd(text, j+1)
	if valueEnd < 0 || valueEnd+1 >= len(text) || text[valueEnd+1] != ';' {
		return nil, false
	}
	return []int{open, valueEnd + 2, open + 1, keyEnd, j + 1, valueEnd}, true
}

// tdesktopLiteralEnd returns the index of the quote closing a literal whose
// body starts at i, or -1. A backslash always takes the next character with
// it, so `\"` and `\\` never end the literal. Stepping over one byte after
// the backslash is enough even when it starts a multi-byte character: UTF-8
// continuation bytes are never a quote or a backslash.
func tdesktopLiteralEnd(text string, i int) int {
	for i < len(text) {
		switch text[i] {
		case '"':
			return i
		case '\\':
			if i+1 >= len(text) {
				return -1
			}
			i += 2
		default:
			i++
		}
	}
	return -1
}

// skipRegexpSpace skips what regexp's \s matches: [\t\n\f\r ].
func skipRegexpSpace(text string, i int) int {
	for i < len(text) {
		switch text[i] {
		case '\t', '\n', '\f', '\r', ' ':
			i++
		default:
			return i
		}
	}
	return i
}

func packFromFilename(path string) (domain.LangPack, error) {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	idx := strings.LastIndex(name, "_v")
	if idx <= 0 || idx+2 >= len(name) {
		return domain.LangPack{}, fmt.Errorf("invalid langpack filename %q", filepath.Base(path))
	}
	version, err := strconv.Atoi(name[idx+2:])
	if err != nil {
		return domain.LangPack{}, fmt.Errorf("parse langpack version %q: %w", name[idx+2:], err)
	}

	head := name[:idx]
	dirPack := filepath.Base(filepath.Dir(path))
	prefix := dirPack + "_"
	langPack := ""
	langCode := ""
	if dirPack != "." && dirPack != "" && strings.HasPrefix(head, prefix) {
		langPack = dirPack
		langCode = strings.TrimPrefix(head, prefix)
	} else {
		sep := strings.Index(head, "_")
		if sep <= 0 || sep+1 >= len(head) {
			return domain.LangPack{}, fmt.Errorf("invalid langpack filename %q", filepath.Base(path))
		}
		langPack = head[:sep]
		langCode = head[sep+1:]
	}
	if langPack == "" || langCode == "" {
		return domain.LangPack{}, fmt.Errorf("invalid langpack filename %q", filepath.Base(path))
	}
	langPack = normalizePack(langPack)
	langCode = normalizeCode(langCode)
	if !langPackNameRE.MatchString(langPack) {
		return domain.LangPack{}, fmt.Errorf("invalid langpack name %q in %q", langPack, filepath.Base(path))
	}
	if len(langCode) > 64 || !langCodeRE.MatchString(langCode) {
		return domain.LangPack{}, fmt.Errorf("invalid language code %q in %q", langCode, filepath.Base(path))
	}
	if version <= 0 || version > math.MaxInt32 {
		return domain.LangPack{}, fmt.Errorf("invalid langpack version %d in %q", version, filepath.Base(path))
	}
	return domain.LangPack{
		LangPack: langPack,
		LangCode: langCode,
		Version:  version,
	}, nil
}

func splitPluralKey(key string) (base, plural string) {
	for _, suffix := range []string{"#zero", "#one", "#two", "#few", "#many", "#other"} {
		if strings.HasSuffix(key, suffix) {
			return strings.TrimSuffix(key, suffix), strings.TrimPrefix(suffix, "#")
		}
	}
	return key, ""
}

func setPluralValue(item *domain.LangPackString, plural, value string) {
	switch plural {
	case "zero":
		item.ZeroValue = value
	case "one":
		item.OneValue = value
	case "two":
		item.TwoValue = value
	case "few":
		item.FewValue = value
	case "many":
		item.ManyValue = value
	case "other":
		item.OtherValue = value
	}
}

func unquoteTDesktop(s string) string {
	v, err := strconv.Unquote(`"` + s + `"`)
	if err != nil {
		return s
	}
	return v
}
