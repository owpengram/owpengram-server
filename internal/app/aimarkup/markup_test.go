package aimarkup

import (
	"errors"
	"reflect"
	"testing"
	"unicode/utf16"

	"telesrv/internal/domain"
)

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// sub returns the UTF-16 slice [offset, offset+length) of s.
func sub(s string, offset, length int) string {
	u := utf16.Encode([]rune(s))
	return string(utf16.Decode(u[offset : offset+length]))
}

func TestTokenizeIsLenientAboutModelSpelling(t *testing.T) {
	got := Tokenize("a < x1 >b</X1> {{ 2 }} ｛｛3｝｝ <x>c")
	want := []Token{
		{Kind: TokenText, Text: "a "},
		{Kind: TokenOpen, N: 1},
		{Kind: TokenText, Text: "b"},
		{Kind: TokenClose, N: 1},
		{Kind: TokenText, Text: " "},
		{Kind: TokenPlaceholder, N: 2},
		{Kind: TokenText, Text: " "},
		{Kind: TokenPlaceholder, N: 3},
		{Kind: TokenText, Text: " <x>c"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Tokenize = %#v\nwant %#v", got, want)
	}
	if StripMarkup("  <x1>Hello</x1> {{1}} world ") != "Hello  world" {
		t.Fatalf("StripMarkup = %q", StripMarkup("  <x1>Hello</x1> {{1}} world "))
	}
}

func TestEncodeDecodeKeepsFormattingAroundTranslatedWords(t *testing.T) {
	text := "Please check the new settings before https://example.org now"
	ents := []domain.MessageEntity{
		{Type: domain.MessageEntityBold, Offset: 13, Length: 16}, // "the new settings"
		{Type: domain.MessageEntityURL, Offset: 37, Length: 19},  // the URL
	}
	enc := EncodeEntities(text, ents)
	if !enc.Markup || enc.Text != "Please check <x1>the new settings</x1> before {{1}} now" {
		t.Fatalf("Encoded = %q (markup %v)", enc.Text, enc.Markup)
	}
	answer := "Пожалуйста, проверьте <x1>новые настройки</x1> до {{1}} сейчас"
	out, got, err := enc.Decode(answer)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if out != "Пожалуйста, проверьте новые настройки до https://example.org сейчас" {
		t.Fatalf("text = %q", out)
	}
	if len(got) != 2 {
		t.Fatalf("entities = %#v", got)
	}
	if got[0].Type != domain.MessageEntityBold || sub(out, got[0].Offset, got[0].Length) != "новые настройки" {
		t.Fatalf("bold = %#v (%q)", got[0], sub(out, got[0].Offset, got[0].Length))
	}
	if got[1].Type != domain.MessageEntityURL || sub(out, got[1].Offset, got[1].Length) != "https://example.org" {
		t.Fatalf("url = %#v", got[1])
	}
}

func TestEncodeUsesUTF16OffsetsAroundEmoji(t *testing.T) {
	text := "🚀 Launch day 🎉 is here"
	// "Launch day" starts after the rocket (2 UTF-16 units) and a space.
	ents := []domain.MessageEntity{{Type: domain.MessageEntityItalic, Offset: 3, Length: 10}}
	enc := EncodeEntities(text, ents)
	if enc.Text != "🚀 <x1>Launch day</x1> 🎉 is here" {
		t.Fatalf("Encoded = %q", enc.Text)
	}
	out, got, err := enc.Decode("🚀 <x1>День запуску</x1> 🎉 вже тут")
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if len(got) != 1 || sub(out, got[0].Offset, got[0].Length) != "День запуску" {
		t.Fatalf("entities = %#v for %q", got, out)
	}
	if got[0].Offset+got[0].Length > utf16Len(out) {
		t.Fatalf("entity past the end: %#v", got[0])
	}
}

func TestEncodeDropsEntitiesThatSplitSurrogatePairs(t *testing.T) {
	text := "🚀 go"
	enc := EncodeEntities(text, []domain.MessageEntity{{Type: domain.MessageEntityBold, Offset: 1, Length: 2}})
	if enc.Markup || enc.Text != text {
		t.Fatalf("Encoded = %#v, want plain text", enc)
	}
}

func TestEncodeNestsCrossingEntitiesAndDecodeMergesThem(t *testing.T) {
	text := "aaa bbb ccc"
	ents := []domain.MessageEntity{
		{Type: domain.MessageEntityBold, Offset: 0, Length: 7},   // "aaa bbb"
		{Type: domain.MessageEntityItalic, Offset: 4, Length: 7}, // "bbb ccc"
	}
	enc := EncodeEntities(text, ents)
	if enc.Text != "<x1>aaa <x2>bbb</x2></x1><x3> ccc</x3>" {
		t.Fatalf("Encoded = %q", enc.Text)
	}
	out, got, err := enc.Decode(enc.Text)
	if err != nil || out != text {
		t.Fatalf("Decode = %q, %v", out, err)
	}
	want := []domain.MessageEntity{
		{Type: domain.MessageEntityBold, Offset: 0, Length: 7},
		{Type: domain.MessageEntityItalic, Offset: 4, Length: 7},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entities = %#v, want %#v", got, want)
	}
}

func TestDecodeReportsLostPlaceholderAndToleratesLostTags(t *testing.T) {
	text := "Run `make test` please"
	ents := []domain.MessageEntity{
		{Type: domain.MessageEntityCode, Offset: 4, Length: 11},
		{Type: domain.MessageEntityBold, Offset: 16, Length: 6},
	}
	enc := EncodeEntities(text, ents)
	if enc.Placeholders() != 1 {
		t.Fatalf("placeholders = %d", enc.Placeholders())
	}
	if _, _, err := enc.Decode("Запусти, будь ласка"); !errors.Is(err, ErrPlaceholderLost) {
		t.Fatalf("Decode without placeholder err = %v, want ErrPlaceholderLost", err)
	}
	out, got, err := enc.Decode("Запусти {{1}} будь ласка")
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if out != "Запусти `make test` будь ласка" || len(got) != 1 || got[0].Type != domain.MessageEntityCode {
		t.Fatalf("Decode = %q %#v", out, got)
	}
}

func TestEncodeKeepsFormattingInsideVerbatimRegions(t *testing.T) {
	text := "see @alice now"
	ents := []domain.MessageEntity{
		{Type: domain.MessageEntityMention, Offset: 4, Length: 6},
		{Type: domain.MessageEntityBold, Offset: 0, Length: 10}, // "see @alice"
	}
	enc := EncodeEntities(text, ents)
	if enc.Text != "<x1>see {{1}}</x1> now" {
		t.Fatalf("Encoded = %q", enc.Text)
	}
	out, got, err := enc.Decode("<x1>подивись {{1}}</x1> зараз")
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if out != "подивись @alice зараз" {
		t.Fatalf("text = %q", out)
	}
	var bold, mention bool
	for _, e := range got {
		switch e.Type {
		case domain.MessageEntityBold:
			bold = sub(out, e.Offset, e.Length) == "подивись @alice"
		case domain.MessageEntityMention:
			mention = sub(out, e.Offset, e.Length) == "@alice"
		}
	}
	if !bold || !mention {
		t.Fatalf("entities = %#v", got)
	}
}

func TestTextThatLooksLikeMarkupIsSentPlain(t *testing.T) {
	text := "literal <x1> tag"
	enc := EncodeEntities(text, []domain.MessageEntity{{Type: domain.MessageEntityBold, Offset: 0, Length: 7}})
	if enc.Markup {
		t.Fatalf("Encoded = %#v, want no markup", enc)
	}
	out, ents, err := enc.Decode("anything")
	if err != nil || out != "anything" || ents != nil {
		t.Fatalf("Decode = %q %#v %v", out, ents, err)
	}
}

func TestHasTranslatableText(t *testing.T) {
	enc := EncodeEntities("https://example.org 👍 123", []domain.MessageEntity{{Type: domain.MessageEntityURL, Offset: 0, Length: 19}})
	if enc.HasTranslatableText() {
		t.Fatalf("%q has nothing to translate", enc.Text)
	}
	if !EncodeEntities("ok 👍", nil).HasTranslatableText() {
		t.Fatal("letters must be translatable")
	}
}

func TestLanguageName(t *testing.T) {
	for code, want := range map[string]string{
		"uk":    "Ukrainian",
		"ru":    "Russian",
		"en":    "English",
		"zh":    "Simplified Chinese",
		"zh-TW": "Traditional Chinese",
		"de":    "German",
		"pt-br": "Brazilian Portuguese",
	} {
		if got := LanguageName(code); got != want {
			t.Errorf("LanguageName(%q) = %q, want %q", code, got, want)
		}
	}
}
