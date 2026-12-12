package rpc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	aiapp "telesrv/internal/app/ai"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// upperModel is a stand-in model: it upper-cases the draft (keeping markup)
// or, for generation, writes a fixed Markdown message.
type upperModel struct{ calls int }

func (m *upperModel) Name() string { return "llm" }

func (m *upperModel) Compose(_ context.Context, req aiapp.ProviderRequest) (domain.AIComposeText, error) {
	m.calls++
	if req.Purpose == aiapp.ProviderPurposeTextGeneration {
		return domain.AIComposeText{Text: "**Party** on Friday!\n\n- bring snacks"}, nil
	}
	text := req.Request.Text.Text
	upper := strings.ToUpper(text)
	// Keep tags and placeholders in their canonical spelling.
	upper = strings.NewReplacer("<X", "<x", "</X", "</x").Replace(upper)
	return domain.AIComposeText{Text: upper}, nil
}

type aiGatingFixture struct {
	r       *Router
	model   *upperModel
	free    domain.User
	premium domain.User
	other   domain.User
}

func newAIGatingFixture(t *testing.T, channels ChannelsService) aiGatingFixture {
	t.Helper()
	ctx := context.Background()
	users := memory.NewUserStore()
	free, err := users.Create(ctx, domain.User{Phone: "+10000000101", FirstName: "Free", AccessHash: 101})
	if err != nil {
		t.Fatal(err)
	}
	premium, err := users.Create(ctx, domain.User{Phone: "+10000000102", FirstName: "Prem", AccessHash: 102, PremiumUntil: int(time.Now().Add(24 * time.Hour).Unix())})
	if err != nil {
		t.Fatal(err)
	}
	other, err := users.Create(ctx, domain.User{Phone: "+10000000103", FirstName: "Other", AccessHash: 103})
	if err != nil {
		t.Fatal(err)
	}
	usersSvc := appusers.NewService(users)
	model := &upperModel{}
	ai := aiapp.NewService(memory.NewAIComposeStore(),
		aiapp.WithProvider(model),
		aiapp.WithPremiumOnly(true),
		aiapp.WithPremiumChecker(usersSvc.PremiumActive),
	)
	deps := Deps{
		Users:                      usersSvc,
		AICompose:                  ai,
		Translation:                &captureTranslationService{},
		TranslationChatPremiumOnly: true,
	}
	if channels != nil {
		deps.Channels = channels
	}
	r := New(Config{}, deps, zaptest.NewLogger(t), clock.System)
	return aiGatingFixture{r: r, model: model, free: free, premium: premium, other: other}
}

// autotranslatedChannel answers ResolveChannel for one channel.
type autotranslatedChannel struct {
	ChannelsService
	channel domain.Channel
}

func (c *autotranslatedChannel) ResolveChannel(_ context.Context, _ int64, channelID int64) (domain.ChannelView, error) {
	if channelID != c.channel.ID {
		return domain.ChannelView{}, domain.ErrChannelInvalid
	}
	return domain.ChannelView{Channel: c.channel}, nil
}

func translateIDs(peer tg.InputPeerClass, ids ...int) *tg.MessagesTranslateTextRequest {
	req := &tg.MessagesTranslateTextRequest{ToLang: "uk"}
	req.SetPeer(peer)
	req.SetID(ids)
	return req
}

func TestTranslateTextGatingMatrix(t *testing.T) {
	f := newAIGatingFixture(t, nil)
	peer := &tg.InputPeerUser{UserID: f.other.ID, AccessHash: f.other.AccessHash}
	text := &tg.MessagesTranslateTextRequest{ToLang: "uk"}
	text.SetText([]tg.TextWithEntities{{Text: "hello"}})

	cases := []struct {
		name    string
		user    domain.User
		req     *tg.MessagesTranslateTextRequest
		premium bool // want PREMIUM_ACCOUNT_REQUIRED
	}{
		{"free single message", f.free, translateIDs(peer, 5), false},
		{"free text", f.free, text, false},
		{"free whole chat", f.free, translateIDs(peer, 5, 6, 7), true},
		{"premium single message", f.premium, translateIDs(peer, 5), false},
		{"premium whole chat", f.premium, translateIDs(peer, 5, 6, 7), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.r.onMessagesTranslateText(WithUserID(context.Background(), tc.user.ID), tc.req)
			if tc.premium {
				if !tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED") {
					t.Fatalf("err = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want translation", err)
			}
		})
	}
}

