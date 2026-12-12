package rpc

import (
	"context"
	"sort"
	"strings"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap"

	"telesrv/internal/app/aimarkup"
	"telesrv/internal/domain"
)

func (r *Router) aiComposeRich() (AIComposeRichService, bool) {
	svc, ok := r.deps.AICompose.(AIComposeRichService)
	return svc, ok && svc != nil
}

// onMessagesComposeRichMessageWithAI (layer 228+) rewrites, proofreads or
// translates a rich message, or — with no text and a single-use tone, as the
// desktop "Create with AI" box sends it — writes a new one from a prompt.
func (r *Router) onMessagesComposeRichMessageWithAI(ctx context.Context, req *tg.MessagesComposeRichMessageWithAIRequest) (*tg.MessagesComposedRichMessageWithAI, error) {
	svc, ok := r.aiComposeRich()
	if !ok || req == nil {
		return nil, tgerr.New(500, "AICOMPOSE_FAILED")
	}
	userID, err := r.currentAIComposeUserID(ctx)
	if err != nil {
		return nil, err
	}
	ref := domain.AIComposeToneRef{}
	if tone, has := req.GetTone(); has && tone != nil {
		ref, err = domainAIComposeOptionalToneRef(tone)
		if err != nil {
			return nil, err
		}
	}
	// Answer free accounts before any parsing or media resolution.
	if err := svc.RequirePremium(ctx, userID); err != nil {
		return nil, aiComposeErr(err)
	}
	toLang, _ := req.GetTranslateToLang()
	in := domain.AIComposeRichRequest{
		UserID:          userID,
		Proofread:       req.Proofread,
		Emojify:         req.Emojify,
		TranslateToLang: toLang,
		Tone:            ref,
	}

	source, hasText := req.GetText()
	if !hasText || source == nil {
		out, err := svc.ComposeRich(ctx, in)
		if err != nil {
			return nil, aiComposeErr(err)
		}
		rich, err := r.richMessageFromModelMarkdown(ctx, out[0])
		if err != nil {
			return nil, err
		}
		return &tg.MessagesComposedRichMessageWithAI{Result: *rich}, nil
	}

	stored, err := r.domainRichMessageFromInput(ctx, source)
	if err != nil {
		return nil, err
	}
	rich, err := tgRichMessage(stored)
	if err != nil || rich == nil {
		return nil, richMessageInvalidErr()
	}
	slots := collectRichTextSlots(rich.Blocks, nil)
	markups := make([]*richMarkup, 0, len(slots))
	for _, slot := range slots {
		m := &richMarkup{}
		var b strings.Builder
		m.encode(slot.get(), &b)
		m.text = b.String()
		markups = append(markups, m)
	}
	for _, m := range markups {
		in.Segments = append(in.Segments, m.text)
	}
	if len(in.Segments) == 0 {
		return nil, inputRequestInvalidErr()
	}
	out, err := svc.ComposeRich(ctx, in)
	if err != nil {
		return nil, aiComposeErr(err)
	}
	for i, slot := range slots {
		if i >= len(out) || markups[i].skip {
			continue
		}
		if text, ok := markups[i].decode(out[i]); ok {
			slot.set(text)
		}
	}
	return &tg.MessagesComposedRichMessageWithAI{Result: *rich}, nil
}

// richMessageFromModelMarkdown parses the Markdown a model wrote into a rich
// message; text the parser rejects becomes one plain paragraph.
func (r *Router) richMessageFromModelMarkdown(ctx context.Context, markdown string) (*tg.RichMessage, error) {
	markdown = strings.TrimSpace(markdown)
	if markdown == "" {
		return nil, tgerr.New(500, "AICOMPOSE_FAILED")
	}
	stored, err := r.domainRichMessageFromInput(ctx, &tg.InputRichMessageMarkdown{Markdown: markdown})
	if err != nil || stored == nil {
		stored, err = r.domainRichMessageFromInput(ctx, &tg.InputRichMessage{Blocks: []tg.PageBlockClass{
			&tg.PageBlockParagraph{Text: &tg.TextPlain{Text: markdown}},
		}})
		if err != nil || stored == nil {
			return nil, tgerr.New(500, "AICOMPOSE_FAILED")
		}
	}
	rich, err := tgRichMessage(stored)
	if err != nil || rich == nil {
		return nil, tgerr.New(500, "AICOMPOSE_FAILED")
	}
	return rich, nil
}

