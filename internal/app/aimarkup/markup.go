// Package aimarkup carries formatted text through a language model and back.
//
// A small model cannot be trusted with UTF-16 entity offsets, so formatting
// travels inline as numbered tags the model keeps around the words it
// translates or rewrites, and content that must not change (code, links,
// mentions, custom emoji, ...) travels as numbered placeholders:
//
//	Please read <x1>the {{1}} guide</x1> today
//
// Every tag and placeholder number is local to one request; the caller keeps
// the table that maps a number back to an entity or a rich-text node.
package aimarkup

import (
	"strconv"
	"strings"
)

// TokenKind is the kind of one markup token.
type TokenKind int

const (
	TokenText TokenKind = iota
	TokenOpen
	TokenClose
	TokenPlaceholder
)

// Token is one piece of model output: literal text, <xN>, </xN> or {{N}}.
type Token struct {
	Kind TokenKind
	Text string
	N    int
}

// OpenTag, CloseTag and Placeholder render the markup the model sees.
func OpenTag(n int) string     { return "<x" + strconv.Itoa(n) + ">" }
func CloseTag(n int) string    { return "</x" + strconv.Itoa(n) + ">" }
func Placeholder(n int) string { return "{{" + strconv.Itoa(n) + "}}" }

// ContainsMarkup reports whether plain text already looks like our markup.
// Such text is sent without markup: its literal "<x1>" would be misread on
// the way back.
func ContainsMarkup(s string) bool {
	for _, t := range Tokenize(s) {
		if t.Kind != TokenText {
			return true
		}
	}
	return false
}

// Tokenize splits model output into text and markup tokens. It is lenient
// with what small models do to markup: spaces inside the brackets
// ("{{ 1 }}", "< x1 >"), an upper-case X, and full-width braces are all
// accepted. Anything else that merely resembles markup stays text.
func Tokenize(s string) []Token {
	var out []Token
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			out = append(out, Token{Kind: TokenText, Text: text.String()})
			text.Reset()
		}
	}
	for i := 0; i < len(s); {
		if tok, n, ok := matchToken(s[i:]); ok {
			flush()
			out = append(out, tok)
			i += n
			continue
		}
		text.WriteByte(s[i])
		i++
	}
	flush()
	return out
}

func matchToken(s string) (Token, int, bool) {
	switch {
	case strings.HasPrefix(s, "<"):
		return matchTag(s)
	case strings.HasPrefix(s, "{{"):
		return matchPlaceholder(s, "{{", "}}")
	case strings.HasPrefix(s, "｛｛"):
		return matchPlaceholder(s, "｛｛", "｝｝")
	}
	return Token{}, 0, false
}

func matchTag(s string) (Token, int, bool) {
	i := 1
	i = skipSpaces(s, i)
	closing := false
	if i < len(s) && s[i] == '/' {
		closing = true
		i = skipSpaces(s, i+1)
	}
	if i >= len(s) || (s[i] != 'x' && s[i] != 'X') {
		return Token{}, 0, false
	}
	i++
	n, j, ok := readNumber(s, i)
	if !ok {
		return Token{}, 0, false
	}
	j = skipSpaces(s, j)
	if j >= len(s) || s[j] != '>' {
		return Token{}, 0, false
	}
	kind := TokenOpen
	if closing {
		kind = TokenClose
	}
	return Token{Kind: kind, N: n}, j + 1, true
}

func matchPlaceholder(s, open, close string) (Token, int, bool) {
	i := skipSpaces(s, len(open))
	n, j, ok := readNumber(s, i)
	if !ok {
		return Token{}, 0, false
	}
	j = skipSpaces(s, j)
	if !strings.HasPrefix(s[j:], close) {
		return Token{}, 0, false
	}
	return Token{Kind: TokenPlaceholder, N: n}, j + len(close), true
}

func skipSpaces(s string, i int) int {
	for i < len(s) && s[i] == ' ' {
		i++
	}
	return i
}

func readNumber(s string, i int) (int, int, bool) {
	start := i
	for i < len(s) && i-start < 6 && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0, i, false
	}
	n, err := strconv.Atoi(s[start:i])
	if err != nil || n <= 0 {
		return 0, i, false
	}
	return n, i, true
}

// StripMarkup drops every tag and placeholder, keeping only the text.
func StripMarkup(s string) string {
	var b strings.Builder
	for _, t := range Tokenize(s) {
		if t.Kind == TokenText {
			b.WriteString(t.Text)
		}
	}
	return strings.TrimSpace(b.String())
}
