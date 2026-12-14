package bots

import (
	"net/url"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"telesrv/internal/domain"
)

// chatBotFormat turns the Markdown a language model writes into plain text
// plus Telegram message entities (offsets and lengths in UTF-16 code units).
//
// It is deliberately lenient: it never fails, and markup it cannot pair up
// stays in the text as typed. Supported: **bold** / __bold__, *italic* /
// _italic_, ~~strike~~, `code`, fenced ```lang blocks, [text](url) links with
// a safe scheme, "# Heading" lines (bold), "- " / "* " / "+ " list items
// (shown as "• "), "> quote" lines (blockquote) and "---" rules.
//
// streaming marks a half-written draft. Its last line is rendered as if the
// model had already closed what it opened: an unclosed **, _, ~~ or ` formats
// up to the end, a delimiter or partial link still being typed at the very
// end is hidden, and an unclosed code fence runs to the end. A draft therefore
// shows no dangling markers and keeps its look once the closing marker comes.
func chatBotFormat(src string, streaming bool) (string, []domain.MessageEntity) {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")
	src = strings.TrimSpace(src)
	if src == "" {
		return "", nil
	}
	w := &mdWriter{}
	w.blocks(strings.Split(src, "\n"), streaming)
	text, entities := w.b.String(), w.entities
	text, entities = mdTrimRight(text, entities)
	text, entities = mdClip(text, entities, domain.MaxMessageTextLength)
	sort.SliceStable(entities, func(i, j int) bool {
		if entities[i].Offset != entities[j].Offset {
			return entities[i].Offset < entities[j].Offset
		}
		return entities[i].Length > entities[j].Length
	})
	if len(entities) > domain.MaxMessageEntityCount {
		entities = entities[:domain.MaxMessageEntityCount]
	}
	if len(entities) == 0 {
		entities = nil
	}
	return text, entities
}

type mdWriter struct {
	b        strings.Builder
	pos      int // UTF-16 length written so far
	lines    int
	entities []domain.MessageEntity
}

func (w *mdWriter) write(s string) {
	w.b.WriteString(s)
	w.pos += mdUTF16Len(s)
}

// newline starts the next output line (no separator before the first one).
func (w *mdWriter) newline() {
	if w.lines > 0 {
		w.write("\n")
	}
	w.lines++
}

func (w *mdWriter) add(entity domain.MessageEntity, start int) {
	entity.Offset = start
	entity.Length = w.pos - start
	if entity.Length <= 0 {
		return
	}
	w.entities = append(w.entities, entity)
}

func (w *mdWriter) blocks(lines []string, streaming bool) {
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if fence, lang, ok := mdFenceOpen(line); ok {
			var body []string
			closed := false
			j := i + 1
			for ; j < len(lines); j++ {
				if mdFenceClose(lines[j], fence) {
					closed = true
					break
				}
				body = append(body, lines[j])
			}
			if !closed && streaming && len(body) > 0 && mdPartialFence(body[len(body)-1], fence[0]) {
				body = body[:len(body)-1]
			}
			i = j
			content := strings.Join(body, "\n")
			if strings.TrimSpace(content) == "" {
				continue
			}
			w.newline()
			start := w.pos
			w.write(content)
			w.add(domain.MessageEntity{Type: domain.MessageEntityPre, Language: lang}, start)
			continue
		}
		if mdQuoteLine(line) {
			j := i
			for j < len(lines) && mdQuoteLine(lines[j]) {
				j++
			}
			w.newline()
			start := w.pos
			for k := i; k < j; k++ {
				if k > i {
					w.write("\n")
				}
				w.line(mdQuoteContent(lines[k]), streaming && k == len(lines)-1)
			}
			w.add(domain.MessageEntity{Type: domain.MessageEntityBlockquote}, start)
			i = j - 1
			continue
		}
		w.newline()
		w.line(line, streaming && i == len(lines)-1)
	}
}

// line renders one non-fence line: heading, rule, list item or paragraph text.
func (w *mdWriter) line(line string, tail bool) {
	trimmed := strings.TrimSpace(line)
	if tail && mdPendingLine(trimmed) {
		return
	}
	if content, ok := mdHeading(line); ok {
		start := w.pos
		w.inline(content, tail)
		w.add(domain.MessageEntity{Type: domain.MessageEntityBold}, start)
		return
	}
	if mdRule(trimmed) {
		w.write("——————")
		return
	}
	if indent, content, ok := mdListItem(line); ok {
		w.write(strings.Repeat("  ", indent))
		w.write("• ")
		w.inline(content, tail)
		return
	}
	w.inline(strings.TrimRightFunc(line, unicode.IsSpace), tail)
}

