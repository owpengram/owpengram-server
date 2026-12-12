package translation

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"

	aiapp "telesrv/internal/app/ai"
	"telesrv/internal/domain"
)

// scriptedModel answers translation prompts through answer(source).
type scriptedModel struct {
	mu      sync.Mutex
	calls   []aiapp.ProviderRequest
	answer  func(source string) (string, error)
	sources []string
}

func (m *scriptedModel) Name() string { return "llm" }

func (m *scriptedModel) Compose(_ context.Context, req aiapp.ProviderRequest) (domain.AIComposeText, error) {
	m.mu.Lock()
	m.calls = append(m.calls, req)
	user := req.Request.Text.Text
	source := user[strings.Index(user, "\n\n")+2:]
	m.sources = append(m.sources, source)
	m.mu.Unlock()
	out, err := m.answer(source)
	return domain.AIComposeText{Text: out}, err
}

func (m *scriptedModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

func utf16Sub(s string, offset, length int) string {
	u := utf16.Encode([]rune(s))
	return string(utf16.Decode(u[offset : offset+length]))
}

func TestAIProviderRebuildsEntityOffsetsFromTheTranslation(t *testing.T) {
	model := &scriptedModel{answer: func(source string) (string, error) {
		if source != "🎉 <x1>Big news</x1>: we moved to {{1}}" {
			t.Errorf("model input = %q", source)
		}
		return "🎉 <x1>Великі новини</x1>: ми переїхали на {{1}}", nil
	}}
	p := NewAIProvider(model)
	text := "🎉 Big news: we moved to https://owpengram.org"
	got, err := p.Translate(context.Background(), []domain.TranslationText{{
		Text: text,
		Entities: []domain.MessageEntity{
			{Type: domain.MessageEntityBold, Offset: 3, Length: 8},
			{Type: domain.MessageEntityURL, Offset: 25, Length: 21},
		},
	}}, "uk", "")
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	out := got[0]
	if out.Text != "🎉 Великі новини: ми переїхали на https://owpengram.org" || len(out.Entities) != 2 {
		t.Fatalf("translation = %#v", out)
	}
	if utf16Sub(out.Text, out.Entities[0].Offset, out.Entities[0].Length) != "Великі новини" {
		t.Fatalf("bold covers %q", utf16Sub(out.Text, out.Entities[0].Offset, out.Entities[0].Length))
	}
	if utf16Sub(out.Text, out.Entities[1].Offset, out.Entities[1].Length) != "https://owpengram.org" {
		t.Fatalf("url covers %q", utf16Sub(out.Text, out.Entities[1].Offset, out.Entities[1].Length))
	}
	req := model.calls[0]
	if req.Purpose != aiapp.ProviderPurposeTranslation || !strings.HasPrefix(req.Request.Text.Text, "Translate to Ukrainian:\n\n") {
		t.Fatalf("request = %#v, want the language name up front", req)
	}
	if req.MaxOutputTokens <= 0 || req.MaxOutputTokens > 2*len([]rune(text))+64 {
		t.Fatalf("MaxOutputTokens = %d, want a budget near the source length", req.MaxOutputTokens)
	}
}

func TestAIProviderFallsBackToPlainTextWhenThePlaceholderIsLost(t *testing.T) {
	model := &scriptedModel{answer: func(source string) (string, error) {
		if strings.Contains(source, "{{1}}") {
			return "Подивись", nil // dropped {{1}}
		}
		return "Подивись `go test`", nil
	}}
	got, err := NewAIProvider(model).Translate(context.Background(), []domain.TranslationText{{
		Text:     "Look at `go test`",
		Entities: []domain.MessageEntity{{Type: domain.MessageEntityCode, Offset: 8, Length: 9}},
	}}, "uk", "")
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if got[0].Text != "Подивись `go test`" || len(got[0].Entities) != 0 || model.callCount() != 2 {
		t.Fatalf("translation = %#v after %d calls", got[0], model.callCount())
	}
}

func TestAIProviderSkipsTextWithoutLettersAndCachesResults(t *testing.T) {
	model := &scriptedModel{answer: func(source string) (string, error) { return "Привіт", nil }}
	p := NewAIProvider(model)
	in := []domain.TranslationText{{Text: "👍 100%"}, {Text: "Hello"}, {Text: "Hello"}}
	got, err := p.Translate(context.Background(), in, "uk", "")
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if got[0].Text != "👍 100%" || got[1].Text != "Привіт" || got[2].Text != "Привіт" {
		t.Fatalf("translations = %#v", got)
	}
	if _, err := p.Translate(context.Background(), []domain.TranslationText{{Text: "Hello"}}, "uk", ""); err != nil {
		t.Fatalf("Translate again: %v", err)
	}
	if n := model.callCount(); n > 2 {
		t.Fatalf("model called %d times; repeated texts must come from the cache", n)
	}
	before := model.callCount()
	if _, err := p.Translate(context.Background(), []domain.TranslationText{{Text: "Hello"}}, "de", ""); err != nil {
		t.Fatalf("Translate de: %v", err)
	}
	if model.callCount() != before+1 {
		t.Fatal("another language must not hit the cache")
	}
}

func TestAIProviderMapsBusyAndTimeoutToTranslationTimeout(t *testing.T) {
	for _, providerErr := range []error{domain.ErrAIComposeProviderBusy, domain.ErrAIComposeProviderTimeout, context.DeadlineExceeded} {
		model := &scriptedModel{answer: func(string) (string, error) { return "", providerErr }}
		_, err := NewAIProvider(model).Translate(context.Background(), []domain.TranslationText{{Text: "Hello"}, {Text: "World"}}, "uk", "")
		if !errors.Is(err, domain.ErrTranslationTimeout) {
			t.Fatalf("provider error %v -> %v, want ErrTranslationTimeout", providerErr, err)
		}
	}
	model := &scriptedModel{answer: func(string) (string, error) { return "", domain.ErrAIComposeProviderUnavailable }}
	if _, err := NewAIProvider(model).Translate(context.Background(), []domain.TranslationText{{Text: "Hello"}}, "uk", ""); !errors.Is(err, domain.ErrTranslationProviderUnavailable) {
		t.Fatalf("unavailable -> %v", err)
	}
}
