package ai

import (
	"strings"
	"unicode"

	"telesrv/internal/domain"
)

// The compose instructions are English, and small models drift into English
// when they rewrite in a style (a "scripture-like" Ukrainian draft came back
// as King James English). So, unless the user asked for a translation, the
// task names the draft's language when its letters make that clear, and an
// answer whose script does not match the draft's is asked for once more.

// draftLanguage names the language of text from its letters alone, or returns
// "" when they don't tell (Latin script, mixed text, too few letters).
func draftLanguage(text string) string {
	counts := scriptCounts(text)
	if counts.total < 3 {
		return ""
	}
	main, n := counts.dominant()
	if n*10 < counts.total*6 {
		return ""
	}
	switch main {
	case scriptCyrillic:
		lower := strings.ToLower(text)
		switch {
		case strings.ContainsAny(lower, "ў"):
			return "Belarusian"
		case strings.ContainsAny(lower, "ґєї"):
			return "Ukrainian"
		case strings.ContainsAny(lower, "і"):
			// Belarusian has і too, but also ы/э/ё, which Ukrainian lacks.
			if strings.ContainsAny(lower, "ыэё") {
				return "Belarusian"
			}
			return "Ukrainian"
		case strings.ContainsAny(lower, "ыэъё"):
			return "Russian"
		case strings.ContainsAny(lower, "ѓќѕџ"):
			return "Macedonian"
		case strings.ContainsAny(lower, "ђћљњ"):
			return "Serbian"
		case strings.ContainsAny(lower, "өүң"):
			return "Kazakh"
		}
		return ""
	case scriptGreek:
		return "Greek"
	case scriptArabic:
		return ""
	case scriptHebrew:
		return "Hebrew"
	case scriptGeorgian:
		return "Georgian"
	case scriptArmenian:
		return "Armenian"
	case scriptHangul:
		return "Korean"
	case scriptKana:
		return "Japanese"
	case scriptHan:
		if counts.n[scriptKana] > 0 {
			return "Japanese"
		}
		return "Chinese"
	case scriptThai:
		return "Thai"
	case scriptDevanagari:
		return "Hindi"
	}
	return ""
}

// languageDrifted reports whether out is written in a different script than
// the draft: the draft is clearly non-Latin and the answer mostly Latin.
func languageDrifted(draft, out string) bool {
	src := scriptCounts(draft)
	if src.total < 3 {
		return false
	}
	main, n := src.dominant()
	if main == scriptLatin || n*10 < src.total*6 {
		return false
	}
	dst := scriptCounts(out)
	if dst.total < 3 {
		return false
	}
	return dst.n[scriptLatin]*2 > dst.total && dst.n[main]*5 < dst.total
}

type script int

const (
	scriptOther script = iota
	scriptLatin
	scriptCyrillic
	scriptGreek
	scriptArabic
	scriptHebrew
	scriptGeorgian
	scriptArmenian
	scriptHangul
	scriptKana
	scriptHan
	scriptThai
	scriptDevanagari
	scriptCount
)

var scriptTables = []struct {
	s script
	t *unicode.RangeTable
}{
	{scriptLatin, unicode.Latin},
	{scriptCyrillic, unicode.Cyrillic},
	{scriptGreek, unicode.Greek},
	{scriptArabic, unicode.Arabic},
	{scriptHebrew, unicode.Hebrew},
	{scriptGeorgian, unicode.Georgian},
	{scriptArmenian, unicode.Armenian},
	{scriptHangul, unicode.Hangul},
	{scriptKana, unicode.Hiragana},
	{scriptKana, unicode.Katakana},
	{scriptHan, unicode.Han},
	{scriptThai, unicode.Thai},
	{scriptDevanagari, unicode.Devanagari},
}

type scriptTally struct {
	n     [scriptCount]int
	total int
}

func (c scriptTally) dominant() (script, int) {
	best, n := scriptOther, 0
	for s := scriptLatin; s < scriptCount; s++ {
		if c.n[s] > n {
			best, n = s, c.n[s]
		}
	}
	return best, n
}

// scriptCounts counts letters by script, skipping aimarkup tags (<x1>) and
// placeholders ({{1}}), whose Latin letters are not the author's text.
func scriptCounts(text string) scriptTally {
	var c scriptTally
	inTag := false
	for _, r := range text {
		switch {
		case r == '<':
			inTag = true
			continue
		case r == '>':
			inTag = false
			continue
		case inTag || !unicode.IsLetter(r):
			continue
		}
		s := scriptOther
		for _, st := range scriptTables {
			if unicode.Is(st.t, r) {
				s = st.s
				break
			}
		}
		c.n[s]++
		c.total++
	}
	return c
}

// languageRule is the task line that keeps the answer in the draft's
// language; "" when the user asked for a translation.
func languageRule(req domain.AIComposeRequest) string {
	if req.TranslateToLang != "" {
		return ""
	}
	if lang := draftLanguage(req.Text.Text); lang != "" {
		return "- The draft is in " + lang + ". Write the whole answer in " + lang + ", even though these instructions are in English. Never translate it into English."
	}
	return "- Write the answer in the draft's own language, even though these instructions are in English. Do not translate it."
}