// richTextSlot is one RichText field of a page block the model may change.
type richTextSlot struct {
	get func() tg.RichTextClass
	set func(tg.RichTextClass)
}

// collectRichTextSlots finds the text of the blocks people write in a chat:
// headings, paragraphs, quotes, list items and details. Code, tables, media
// captions and embeds stay as they are.
func collectRichTextSlots(blocks []tg.PageBlockClass, out []richTextSlot) []richTextSlot {
	for _, block := range blocks {
		switch b := block.(type) {
		case *tg.PageBlockTitle:
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Text }, func(t tg.RichTextClass) { b.Text = t }})
		case *tg.PageBlockSubtitle:
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Text }, func(t tg.RichTextClass) { b.Text = t }})
		case *tg.PageBlockHeader:
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Text }, func(t tg.RichTextClass) { b.Text = t }})
		case *tg.PageBlockSubheader:
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Text }, func(t tg.RichTextClass) { b.Text = t }})
		case *tg.PageBlockKicker:
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Text }, func(t tg.RichTextClass) { b.Text = t }})
		case *tg.PageBlockParagraph:
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Text }, func(t tg.RichTextClass) { b.Text = t }})
		case *tg.PageBlockFooter:
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Text }, func(t tg.RichTextClass) { b.Text = t }})
		case *tg.PageBlockBlockquote:
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Text }, func(t tg.RichTextClass) { b.Text = t }})
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Caption }, func(t tg.RichTextClass) { b.Caption = t }})
		case *tg.PageBlockPullquote:
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Text }, func(t tg.RichTextClass) { b.Text = t }})
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Caption }, func(t tg.RichTextClass) { b.Caption = t }})
		case *tg.PageBlockBlockquoteBlocks:
			out = collectRichTextSlots(b.Blocks, out)
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Caption }, func(t tg.RichTextClass) { b.Caption = t }})
		case *tg.PageBlockDetails:
			out = append(out, richTextSlot{func() tg.RichTextClass { return b.Title }, func(t tg.RichTextClass) { b.Title = t }})
			out = collectRichTextSlots(b.Blocks, out)
		case *tg.PageBlockList:
			for _, item := range b.Items {
				switch it := item.(type) {
				case *tg.PageListItemText:
					out = append(out, richTextSlot{func() tg.RichTextClass { return it.Text }, func(t tg.RichTextClass) { it.Text = t }})
				case *tg.PageListItemBlocks:
					out = collectRichTextSlots(it.Blocks, out)
				}
			}
		case *tg.PageBlockOrderedList:
			for _, item := range b.Items {
				switch it := item.(type) {
				case *tg.PageListOrderedItemText:
					out = append(out, richTextSlot{func() tg.RichTextClass { return it.Text }, func(t tg.RichTextClass) { it.Text = t }})
				case *tg.PageListOrderedItemBlocks:
					out = collectRichTextSlots(it.Blocks, out)
				}
			}
		}
	}
	return out
}

// richMarkup carries one RichText tree through the model as aimarkup:
// formatting nodes become <xN>..</xN>, nodes whose text must not change
// (code, links' targets stay on the tag, mentions, emoji, dates, ...) become
// {{N}}.
type richMarkup struct {
	text     string
	skip     bool // the plain text already looks like markup: leave it alone
	wrappers []tg.RichTextClass
	verbatim []tg.RichTextClass
}