// mdPendingLine reports a last draft line that so far holds only the start
// of a block marker ("#", "-", two backticks), which would flash as text.
func mdPendingLine(trimmed string) bool {
	switch {
	case trimmed == "":
		return false
	case strings.Trim(trimmed, "#") == "", strings.Trim(trimmed, "`") == "", strings.Trim(trimmed, "~") == "":
		return true
	case trimmed == "-", trimmed == "*", trimmed == "+", trimmed == ">":
		return true
	}
	return false
}

func mdFenceOpen(line string) (fence, lang string, ok bool) {
	s := mdTrimIndent(line, 3)
	if s == "" || (s[0] != '`' && s[0] != '~') {
		return "", "", false
	}
	n := 0
	for n < len(s) && s[n] == s[0] {
		n++
	}
	if n < 3 {
		return "", "", false
	}
	info := strings.TrimSpace(s[n:])
	if s[0] == '`' && strings.Contains(info, "`") {
		return "", "", false
	}
	if f := strings.Fields(info); len(f) > 0 {
		lang = mdLanguage(f[0])
	}
	return s[:n], lang, true
}

func mdLanguage(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 32 {
			break
		}
		if r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("+#-_.", r)) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func mdFenceClose(line, fence string) bool {
	s := strings.TrimSpace(line)
	return len(s) >= len(fence) && strings.Trim(s, fence[:1]) == ""
}

// mdPartialFence reports a closing fence still being typed (one or two backticks).
func mdPartialFence(line string, ch byte) bool {
	s := strings.TrimSpace(line)
	return s != "" && strings.Trim(s, string(ch)) == ""
}

func mdTrimIndent(line string, max int) string {
	n := 0
	for n < len(line) && n < max && line[n] == ' ' {
		n++
	}
	return line[n:]
}

func mdQuoteLine(line string) bool {
	return strings.HasPrefix(mdTrimIndent(line, 3), ">")
}

func mdQuoteContent(line string) string {
	s := mdTrimIndent(line, 3)
	for strings.HasPrefix(s, ">") {
		s = strings.TrimPrefix(s, ">")
		s = strings.TrimPrefix(s, " ")
	}
	return s
}