func TestTranslateTextWholeChatIsFreeInAutotranslatedChannels(t *testing.T) {
	channel := domain.Channel{ID: 5005, AccessHash: 55, Broadcast: true, Autotranslation: true}
	f := newAIGatingFixture(t, &autotranslatedChannel{channel: channel})
	peer := &tg.InputPeerChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash}
	if _, err := f.r.onMessagesTranslateText(WithUserID(context.Background(), f.free.ID), translateIDs(peer, 1, 2, 3)); err != nil {
		t.Fatalf("autotranslated channel err = %v, want free translation", err)
	}
	plain := domain.Channel{ID: 5006, AccessHash: 66, Broadcast: true}
	f = newAIGatingFixture(t, &autotranslatedChannel{channel: plain})
	peer = &tg.InputPeerChannel{ChannelID: plain.ID, AccessHash: plain.AccessHash}
	if _, err := f.r.onMessagesTranslateText(WithUserID(context.Background(), f.free.ID), translateIDs(peer, 1, 2, 3)); !tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED") {
		t.Fatalf("plain channel err = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}
}

func TestComposeWithAIIsPremiumOnlyWithTheUpsellError(t *testing.T) {
	f := newAIGatingFixture(t, nil)
	req := &tg.MessagesComposeMessageWithAIRequest{Proofread: true, Text: tg.TextWithEntities{Text: "hello wrld"}}
	if _, err := f.r.onMessagesComposeMessageWithAI(WithUserID(context.Background(), f.free.ID), req); !tgerr.Is(err, "AICOMPOSE_FLOOD_PREMIUM") {
		t.Fatalf("free compose err = %v, want AICOMPOSE_FLOOD_PREMIUM", err)
	}
	rich := &tg.MessagesComposeRichMessageWithAIRequest{Proofread: true}
	rich.SetText(&tg.InputRichMessage{Blocks: []tg.PageBlockClass{&tg.PageBlockParagraph{Text: &tg.TextPlain{Text: "hi"}}}})
	if _, err := f.r.onMessagesComposeRichMessageWithAI(WithUserID(context.Background(), f.free.ID), rich); !tgerr.Is(err, "AICOMPOSE_FLOOD_PREMIUM") {
		t.Fatalf("free rich compose err = %v, want AICOMPOSE_FLOOD_PREMIUM", err)
	}
	if f.model.calls != 0 {
		t.Fatalf("free account reached the model %d times", f.model.calls)
	}
	got, err := f.r.onMessagesComposeMessageWithAI(WithUserID(context.Background(), f.premium.ID), req)
	if err != nil || got.ResultText.Text != "HELLO WRLD" {
		t.Fatalf("premium compose = %#v, %v", got, err)
	}
}

func TestComposeWithAITranslationTranslates(t *testing.T) {
	var seen aiapp.ProviderRequest
	model := providerFunc(func(req aiapp.ProviderRequest) string {
		seen = req
		return "Привіт, світ"
	})
	r := New(Config{}, Deps{AICompose: aiapp.NewService(memory.NewAIComposeStore(), aiapp.WithProvider(model))}, zaptest.NewLogger(t), clock.System)
	req := &tg.MessagesComposeMessageWithAIRequest{Text: tg.TextWithEntities{Text: "Hello, world"}}
	req.SetTranslateToLang("uk")
	got, err := r.onMessagesComposeMessageWithAI(WithUserID(context.Background(), 1001), req)
	if err != nil || got.ResultText.Text != "Привіт, світ" {
		t.Fatalf("compose translate = %#v, %v", got, err)
	}
	if !strings.Contains(seen.Instruction, "Translate the draft into Ukrainian") {
		t.Fatalf("instruction = %q", seen.Instruction)
	}
}

type providerFunc func(aiapp.ProviderRequest) string

func (providerFunc) Name() string { return "llm" }
func (f providerFunc) Compose(_ context.Context, req aiapp.ProviderRequest) (domain.AIComposeText, error) {
	return domain.AIComposeText{Text: f(req)}, nil
}