func (m *richMarkup) encode(t tg.RichTextClass, b *strings.Builder) {
	switch v := t.(type) {
	case nil, *tg.TextEmpty:
	case *tg.TextPlain:
		if aimarkup.ContainsMarkup(v.Text) {
			m.skip = true
		}
		b.WriteString(v.Text)
	case *tg.TextConcat:
		for _, child := range v.Texts {
			m.encode(child, b)
		}
	default:
		if inner, ok := richWrapperInner(t); ok {
			m.wrappers = append(m.wrappers, t)
			n := len(m.wrappers)
			b.WriteString(aimarkup.OpenTag(n))
			m.encode(inner, b)
			b.WriteString(aimarkup.CloseTag(n))
			return
		}
		m.verbatim = append(m.verbatim, t)
		b.WriteString(aimarkup.Placeholder(len(m.verbatim)))
	}
}

type richFrame struct {
	n        int // 0 = root
	children []tg.RichTextClass
}

// decode rebuilds a RichText tree from the model's answer. ok is false when
// a placeholder was lost (the caller keeps the original text then).
func (m *richMarkup) decode(answer string) (tg.RichTextClass, bool) {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return nil, false
	}
	stack := []richFrame{{}}
	open := map[int]bool{}
	used := map[int]bool{}
	closeTop := func() {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		delete(open, top.n)
		wrapped := richWrapperWithInner(m.wrappers[top.n-1], richConcat(top.children))
		parent := &stack[len(stack)-1]
		parent.children = append(parent.children, wrapped)
	}
	for _, tok := range aimarkup.Tokenize(answer) {
		switch tok.Kind {
		case aimarkup.TokenText:
			top := &stack[len(stack)-1]
			top.children = append(top.children, &tg.TextPlain{Text: tok.Text})
		case aimarkup.TokenOpen:
			if tok.N <= len(m.wrappers) && !open[tok.N] {
				open[tok.N] = true
				stack = append(stack, richFrame{n: tok.N})
			}
		case aimarkup.TokenClose:
			if !open[tok.N] {
				continue
			}
			for len(stack) > 1 {
				n := stack[len(stack)-1].n
				closeTop()
				if n == tok.N {
					break
				}
			}
		case aimarkup.TokenPlaceholder:
			if tok.N <= len(m.verbatim) && !used[tok.N] {
				used[tok.N] = true
				top := &stack[len(stack)-1]
				top.children = append(top.children, m.verbatim[tok.N-1])
			}
		}
	}
	for len(stack) > 1 {
		closeTop()
	}
	if len(used) != len(m.verbatim) {
		return nil, false
	}
	return richConcat(stack[0].children), true
}

func richConcat(children []tg.RichTextClass) tg.RichTextClass {
	switch len(children) {
	case 0:
		return &tg.TextEmpty{}
	case 1:
		return children[0]
	default:
		return &tg.TextConcat{Texts: children}
	}
}

// richWrapperInner returns the child of a formatting node whose text the
// model may change.
func richWrapperInner(t tg.RichTextClass) (tg.RichTextClass, bool) {
	switch v := t.(type) {
	case *tg.TextBold:
		return v.Text, true
	case *tg.TextItalic:
		return v.Text, true
	case *tg.TextUnderline:
		return v.Text, true
	case *tg.TextStrike:
		return v.Text, true
	case *tg.TextURL:
		return v.Text, true
	case *tg.TextSubscript:
		return v.Text, true
	case *tg.TextSuperscript:
		return v.Text, true
	case *tg.TextMarked:
		return v.Text, true
	case *tg.TextAnchor:
		return v.Text, true
	case *tg.TextSpoiler:
		return v.Text, true
	}
	return nil, false
}

func richWrapperWithInner(t, inner tg.RichTextClass) tg.RichTextClass {
	switch v := t.(type) {
	case *tg.TextBold:
		c := *v
		c.Text = inner
		return &c
	case *tg.TextItalic:
		c := *v
		c.Text = inner
		return &c
	case *tg.TextUnderline:
		c := *v
		c.Text = inner
		return &c
	case *tg.TextStrike:
		c := *v
		c.Text = inner
		return &c
	case *tg.TextURL:
		c := *v
		c.Text = inner
		return &c
	case *tg.TextSubscript:
		c := *v
		c.Text = inner
		return &c
	case *tg.TextSuperscript:
		c := *v
		c.Text = inner
		return &c
	case *tg.TextMarked:
		c := *v
		c.Text = inner
		return &c
	case *tg.TextAnchor:
		c := *v
		c.Text = inner
		return &c
	case *tg.TextSpoiler:
		c := *v
		c.Text = inner
		return &c
	}
	return t
}

