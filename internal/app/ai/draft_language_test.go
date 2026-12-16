package ai

import (
	"context"
	"strings"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func TestDraftLanguage(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"Я не буду це робити, бо мені ніколи", "Ukrainian"},
		{"Я не буду этого делать, мне некогда", "Russian"},
		{"Я не буду гэта рабіць, ён ўжо тут", "Belarusian"},
		{"Привет", ""}, // Cyrillic without a telling letter
		{"Can you send me the file?", ""},
		{"Καλημέρα σας", "Greek"},
		{"안녕하세요 친구", "Korean"},
		{"今日は いい天気ですね", "Japanese"},
		{"你好世界", "Chinese"},
		{"ok", ""},
		{"<x1>Привіт</x1>, як справи? {{1}}", "Ukrainian"},
	} {
		if got := draftLanguage(tc.text); got != tc.want {
			t.Errorf("draftLanguage(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestLanguageDrifted(t *testing.T) {
	uk := "Я не буду це робити, бо в мене немає часу"
	for _, tc := range []struct {
		draft, out string
		want       bool
	}{
		{uk, "I shall not perform this deed, for I have no time", true},
		{uk, "Не вчиню я діла цього, бо часу не маю", false},
		{uk, "Не вчиню я цього, OwpenGram Premium тут ні до чого", false},
		{"Can you send it?", "Можеш надіслати?", false}, // Latin drafts are not judged
		{uk, "<x1>I shall not</x1>", true},
	} {
		if got := languageDrifted(tc.draft, tc.out); got != tc.want {
			t.Errorf("languageDrifted(%q, %q) = %v, want %v", tc.draft, tc.out, got, tc.want)
		}
	}
}

type seqProvider struct {
	texts []string
	seen  []ProviderRequest
}

func (p *seqProvider) Name() string { return "seq" }

func (p *seqProvider) Compose(_ context.Context, req ProviderRequest) (domain.AIComposeText, error) {
	p.seen = append(p.seen, req)
	i := len(p.seen) - 1
	if i >= len(p.texts) {
		i = len(p.texts) - 1
	}
	return domain.AIComposeText{Text: p.texts[i]}, nil
}

func TestComposeKeepsDraftLanguage(t *testing.T) {
	provider := &seqProvider{texts: []string{
		"I shall not perform this deed, for I have no time.",
		"Не вчиню я діла цього, бо часу не маю.",
	}}
	svc := NewService(memory.NewAIComposeStore(), WithProvider(provider))
	got, err := svc.Compose(context.Background(), domain.AIComposeRequest{
		UserID: 1001,
		Text:   domain.AIComposeText{Text: "Я не буду це робити, бо в мене немає часу"},
		Tone:   domain.AIComposeToneRef{Kind: domain.AIComposeToneRefDefault, DefaultTone: "biblical"},
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if !strings.Contains(provider.seen[0].Instruction, "The draft is in Ukrainian. Write the whole answer in Ukrainian") {
		t.Fatalf("instruction lacks the language rule:\n%s", provider.seen[0].Instruction)
	}
	if len(provider.seen) != 2 || !strings.Contains(provider.seen[1].Instruction, "answer in Ukrainian only") {
		t.Fatalf("want one language retry, got %d calls", len(provider.seen))
	}
	if got.ResultText.Text != provider.texts[1] {
		t.Fatalf("result = %q", got.ResultText.Text)
	}
}

func TestComposeTranslationIsNotALanguageDrift(t *testing.T) {
	provider := &seqProvider{texts: []string{"I will not do this."}}
	svc := NewService(memory.NewAIComposeStore(), WithProvider(provider))
	got, err := svc.Compose(context.Background(), domain.AIComposeRequest{
		UserID:          1001,
		Text:            domain.AIComposeText{Text: "Я не буду це робити"},
		TranslateToLang: "en",
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if len(provider.seen) != 1 || got.ResultText.Text != "I will not do this." {
		t.Fatalf("translation retried or changed: %d calls, %q", len(provider.seen), got.ResultText.Text)
	}
	if strings.Contains(provider.seen[0].Instruction, "draft's own language") || strings.Contains(provider.seen[0].Instruction, "The draft is in") {
		t.Fatal("translation must not carry the keep-language rule")
	}
}
