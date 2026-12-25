package domain

import (
	"strings"
	"unicode"
)

// Doxxing-threat text patterns (ru/uk/en): "I will dox you", "задокшу",
// "пробью", "солью данные", "знаю где ты живешь" and the like. A match is
// only reported to the moderation queue (flag-only); it never blocks the
// message and never bans anyone, because the same words appear in jokes,
// news and complaints about being threatened.

// doxxingExactWords match a whole word.
var doxxingExactWords = map[string]bool{
	"dox": true, "doxx": true, "doxed": true, "doxxed": true, "doxing": true,
	"doxxing": true, "doxes": true, "doxxes": true, "deanon": true,
	"пробью": true, "пробьем": true,
	"проб'ю": true, "пробю": true, "пробєм": true,
}

// doxxingWordPrefixes match the start of a word.
var doxxingWordPrefixes = []string{
	"докс", "задокс", "задокш", "сдокс", "здокс", "здокш", "докш",
	"деанон", "сдеанон", "здеанон", "deanonymi",
}

// doxxingPrefixExclusions are ordinary words that start like a doxxing word
// ("доксициклин" is doxycycline).
var doxxingPrefixExclusions = []string{"доксицикл"}

// doxxingPhrases are word sequences; each word is a prefix of the matching
// token, and at most doxxingPhraseGap other words may sit between them.
var doxxingPhrases = [][]string{
	{"солью", "данн"}, {"солью", "инф"}, {"солью", "адрес"}, {"солью", "личн"},
	{"слью", "данн"}, {"слью", "инф"}, {"слью", "адрес"}, {"слью", "личн"},
	{"сольем", "данн"},
	{"знаю", "где", "живеш"}, {"найду", "где", "живеш"}, {"узнаю", "где", "живеш"},
	{"найду", "твой", "адрес"}, {"пробить", "тебя"}, {"пробью", "тебя"},
	{"солю", "дан"}, {"злию", "дан"}, {"зіллю", "дан"}, {"сливаю", "дан"},
	{"солю", "інф"}, {"злию", "інф"}, {"зіллю", "інф"},
	{"знаю", "де", "живеш"}, {"знайду", "де", "живеш"}, {"дізнаюсь", "де", "живеш"},
	{"знайду", "твою", "адрес"},
	{"leak", "address"}, {"leak", "info"}, {"leak", "your"},
	{"know", "where", "live"}, {"find", "where", "live"}, {"find", "your", "address"},
}

const doxxingPhraseGap = 3

// MatchDoxxingThreat reports whether text looks like a doxxing threat and
// returns the matched pattern (for the moderator, never the message text).
func MatchDoxxingThreat(text string) (string, bool) {
	if len(text) < 3 {
		return "", false
	}
	words := threatWords(text)
	for _, w := range words {
		if doxxingExactWords[w] {
			return w, true
		}
		if prefixed(w, doxxingWordPrefixes) && !prefixed(w, doxxingPrefixExclusions) {
			return w, true
		}
	}
	for _, phrase := range doxxingPhrases {
		if matchPhrase(words, phrase) {
			return strings.Join(phrase, " "), true
		}
	}
	return "", false
}

func prefixed(w string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(w, p) {
			return true
		}
	}
	return false
}

func matchPhrase(words, phrase []string) bool {
	for start := range words {
		if !strings.HasPrefix(words[start], phrase[0]) {
			continue
		}
		pos, ok := start, true
		for _, part := range phrase[1:] {
			found := -1
			for j := pos + 1; j < len(words) && j <= pos+1+doxxingPhraseGap; j++ {
				if strings.HasPrefix(words[j], part) {
					found = j
					break
				}
			}
			if found < 0 {
				ok = false
				break
			}
			pos = found
		}
		if ok {
			return true
		}
	}
	return false
}

// threatWords lower-cases text, folds ё to е and the apostrophe variants to
// ', and splits it into words of letters (an apostrophe inside a word is
// kept: "проб'ю").
func threatWords(text string) []string {
	var words []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			words = append(words, strings.Trim(b.String(), "'"))
			b.Reset()
		}
	}
	for _, r := range text {
		switch r {
		case 'ё', 'Ё':
			r = 'е'
		case '\u2019', '\u02bc', '`', '\u2018':
			r = '\''
		}
		if unicode.IsLetter(r) || r == '\'' {
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		flush()
	}
	flush()
	return words
}
