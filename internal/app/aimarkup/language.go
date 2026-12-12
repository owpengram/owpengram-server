package aimarkup

import (
	"strings"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// LanguageName turns a Telegram to_lang code (ISO 639-1, sometimes with a
// region) into the English language name a model understands. Small models
// read bare codes badly: "uk" comes back as British English.
func LanguageName(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	switch code {
	case "":
		return ""
	case "zh", "zh-cn", "zh-hans", "zh-sg":
		return "Simplified Chinese"
	case "zh-tw", "zh-hant", "zh-hk", "zh-mo":
		return "Traditional Chinese"
	case "pt-br":
		return "Brazilian Portuguese"
	case "nb", "no":
		return "Norwegian Bokmål"
	case "fa":
		return "Persian (Farsi)"
	case "he", "iw":
		return "Hebrew"
	}
	tag, err := language.Parse(code)
	if err != nil {
		return code
	}
	if name := display.English.Languages().Name(tag); name != "" {
		return name
	}
	return code
}