func TestComposeRichMessageWithAIRewritesBlocksAndKeepsFormatting(t *testing.T) {
	f := newAIGatingFixture(t, nil)
	ctx := WithUserID(context.Background(), f.premium.ID)
	req := &tg.MessagesComposeRichMessageWithAIRequest{Proofread: true}
	req.SetText(&tg.InputRichMessage{Blocks: []tg.PageBlockClass{
		&tg.PageBlockHeader{Text: &tg.TextPlain{Text: "news"}},
		&tg.PageBlockParagraph{Text: &tg.TextConcat{Texts: []tg.RichTextClass{
			&tg.TextPlain{Text: "see "},
			&tg.TextBold{Text: &tg.TextPlain{Text: "this"}},
			&tg.TextPlain{Text: " and "},
			&tg.TextFixed{Text: &tg.TextPlain{Text: "go test"}},
		}}},
	}})
	got, err := f.r.onMessagesComposeRichMessageWithAI(ctx, req)
	if err != nil {
		t.Fatalf("composeRichMessageWithAI: %v", err)
	}
	if len(got.Result.Blocks) != 2 {
		t.Fatalf("blocks = %#v", got.Result.Blocks)
	}
	header, ok := got.Result.Blocks[0].(*tg.PageBlockHeader)
	if !ok || richPlain(header.Text) != "NEWS" {
		t.Fatalf("header = %#v", got.Result.Blocks[0])
	}
	para, ok := got.Result.Blocks[1].(*tg.PageBlockParagraph)
	if !ok || richPlain(para.Text) != "SEE THIS AND go test" {
		t.Fatalf("paragraph = %q (%#v)", richPlain(para.Text), got.Result.Blocks[1])
	}
	var bold, fixed bool
	walkRich(para.Text, func(t tg.RichTextClass) {
		switch v := t.(type) {
		case *tg.TextBold:
			bold = richPlain(v.Text) == "THIS"
		case *tg.TextFixed:
			fixed = richPlain(v.Text) == "go test"
		}
	})
	if !bold || !fixed {
		t.Fatalf("formatting lost: %#v", para.Text)
	}
	buf := &bin.Buffer{}
	if err := got.Encode(buf); err != nil {
		t.Fatalf("encode result: %v", err)
	}
}

func TestComposeRichMessageWithAIGeneratesFromPrompt(t *testing.T) {
	f := newAIGatingFixture(t, nil)
	req := &tg.MessagesComposeRichMessageWithAIRequest{}
	req.SetTone(&tg.InputAiComposeToneSingleUse{CustomPrompt: "invite friends to a party"})
	got, err := f.r.onMessagesComposeRichMessageWithAI(WithUserID(context.Background(), f.premium.ID), req)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	var all strings.Builder
	for _, b := range got.Result.Blocks {
		switch v := b.(type) {
		case *tg.PageBlockParagraph:
			all.WriteString(richPlain(v.Text) + "\n")
		case *tg.PageBlockList:
			for _, item := range v.Items {
				if it, ok := item.(*tg.PageListItemText); ok {
					all.WriteString("- " + richPlain(it.Text) + "\n")
				}
			}
		}
	}
	if !strings.Contains(all.String(), "Party on Friday!") || !strings.Contains(all.String(), "bring snacks") {
		t.Fatalf("generated blocks = %q (%#v)", all.String(), got.Result.Blocks)
	}
	buf := &bin.Buffer{}
	if err := got.Encode(buf); err != nil {
		t.Fatalf("encode result: %v", err)
	}
}

