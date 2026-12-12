package aimarkup

import (
	"errors"
	"sort"
	"unicode"
	"unicode/utf16"

	"telesrv/internal/domain"
)

// ErrPlaceholderLost means the model dropped a placeholder, so verbatim
// content (code, a link, a mention, ...) would silently disappear from the
// result. Callers retry without markup instead of returning such a text.
var ErrPlaceholderLost = errors.New("aimarkup: placeholder lost")

// verbatimEntity reports entity types whose covered text must reach the
// reader unchanged: the model only sees a placeholder for them.
func verbatimEntity(t domain.MessageEntityType) bool {
	switch t {
	case domain.MessageEntityCode, domain.MessageEntityPre,
		domain.MessageEntityURL, domain.MessageEntityEmail, domain.MessageEntityPhone,
		domain.MessageEntityMention, domain.MessageEntityHashtag, domain.MessageEntityCashtag,
		domain.MessageEntityBotCommand, domain.MessageEntityBankCard,
		domain.MessageEntityCustomEmoji, domain.MessageEntityFormattedDate:
		return true
	}
	return false
}

// formattingEntity reports entity types whose covered text is translated
// or rewritten; they travel as <xN>...</xN> around it.
func formattingEntity(t domain.MessageEntityType) bool {
	switch t {
	case domain.MessageEntityBold, domain.MessageEntityItalic, domain.MessageEntityUnderline,
		domain.MessageEntityStrike, domain.MessageEntitySpoiler, domain.MessageEntityTextURL,
		domain.MessageEntityMentionName, domain.MessageEntityBlockquote:
		return true
	}
	return false
}

type piece struct {
	start, end int // UTF-16 offsets in the source text
	entity     domain.MessageEntity
	source     int // index of the source entity: pieces of one entity merge back
}

type region struct {
	start, end int
	text       []uint16
	entities   []domain.MessageEntity // relative to start
}

// Encoded is a message prepared for the model.
type Encoded struct {
	// Text is what the model gets: the source text with markup when Markup
	// is set, otherwise the plain source text.
	Text    string
	Markup  bool
	pieces  []piece  // tag N is pieces[N-1]
	regions []region // placeholder N is regions[N-1]
}

// Placeholders returns how many placeholders Text carries.
func (e Encoded) Placeholders() int { return len(e.regions) }

// HasTranslatableText reports whether anything besides placeholders, markup,
// spaces, digits, punctuation and emoji is left for a model to work on.
func (e Encoded) HasTranslatableText() bool {
	for _, t := range Tokenize(e.Text) {
		if t.Kind == TokenText && HasLetters(t.Text) {
			return true
		}
	}
	return false
}

// EncodeEntities turns text plus Telegram entities (UTF-16 offsets) into
// markup. Invalid entities are dropped; overlapping formatting is split into
// properly nested pieces that Decode merges back.
func EncodeEntities(text string, entities []domain.MessageEntity) Encoded {
	if len(entities) == 0 || ContainsMarkup(text) {
		return Encoded{Text: text}
	}
	u := utf16.Encode([]rune(text))
	valid := make([]domain.MessageEntity, 0, len(entities))
	for _, ent := range entities {
		if !verbatimEntity(ent.Type) && !formattingEntity(ent.Type) {
			continue
		}
		end := ent.Offset + ent.Length
		if ent.Offset < 0 || ent.Length <= 0 || end > len(u) {
			continue
		}
		if isLowSurrogate(u[ent.Offset]) {
			continue // starts inside a surrogate pair
		}
		if isHighSurrogate(u[end-1]) {
			continue // ends inside a surrogate pair
		}
		valid = append(valid, ent)
	}
	if len(valid) == 0 {
		return Encoded{Text: text}
	}

	// 1. Verbatim entities become placeholder regions (merged when they overlap).
	verbatim := make([]domain.MessageEntity, 0, len(valid))
	for _, ent := range valid {
		if verbatimEntity(ent.Type) {
			verbatim = append(verbatim, ent)
		}
	}
	sort.SliceStable(verbatim, func(i, j int) bool {
		if verbatim[i].Offset != verbatim[j].Offset {
			return verbatim[i].Offset < verbatim[j].Offset
		}
		return verbatim[i].Length > verbatim[j].Length
	})
	var regions []region
	for _, ent := range verbatim {
		end := ent.Offset + ent.Length
		if n := len(regions); n > 0 && ent.Offset < regions[n-1].end {
			if end > regions[n-1].end {
				regions[n-1].end = end
			}
			continue
		}
		regions = append(regions, region{start: ent.Offset, end: end})
	}
	for i := range regions {
		r := &regions[i]
		r.text = append([]uint16(nil), u[r.start:r.end]...)
		for _, ent := range verbatim {
			if ent.Offset >= r.start && ent.Offset+ent.Length <= r.end {
				rel := ent
				rel.Offset -= r.start
				r.entities = append(r.entities, rel)
			}
		}
	}

	// 2. Formatting entities: the parts inside a region stay with the region
	// (verbatim), the rest becomes pieces around the model's text.
	var spans []piece
	for idx, ent := range valid {
		if !formattingEntity(ent.Type) {
			continue
		}
		start, end := ent.Offset, ent.Offset+ent.Length
		for i := range regions {
			r := &regions[i]
			if r.end <= start || r.start >= end {
				continue
			}
			if r.start >= start && r.end <= end {
				continue // the whole region sits inside the formatting
			}
			cs, ce := max(start, r.start), min(end, r.end)
			rel := ent
			rel.Offset, rel.Length = cs-r.start, ce-cs
			r.entities = append(r.entities, rel)
			if start >= r.start && end <= r.end {
				start, end = 0, 0
				break
			}
			if start >= r.start {
				start = r.end
			} else {
				end = r.start
			}
		}
		if end > start {
			spans = append(spans, piece{start: start, end: end, entity: ent, source: idx})
		}
	}
	if len(regions) == 0 && len(spans) == 0 {
		return Encoded{Text: text}
	}

	// 3. Split crossing spans so the tags nest.
	sortPieces := func(p []piece) {
		sort.SliceStable(p, func(i, j int) bool {
			if p[i].start != p[j].start {
				return p[i].start < p[j].start
			}
			if p[i].end != p[j].end {
				return p[i].end > p[j].end
			}
			return p[i].source < p[j].source
		})
	}
	sortPieces(spans)
	var pieces []piece
	var stack []piece
	for len(spans) > 0 {
		sp := spans[0]
		spans = spans[1:]
		for len(stack) > 0 && stack[len(stack)-1].end <= sp.start {
			stack = stack[:len(stack)-1]
		}
		if n := len(stack); n > 0 && stack[n-1].end < sp.end {
			rest := sp
			rest.start = stack[n-1].end
			sp.end = stack[n-1].end
			spans = append(spans, rest)
			sortPieces(spans)
		}
		pieces = append(pieces, sp)
		stack = append(stack, sp)
	}

	// 4. Emit.
	out := make([]uint16, 0, len(u)+8*(len(pieces)+len(regions)))
	// pieces are already ordered by start, outer (longer) first.
	next := 0
	var open []int
	regionAt := make(map[int]int, len(regions))
	for i, r := range regions {
		regionAt[r.start] = i
	}
	appendASCII := func(s string) {
		for i := 0; i < len(s); i++ {
			out = append(out, uint16(s[i]))
		}
	}
	for p := 0; p <= len(u); {
		for len(open) > 0 && pieces[open[len(open)-1]].end == p {
			appendASCII(CloseTag(open[len(open)-1] + 1))
			open = open[:len(open)-1]
		}
		for next < len(pieces) && pieces[next].start == p {
			appendASCII(OpenTag(next + 1))
			open = append(open, next)
			next++
		}
		if p == len(u) {
			break
		}
		if i, ok := regionAt[p]; ok {
			appendASCII(Placeholder(i + 1))
			p = regions[i].end
			continue
		}
		out = append(out, u[p])
		p++
	}
	return Encoded{
		Text:    string(utf16.Decode(out)),
		Markup:  true,
		pieces:  pieces,
		regions: regions,
	}
}