func mdHeading(line string) (string, bool) {
	s := mdTrimIndent(line, 3)
	n := 0
	for n < len(s) && s[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || n >= len(s) || (s[n] != ' ' && s[n] != '\t') {
		return "", false
	}
	content := strings.TrimSpace(s[n:])
	// Optional closing sequence: "## Title ##".
	if trimmed := strings.TrimRight(content, "#"); trimmed != content && (trimmed == "" || strings.HasSuffix(trimmed, " ")) {
		content = strings.TrimSpace(trimmed)
	}
	return content, true
}

func mdRule(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	ch := trimmed[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	count := 0
	for i := 0; i < len(trimmed); i++ {
		switch trimmed[i] {
		case ch:
			count++
		case ' ', '\t':
		default:
			return false
		}
	}
	return count >= 3
}

func mdListItem(line string) (indent int, content string, ok bool) {
	width := 0
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		if line[i] == '\t' {
			width += 4
		} else {
			width++
		}
		i++
	}
	if i+1 >= len(line) || (line[i] != '-' && line[i] != '*' && line[i] != '+') || (line[i+1] != ' ' && line[i+1] != '\t') {
		return 0, "", false
	}
	indent = width / 2
	if indent > 6 {
		indent = 6
	}
	return indent, strings.TrimSpace(line[i+2:]), true
}

// --- inline ---------------------------------------------------------------

const (
	mdTokText = iota
	mdTokDelim
	mdTokCode
	mdTokLink
)

type mdToken struct {
	kind     int
	text     string // text, code content, link URL
	ch       byte   // delimiter character
	n        int    // delimiter characters not used by a pair (written literally)
	canOpen  bool
	canClose bool
	opens    []int // pair ids starting at this delimiter
	closes   []int // pair ids ending at this delimiter
	label    *mdInline
}

type mdInline struct {
	tokens []mdToken
	pairs  []domain.MessageEntityType
	// toEnd are pairs that format up to the end of the text (an opener a
	// streaming draft has not closed yet).
	toEnd map[int]bool
}

func (w *mdWriter) inline(s string, tail bool) {
	in := mdParseInline(s, tail)
	w.renderInline(in)
}

func mdParseInline(s string, tail bool) *mdInline {
	in := &mdInline{tokens: mdTokenize(s, tail)}
	in.match(tail)
	return in
}

func mdTokenize(s string, tail bool) []mdToken {
	var tokens []mdToken
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			tokens = append(tokens, mdToken{kind: mdTokText, text: text.String()})
			text.Reset()
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\':
			if i+1 < len(s) && strings.IndexByte(mdEscapable, s[i+1]) >= 0 {
				text.WriteByte(s[i+1])
				i += 2
				continue
			}
			if tail && i+1 == len(s) {
				i++ // an escape still being typed
				continue
			}
			text.WriteByte(c)
			i++
		case c == '`':
			n := mdRun(s, i, '`')
			if end := mdFindCodeClose(s, i+n, n); end >= 0 {
				flush()
				tokens = append(tokens, mdToken{kind: mdTokCode, text: mdCodeContent(s[i+n : end])})
				i = end + n
				continue
			}
			if tail {
				flush()
				if rest := s[i+n:]; strings.TrimSpace(rest) != "" {
					tokens = append(tokens, mdToken{kind: mdTokCode, text: mdCodeContent(rest)})
				}
				return tokens
			}
			text.WriteString(s[i : i+n])
			i += n
		case c == '[':
			tok, next, ok := mdParseLink(s, i, tail)
			if !ok {
				if tail && strings.IndexByte(s[i:], ']') < 0 {
					i++ // the label of a link still being typed
					continue
				}
				text.WriteByte(c)
				i++
				continue
			}
			flush()
			tokens = append(tokens, tok...)
			i = next
		case c == '*' || c == '_' || c == '~':
			n := mdRun(s, i, c)
			if tail && i+n == len(s) {
				i += n // a delimiter still being typed: hide it
				continue
			}
			if c == '~' && n < 2 {
				text.WriteString(s[i : i+n])
				i += n
				continue
			}
			prev, _ := utf8.DecodeLastRuneInString(s[:i])
			if i == 0 {
				prev = ' '
			}
			next := ' '
			if i+n < len(s) {
				next, _ = utf8.DecodeRuneInString(s[i+n:])
			}
			tok := mdToken{kind: mdTokDelim, ch: c, n: n}
			tok.canOpen = !unicode.IsSpace(next) && (c == '~' || !mdWordChar(prev))
			tok.canClose = !unicode.IsSpace(prev) && (c == '~' || !mdWordChar(next))
			if !tok.canOpen && !tok.canClose {
				text.WriteString(s[i : i+n])
				i += n
				continue
			}
			flush()
			tokens = append(tokens, tok)
			i += n
		default:
			if end := mdURLEnd(s, i); end > i {
				text.WriteString(s[i:end])
				i = end
				continue
			}
			_, size := utf8.DecodeRuneInString(s[i:])
			text.WriteString(s[i : i+size])
			i += size
		}
	}
	flush()
	return tokens
}

// mdEscapable is the ASCII punctuation a backslash can escape.
const mdEscapable = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

func mdRun(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

// mdFindCodeClose finds a backtick run of exactly n characters at or after from.
func mdFindCodeClose(s string, from, n int) int {
	for i := from; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		run := mdRun(s, i, '`')
		if run == n {
			return i
		}
		i += run
	}
	return -1
}

func mdCodeContent(s string) string {
	if len(s) >= 2 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.TrimSpace(s) != "" {
		return s[1 : len(s)-1]
	}
	return s
}