// onAicomposeSetChatStyle (layer 234+) stores the chat's AI writing style and
// tells the account's other sessions through the chat's draft (ai_style).
func (r *Router) onAicomposeSetChatStyle(ctx context.Context, req *tg.AicomposeSetChatStyleRequest) (bool, error) {
	svc, ok := r.aiComposeRich()
	if !ok || req == nil || req.Peer == nil {
		return false, tgerr.New(400, "AICOMPOSE_DISABLED")
	}
	userID, err := r.currentAIComposeUserID(ctx)
	if err != nil {
		return false, err
	}
	peer, err := r.checkedDomainPeerFromInputPeer(ctx, userID, req.Peer)
	if err != nil || peer.ID == 0 {
		return false, peerIDInvalidErr()
	}
	var style *domain.AIComposeStyle
	if in, has := req.GetStyle(); has {
		converted, err := domainAIComposeStyle(in)
		if err != nil {
			return false, err
		}
		style = &converted
	}
	if err := svc.SetChatStyle(ctx, userID, peer, style); err != nil {
		return false, aiComposeErr(err)
	}
	r.pushChatStyleDraftUpdate(ctx, userID, peer)
	return true, nil
}

func domainAIComposeStyle(in tg.InputAiComposeStyle) (domain.AIComposeStyle, error) {
	out := domain.AIComposeStyle{Emojify: in.Emojify, Proofread: in.Proofread}
	if lang, ok := in.GetToLang(); ok {
		out.ToLang = lang
	}
	if tone, ok := in.GetTone(); ok && tone != nil {
		ref, err := domainAIComposeOptionalToneRef(tone)
		if err != nil {
			return domain.AIComposeStyle{}, err
		}
		out.Tone = ref
	}
	return out, nil
}

func tgAIComposeStyle(in domain.AIComposeStyle) tg.InputAiComposeStyle {
	var out tg.InputAiComposeStyle
	if in.Emojify {
		out.SetEmojify(true)
	}
	if in.Proofread {
		out.SetProofread(true)
	}
	if in.ToLang != "" {
		out.SetToLang(in.ToLang)
	}
	switch in.Tone.Kind {
	case domain.AIComposeToneRefDefault:
		out.SetTone(&tg.InputAiComposeToneDefault{Tone: in.Tone.DefaultTone})
	case domain.AIComposeToneRefID:
		out.SetTone(&tg.InputAiComposeToneID{ID: in.Tone.ID, AccessHash: in.Tone.AccessHash})
	case domain.AIComposeToneRefSlug:
		out.SetTone(&tg.InputAiComposeToneSlug{Slug: in.Tone.Slug})
	}
	return out
}

// aiChatStyleFor returns the stored style of a chat's top-level draft slot.
// Topic and monoforum drafts carry no style (clients only read it from the
// chat's own draft).
func (r *Router) aiChatStyleFor(ctx context.Context, userID int64, peer domain.Peer, topMessageID int) *domain.AIComposeStyle {
	if topMessageID != 0 || peer.ID == 0 {
		return nil
	}
	svc, ok := r.aiComposeRich()
	if !ok {
		return nil
	}
	style, found, err := svc.ChatStyle(ctx, userID, peer)
	if err != nil || !found || style.Empty() {
		return nil
	}
	return &style
}