// Decode turns the model's answer back into text and entities. Tags the
// model lost or mangled only lose their formatting; a lost placeholder is
// ErrPlaceholderLost because its content would vanish.
func (e Encoded) Decode(output string) (string, []domain.MessageEntity, error) {
	if !e.Markup {
		return output, nil, nil
	}
	var (
		out      []uint16
		ents     []decodedEntity
		openAt   = make(map[int]int)
		usedRegs = make(map[int]bool)
	)
	for _, tok := range Tokenize(output) {
		switch tok.Kind {
		case TokenText:
			out = append(out, utf16.Encode([]rune(tok.Text))...)
		case TokenOpen:
			if tok.N <= len(e.pieces) {
				if _, already := openAt[tok.N]; !already {
					openAt[tok.N] = len(out)
				}
			}
		case TokenClose:
			start, ok := openAt[tok.N]
			if !ok {
				continue
			}
			delete(openAt, tok.N)
			if len(out) > start {
				p := e.pieces[tok.N-1]
				ent := p.entity
				ent.Offset, ent.Length = start, len(out)-start
				ents = append(ents, decodedEntity{entity: ent, source: p.source})
			}
		case TokenPlaceholder:
			if tok.N > len(e.regions) || usedRegs[tok.N] {
				continue
			}
			usedRegs[tok.N] = true
			r := e.regions[tok.N-1]
			base := len(out)
			out = append(out, r.text...)
			for _, ent := range r.entities {
				ent.Offset += base
				ents = append(ents, decodedEntity{entity: ent, source: -1})
			}
		}
	}
	if len(usedRegs) != len(e.regions) {
		return "", nil, ErrPlaceholderLost
	}
	return string(utf16.Decode(out)), mergeEntities(ents), nil
}

type decodedEntity struct {
	entity domain.MessageEntity
	source int
}

func mergeEntities(in []decodedEntity) []domain.MessageEntity {
	sort.SliceStable(in, func(i, j int) bool {
		if in[i].entity.Offset != in[j].entity.Offset {
			return in[i].entity.Offset < in[j].entity.Offset
		}
		return in[i].entity.Length > in[j].entity.Length
	})
	// Pieces of one split entity that ended up adjacent become one again.
	merged := make([]decodedEntity, 0, len(in))
	for _, d := range in {
		joined := false
		if d.source >= 0 {
			for k := range merged {
				m := &merged[k]
				if m.source == d.source && m.entity.Offset+m.entity.Length == d.entity.Offset {
					m.entity.Length += d.entity.Length
					joined = true
					break
				}
			}
		}
		if !joined {
			merged = append(merged, d)
		}
	}
	out := make([]domain.MessageEntity, 0, len(merged))
	for _, d := range merged {
		if len(out) >= domain.MaxMessageEntityCount {
			break
		}
		out = append(out, d.entity)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Offset != out[j].Offset {
			return out[i].Offset < out[j].Offset
		}
		return out[i].Length > out[j].Length
	})
	return out
}

func isHighSurrogate(c uint16) bool { return c >= 0xd800 && c < 0xdc00 }
func isLowSurrogate(c uint16) bool  { return c >= 0xdc00 && c < 0xe000 }

// HasLetters reports whether s has at least one letter: a message made only
// of emoji, digits, punctuation or placeholders has nothing to translate.
func HasLetters(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}