// mdParseLink parses [label](url) at s[i]. A link with an unsafe or missing
// scheme keeps its label and shows the address after it as plain text.
func mdParseLink(s string, i int, tail bool) ([]mdToken, int, bool) {
	depth := 0
	closeLabel := -1
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '[':
			depth++
		case ']':
			depth--
		}
		if depth == 0 {
			closeLabel = j
			break
		}
	}
	if closeLabel < 0 {
		return nil, 0, false
	}
	labelText := s[i+1 : closeLabel]
	labelTokens := func() []mdToken { return mdTokenize(labelText, false) }
	after := closeLabel + 1
	if after >= len(s) || s[after] != '(' {
		if tail && after == len(s) && labelText != "" {
			// "[label]" at the end of a draft: the "(url)" part is coming.
			return labelTokens(), after, true
		}
		return nil, 0, false
	}
	depth = 0
	closeURL := -1
	for j := after; j < len(s); j++ {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
		case ' ', '\t':
			if depth > 0 {
				// Spaces end a bare destination; a "title" is not supported.
				j = len(s)
				continue
			}
		}
		if depth == 0 {
			closeURL = j
			break
		}
	}
	if closeURL < 0 {
		if tail && strings.IndexAny(s[after:], " \t") < 0 {
			return labelTokens(), len(s), true
		}
		return nil, 0, false
	}
	rawURL := strings.TrimSpace(s[after+1 : closeURL])
	rawURL = strings.TrimSuffix(strings.TrimPrefix(rawURL, "<"), ">")
	next := closeURL + 1
	if strings.TrimSpace(labelText) == "" {
		if rawURL == "" {
			return nil, 0, false
		}
		return []mdToken{{kind: mdTokText, text: rawURL}}, next, true
	}
	if rawURL == "" {
		return labelTokens(), next, true
	}
	if labelText == rawURL {
		return []mdToken{{kind: mdTokText, text: rawURL}}, next, true
	}
	if !mdSafeURL(rawURL) {
		out := labelTokens()
		return append(out, mdToken{kind: mdTokText, text: " (" + rawURL + ")"}), next, true
	}
	label := mdParseInline(labelText, false)
	return []mdToken{{kind: mdTokLink, text: rawURL, label: label}}, next, true
}

var mdSafeSchemes = map[string]bool{"http": true, "https": true, "tg": true, "owpg": true, "mailto": true}

func mdSafeURL(raw string) bool {
	if len(raw) > 2048 || strings.ContainsAny(raw, " \t\n<>\"") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || !mdSafeSchemes[strings.ToLower(u.Scheme)] {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	case "mailto":
		return u.Opaque != ""
	default:
		return u.Host != "" || u.Opaque != ""
	}
}

// mdURLEnd returns the end of a bare URL starting at s[i] (or i): URLs are
// copied as they are, so "_" and "*" inside them are never formatting.
func mdURLEnd(s string, i int) int {
	if i > 0 {
		prev, _ := utf8.DecodeLastRuneInString(s[:i])
		if unicode.IsLetter(prev) || unicode.IsDigit(prev) {
			return i
		}
	}
	rest := s[i:]
	matched := false
	for _, prefix := range []string{"https://", "http://", "owpg://", "tg://"} {
		if len(rest) > len(prefix) && strings.EqualFold(rest[:len(prefix)], prefix) {
			matched = true
			break
		}
	}
	if !matched {
		return i
	}
	end := i
	for end < len(s) {
		r, size := utf8.DecodeRuneInString(s[end:])
		if unicode.IsSpace(r) || r == '<' || r == '>' || r == '`' || r == '"' {
			break
		}
		end += size
	}
	for end > i {
		r, size := utf8.DecodeLastRuneInString(s[i:end])
		if !strings.ContainsRune(".,;:!?)]}*_~'", r) {
			break
		}
		if r == ')' && strings.Count(s[i:end], "(") >= strings.Count(s[i:end], ")") {
			break
		}
		end -= size
	}
	return end
}

// mdWordChar is a letter or digit that glues "_" or "*" into a word
// (snake_case, 2*3*4). CJK text has no spaces, so it never blocks emphasis.
func mdWordChar(r rune) bool {
	if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
		return false
	}
	return !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai)
}