// withDialogAIChatStyles puts each chat's style into its dialog's draft.
// Clients reset a chat's style whenever they apply a dialog whose draft lacks
// ai_style, so every dialog of a styled chat must carry it, as an empty
// draft if the chat has no draft text.
func (r *Router) withDialogAIChatStyles(ctx context.Context, userID int64, list domain.DialogList) domain.DialogList {
	svc, ok := r.aiComposeRich()
	if !ok || len(list.Dialogs) == 0 {
		return list
	}
	styles, err := svc.ChatStyles(ctx, userID)
	if err != nil {
		r.log.Debug("load ai chat styles", zap.Int64("user_id", userID), zap.Error(err))
		return list
	}
	if len(styles) == 0 {
		return list
	}
	dialogs := make([]domain.Dialog, len(list.Dialogs))
	copy(dialogs, list.Dialogs)
	for i := range dialogs {
		style, ok := styles[dialogs[i].Peer]
		if !ok || style.Empty() {
			continue
		}
		var draft domain.DialogDraft
		if dialogs[i].Draft != nil {
			draft = *dialogs[i].Draft
		} else {
			draft = domain.DialogDraft{Peer: dialogs[i].Peer}
		}
		s := style
		draft.AIStyle = &s
		dialogs[i].Draft = &draft
	}
	list.Dialogs = dialogs
	return list
}

// pushChatStyleDraftUpdate sends the chat's current draft with its new style
// to the account's other sessions, like messages.saveDraft does.
func (r *Router) pushChatStyleDraftUpdate(ctx context.Context, userID int64, peer domain.Peer) {
	peerTL := tgPeer(peer)
	if peerTL == nil {
		return
	}
	date := int(r.clock.Now().Unix())
	draft := domain.DialogDraft{Peer: peer, Date: date}
	if r.deps.Dialogs != nil {
		if current, found, err := r.deps.Dialogs.GetDraft(ctx, userID, peer, 0); err == nil && found {
			draft = current
		}
	}
	draft.AIStyle = r.aiChatStyleFor(ctx, userID, peer, 0)
	recorded := r.recordDraftMessageEvent(ctx, userID, peer, 0, &date)
	if draft.Date == 0 {
		draft.Date = date
	}
	users, chats := r.peerObjectsForDraftUpdate(ctx, userID, peer)
	r.bookkeepAuxPtsForCurrentSession(ctx, recorded)
	r.pushUserUpdatesIfNoReliableDispatch(ctx, userID, &tg.Updates{
		Updates: appendAuxPtsBookkeeping([]tg.UpdateClass{&tg.UpdateDraftMessage{Peer: peerTL, Draft: tgDialogDraft(draft)}}, recorded),
		Users:   users,
		Chats:   chats,
		Date:    date,
	})
}

// withDraftAIChatStyles adds chat styles to messages.getAllDrafts: styled
// top-level drafts carry their style and styled chats without a draft get an
// empty draft that carries only the style.
func (r *Router) withDraftAIChatStyles(ctx context.Context, userID int64, drafts []domain.DialogDraft) []domain.DialogDraft {
	svc, ok := r.aiComposeRich()
	if !ok {
		return drafts
	}
	styles, err := svc.ChatStyles(ctx, userID)
	if err != nil || len(styles) == 0 {
		return drafts
	}
	out := make([]domain.DialogDraft, 0, len(drafts)+len(styles))
	seen := make(map[domain.Peer]bool, len(drafts))
	for _, draft := range drafts {
		if draft.TopMessageID == 0 {
			if style, ok := styles[draft.Peer]; ok && !style.Empty() {
				s := style
				draft.AIStyle = &s
				seen[draft.Peer] = true
			}
		}
		out = append(out, draft)
	}
	extra := make([]domain.DialogDraft, 0, len(styles))
	for peer, style := range styles {
		if seen[peer] || style.Empty() {
			continue
		}
		s := style
		extra = append(extra, domain.DialogDraft{Peer: peer, AIStyle: &s})
	}
	sort.Slice(extra, func(i, j int) bool {
		if extra[i].Peer.Type != extra[j].Peer.Type {
			return extra[i].Peer.Type < extra[j].Peer.Type
		}
		return extra[i].Peer.ID < extra[j].Peer.ID
	})
	return append(out, extra...)
}