func TestSetChatStyleRoundTripsThroughDrafts(t *testing.T) {
	f := newAIGatingFixture(t, nil)
	ctx := WithUserID(context.Background(), f.premium.ID)
	peer := &tg.InputPeerUser{UserID: f.other.ID, AccessHash: f.other.AccessHash}
	var style tg.InputAiComposeStyle
	style.SetTone(&tg.InputAiComposeToneDefault{Tone: "formal"})
	style.SetToLang("uk")
	style.SetEmojify(true)
	req := &tg.AicomposeSetChatStyleRequest{Peer: peer}
	req.SetStyle(style)

	if _, err := f.r.onAicomposeSetChatStyle(WithUserID(context.Background(), f.free.ID), req); !tgerr.Is(err, "AICOMPOSE_FLOOD_PREMIUM") {
		t.Fatalf("free setChatStyle err = %v", err)
	}
	if ok, err := f.r.onAicomposeSetChatStyle(ctx, req); err != nil || !ok {
		t.Fatalf("setChatStyle = %v, %v", ok, err)
	}
	stored := f.r.aiChatStyleFor(ctx, f.premium.ID, domain.Peer{Type: domain.PeerTypeUser, ID: f.other.ID}, 0)
	if stored == nil || stored.ToLang != "uk" || !stored.Emojify || stored.Tone.DefaultTone != "formal" {
		t.Fatalf("stored style = %#v", stored)
	}
	if f.r.aiChatStyleFor(ctx, f.premium.ID, domain.Peer{Type: domain.PeerTypeUser, ID: f.other.ID}, 9) != nil {
		t.Fatal("topic drafts must not carry the chat style")
	}

	// A cleared draft keeps the style: clients reset it on a draft without one.
	upd := draftClearUpdate(domain.Peer{Type: domain.PeerTypeUser, ID: f.other.ID}, 0, 100, stored)
	empty, ok := upd.Draft.(*tg.DraftMessageEmpty)
	if !ok {
		t.Fatalf("draft = %T", upd.Draft)
	}
	wire, ok := empty.GetAiStyle()
	if !ok || wire.ToLang != "uk" || !wire.Emojify {
		t.Fatalf("draftMessageEmpty.ai_style = %#v, %v", wire, ok)
	}
	if tone, ok := wire.GetTone(); !ok || tone.(*tg.InputAiComposeToneDefault).Tone != "formal" {
		t.Fatalf("ai_style tone = %#v", tone)
	}
	buf := &bin.Buffer{}
	if err := upd.Encode(buf); err != nil {
		t.Fatalf("encode draft update: %v", err)
	}

	// Dialog lists add an empty draft carrying the style to styled chats.
	list := f.r.withDialogAIChatStyles(ctx, f.premium.ID, domain.DialogList{Dialogs: []domain.Dialog{
		{Peer: domain.Peer{Type: domain.PeerTypeUser, ID: f.other.ID}},
		{Peer: domain.Peer{Type: domain.PeerTypeUser, ID: f.free.ID}},
	}})
	if list.Dialogs[0].Draft == nil || list.Dialogs[0].Draft.AIStyle == nil || list.Dialogs[1].Draft != nil {
		t.Fatalf("dialogs = %#v", list.Dialogs)
	}
	if _, ok := tgDialogDraft(*list.Dialogs[0].Draft).(*tg.DraftMessageEmpty); !ok {
		t.Fatal("a style-only draft must stay draftMessageEmpty")
	}
	drafts := f.r.withDraftAIChatStyles(ctx, f.premium.ID, nil)
	if len(drafts) != 1 || drafts[0].AIStyle == nil {
		t.Fatalf("getAllDrafts overlay = %#v", drafts)
	}

	// Clearing (no style) is free and removes it.
	clear := &tg.AicomposeSetChatStyleRequest{Peer: peer}
	if ok, err := f.r.onAicomposeSetChatStyle(ctx, clear); err != nil || !ok {
		t.Fatalf("clear = %v, %v", ok, err)
	}
	if f.r.aiChatStyleFor(ctx, f.premium.ID, domain.Peer{Type: domain.PeerTypeUser, ID: f.other.ID}, 0) != nil {
		t.Fatal("style survived clearing")
	}
}

func richPlain(t tg.RichTextClass) string {
	var b strings.Builder
	walkRich(t, func(t tg.RichTextClass) {
		if p, ok := t.(*tg.TextPlain); ok {
			b.WriteString(p.Text)
		}
	})
	return b.String()
}

func walkRich(t tg.RichTextClass, visit func(tg.RichTextClass)) {
	if t == nil {
		return
	}
	visit(t)
	if c, ok := t.(*tg.TextConcat); ok {
		for _, child := range c.Texts {
			walkRich(child, visit)
		}
		return
	}
	if inner, ok := richWrapperInner(t); ok {
		walkRich(inner, visit)
		return
	}
	if f, ok := t.(*tg.TextFixed); ok {
		walkRich(f.Text, visit)
	}
}