// match pairs emphasis delimiters, CommonMark-style: a closer takes the
// nearest compatible opener, and openers between them stay literal.
func (in *mdInline) match(tail bool) {
	var stack []int
	for idx := range in.tokens {
		tok := &in.tokens[idx]
		if tok.kind != mdTokDelim {
			continue
		}
		if tok.canClose {
			for tok.n > 0 {
				k := len(stack) - 1
				for ; k >= 0; k-- {
					o := &in.tokens[stack[k]]
					if o.ch == tok.ch && o.n > 0 && (tok.ch != '~' || (o.n >= 2 && tok.n >= 2)) {
						break
					}
				}
				if k < 0 {
					break
				}
				o := &in.tokens[stack[k]]
				use := 1
				if o.n >= 2 && tok.n >= 2 {
					use = 2
				}
				typ := domain.MessageEntityItalic
				switch {
				case tok.ch == '~':
					typ = domain.MessageEntityStrike
				case use == 2:
					typ = domain.MessageEntityBold
				}
				id := len(in.pairs)
				in.pairs = append(in.pairs, typ)
				o.opens = append(o.opens, id)
				tok.closes = append(tok.closes, id)
				o.n -= use
				tok.n -= use
				if o.n == 0 {
					stack = stack[:k]
				} else {
					stack = stack[:k+1]
				}
			}
		}
		if tok.n > 0 && tok.canOpen {
			stack = append(stack, idx)
		}
	}
	if !tail {
		return
	}
	// A draft's unclosed openers format up to the end of the line.
	for _, idx := range stack {
		o := &in.tokens[idx]
		var types []domain.MessageEntityType
		switch {
		case o.ch == '~' && o.n >= 2:
			types = []domain.MessageEntityType{domain.MessageEntityStrike}
		case o.ch == '~':
			continue
		case o.n >= 3:
			types = []domain.MessageEntityType{domain.MessageEntityBold, domain.MessageEntityItalic}
		case o.n == 2:
			types = []domain.MessageEntityType{domain.MessageEntityBold}
		default:
			types = []domain.MessageEntityType{domain.MessageEntityItalic}
		}
		if in.toEnd == nil {
			in.toEnd = map[int]bool{}
		}
		for _, typ := range types {
			id := len(in.pairs)
			in.pairs = append(in.pairs, typ)
			o.opens = append(o.opens, id)
			in.toEnd[id] = true
		}
		o.n = 0
	}
}

func (w *mdWriter) renderInline(in *mdInline) {
	starts := make([]int, len(in.pairs))
	for _, tok := range in.tokens {
		switch tok.kind {
		case mdTokText:
			w.write(tok.text)
		case mdTokCode:
			start := w.pos
			w.write(tok.text)
			w.add(domain.MessageEntity{Type: domain.MessageEntityCode}, start)
		case mdTokLink:
			start := w.pos
			w.renderInline(tok.label)
			w.add(domain.MessageEntity{Type: domain.MessageEntityTextURL, URL: tok.text}, start)
		case mdTokDelim:
			for _, id := range tok.closes {
				w.add(domain.MessageEntity{Type: in.pairs[id]}, starts[id])
			}
			if tok.n > 0 {
				w.write(strings.Repeat(string(tok.ch), tok.n))
			}
			for _, id := range tok.opens {
				starts[id] = w.pos
			}
		}
	}
	for id := range in.pairs {
		if in.toEnd[id] {
			w.add(domain.MessageEntity{Type: in.pairs[id]}, starts[id])
		}
	}
}

// --- limits ---------------------------------------------------------------

func mdUTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16RuneLen(r)
	}
	return n
}

// mdTrimRight drops trailing whitespace and clips entities to the new end.
func mdTrimRight(text string, entities []domain.MessageEntity) (string, []domain.MessageEntity) {
	trimmed := strings.TrimRightFunc(text, unicode.IsSpace)
	if trimmed == text {
		return text, entities
	}
	return trimmed, mdClipEntities(entities, mdUTF16Len(trimmed))
}

// mdClip keeps at most limit runes (the message length limit) and clips
// entities to the kept text.
func mdClip(text string, entities []domain.MessageEntity, limit int) (string, []domain.MessageEntity) {
	if utf8.RuneCountInString(text) <= limit {
		return text, entities
	}
	text = strings.TrimRightFunc(truncateRunes(text, limit), unicode.IsSpace)
	return text, mdClipEntities(entities, mdUTF16Len(text))
}

func mdClipEntities(entities []domain.MessageEntity, end int) []domain.MessageEntity {
	out := entities[:0]
	for _, entity := range entities {
		if entity.Offset >= end {
			continue
		}
		if entity.Offset+entity.Length > end {
			entity.Length = end - entity.Offset
		}
		if entity.Length > 0 {
			out = append(out, entity)
		}
	}
	return out
}
