package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// fakeOpenAIServer is an OpenAI-compatible chat endpoint like llama-server:
// no API key, answers via reply(system, user).
type fakeOpenAIServer struct {
	*httptest.Server
	mu       sync.Mutex
	auth     []string
	bodies   []map[string]any
	inFlight atomic.Int64
	peak     atomic.Int64
}

func newFakeOpenAIServer(t *testing.T, delay time.Duration, reply func(system, user string) string) *fakeOpenAIServer {
	t.Helper()
	f := &fakeOpenAIServer{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := f.inFlight.Add(1)
		defer f.inFlight.Add(-1)
		for {
			p := f.peak.Load()
			if n <= p || f.peak.CompareAndSwap(p, n) {
				break
			}
		}
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.auth = append(f.auth, r.Header.Get("authorization"))
		f.bodies = append(f.bodies, body)
		f.mu.Unlock()
		var system, user string
		for _, m := range body["messages"].([]any) {
			msg := m.(map[string]any)
			switch msg["role"] {
			case "system":
				system = msg["content"].(string)
			case "user":
				user = msg["content"].(string)
			}
		}
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply(system, user)}}}})
		_, _ = w.Write(out)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeOpenAIServer) lastBody() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) == 0 {
		return nil
	}
	return f.bodies[len(f.bodies)-1]
}

func selfHostedProvider(t *testing.T, f *fakeOpenAIServer, limiter *ConcurrencyLimiter) Provider {
	t.Helper()
	p, err := NewProviderFromConfig(ProviderConfig{
		Name:    "llm",
		Kind:    ProviderKindOpenAIChat,
		BaseURL: f.URL + "/v1",
		Model:   "owpengram-llm",
		Limiter: limiter,
	})
	if err != nil {
		t.Fatalf("NewProviderFromConfig without API key: %v", err)
	}
	return p
}

func TestSelfHostedOpenAIChatNeedsNoAPIKey(t *testing.T) {
	f := newFakeOpenAIServer(t, 0, func(_, user string) string { return "ok" })
	p := selfHostedProvider(t, f, nil)
	out, err := p.Compose(context.Background(), ProviderRequest{
		Instruction:     "x",
		Purpose:         ProviderPurposeTranslation,
		MaxOutputTokens: 77,
		Request:         domain.AIComposeRequest{Text: domain.AIComposeText{Text: "hello"}},
	})
	if err != nil || out.Text != "ok" {
		t.Fatalf("Compose = %#v, %v", out, err)
	}
	if f.auth[0] != "" {
		t.Fatalf("authorization header = %q, want none for a keyless server", f.auth[0])
	}
	body := f.lastBody()
	if body["model"] != "owpengram-llm" || body["max_tokens"] != float64(77) {
		t.Fatalf("body = %#v, want the alias and the per-request max_tokens", body)
	}
	if _, err := NewProviderFromConfig(ProviderConfig{Name: "remote", Kind: ProviderKindGemini}); err == nil {
		t.Fatal("a remote provider without a key must still be rejected")
	}
}

func TestConcurrencyLimiterBoundsRunningAndQueue(t *testing.T) {
	l := NewConcurrencyLimiter(1, 1)
	release1, err := l.Acquire(context.Background())
	if err != nil {
		t.Fatalf("first Acquire: %v", err)
	}
	waited := make(chan error, 1)
	go func() {
		release, err := l.Acquire(context.Background())
		if err == nil {
			release()
		}
		waited <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, waiting := l.Stats(); waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second request never queued")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := l.Acquire(context.Background()); !errors.Is(err, domain.ErrAIComposeProviderBusy) {
		t.Fatalf("third Acquire err = %v, want busy (queue full)", err)
	}
	release1()
	release1() // double release is harmless
	if err := <-waited; err != nil {
		t.Fatalf("queued Acquire: %v", err)
	}
	if running, waiting := l.Stats(); running != 0 || waiting != 0 {
		t.Fatalf("stats after release = %d/%d", running, waiting)
	}

	hold, _ := l.Acquire(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := l.Acquire(ctx); !errors.Is(err, domain.ErrAIComposeProviderTimeout) {
		t.Fatalf("Acquire past deadline err = %v, want timeout", err)
	}
	hold()
	if NewConcurrencyLimiter(0, 5) != nil {
		t.Fatal("concurrency 0 means no limiter")
	}
}

func TestSharedLimiterCapsModelServerConcurrency(t *testing.T) {
	f := newFakeOpenAIServer(t, 30*time.Millisecond, func(_, _ string) string { return "ok" })
	limiter := NewConcurrencyLimiter(2, 16)
	a := selfHostedProvider(t, f, limiter)
	b := selfHostedProvider(t, f, limiter)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		p := a
		if i%2 == 1 {
			p = b
		}
		go func() {
			defer wg.Done()
			if _, err := p.Compose(context.Background(), ProviderRequest{Instruction: "x", Request: domain.AIComposeRequest{Text: domain.AIComposeText{Text: "t"}}}); err != nil {
				t.Errorf("Compose: %v", err)
			}
		}()
	}
	wg.Wait()
	if peak := f.peak.Load(); peak > 2 {
		t.Fatalf("model server saw %d concurrent requests, limit 2", peak)
	}
}

func TestAIToolsArePremiumOnly(t *testing.T) {
	provider := &fakeProvider{text: "Polished."}
	premium := map[int64]bool{2002: true}
	svc := NewService(memory.NewAIComposeStore(),
		WithProvider(provider),
		WithPremiumOnly(true),
		WithPremiumChecker(func(_ context.Context, userID int64) bool { return premium[userID] }),
		WithRateLimiter(denyLimiter{}, 1, time.Minute),
	)
	ctx := context.Background()
	req := domain.AIComposeRequest{UserID: 1001, Text: domain.AIComposeText{Text: "fix me"}, Proofread: true}
	if _, err := svc.Compose(ctx, req); !errors.Is(err, domain.ErrAIComposePremiumRequired) {
		t.Fatalf("free Compose err = %v, want premium required (before the rate limit)", err)
	}
	if _, err := svc.ComposeRich(ctx, domain.AIComposeRichRequest{UserID: 1001, Segments: []string{"fix me"}, Proofread: true}); !errors.Is(err, domain.ErrAIComposePremiumRequired) {
		t.Fatalf("free ComposeRich err = %v", err)
	}
	if _, err := svc.CreateTone(ctx, domain.AIComposeToneInput{UserID: 1001, Title: "Pirate", Prompt: "Talk like a pirate"}); !errors.Is(err, domain.ErrAIComposePremiumRequired) {
		t.Fatalf("free CreateTone err = %v", err)
	}
	style := &domain.AIComposeStyle{Proofread: true}
	if err := svc.SetChatStyle(ctx, 1001, domain.Peer{Type: domain.PeerTypeUser, ID: 7}, style); !errors.Is(err, domain.ErrAIComposePremiumRequired) {
		t.Fatalf("free SetChatStyle err = %v", err)
	}
	if err := svc.SetChatStyle(ctx, 1001, domain.Peer{Type: domain.PeerTypeUser, ID: 7}, nil); err != nil {
		t.Fatalf("clearing a style must stay free: %v", err)
	}
	if _, err := svc.Compose(ctx, domain.AIComposeRequest{UserID: 2002, Text: domain.AIComposeText{Text: "fix me"}, Proofread: true}); !errors.Is(err, domain.ErrAIComposeRateLimited) {
		t.Fatalf("premium Compose err = %v, want to reach the rate limiter", err)
	}
	example, err := svc.GetToneExample(ctx, 1001, domain.AIComposeToneRef{Kind: domain.AIComposeToneRefDefault, DefaultTone: "formal"}, 0)
	if err != nil || example.To.Text == "" {
		t.Fatalf("free GetToneExample = %#v, %v (want the static example)", example, err)
	}
	if provider.seen.Instruction != "" {
		t.Fatalf("a free account reached the model: %#v", provider.seen)
	}
}

func TestComposeKeepsEntitiesThroughTheModel(t *testing.T) {
	provider := &fakeProvider{text: "Будь ласка, перевір <x1>нові налаштування</x1> до {{1}}"}
	svc := NewService(memory.NewAIComposeStore(), WithProvider(provider))
	got, err := svc.Compose(context.Background(), domain.AIComposeRequest{
		UserID:          1001,
		TranslateToLang: "uk",
		Text: domain.AIComposeText{
			Text: "Please check the new settings before @alice",
			Entities: []domain.MessageEntity{
				{Type: domain.MessageEntityBold, Offset: 13, Length: 16},
				{Type: domain.MessageEntityMention, Offset: 37, Length: 6},
			},
		},
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if !strings.Contains(provider.seen.Request.Text.Text, "<x1>the new settings</x1>") || !strings.Contains(provider.seen.Request.Text.Text, "{{1}}") {
		t.Fatalf("model input = %q, want markup", provider.seen.Request.Text.Text)
	}
	if !strings.Contains(provider.seen.Instruction, "Translate the draft into Ukrainian") {
		t.Fatalf("instruction = %q, want a real translation step", provider.seen.Instruction)
	}
	if got.ResultText.Text != "Будь ласка, перевір нові налаштування до @alice" || len(got.ResultText.Entities) != 2 {
		t.Fatalf("result = %#v", got.ResultText)
	}
}

func TestComposeRichRewritesSegmentsAndGenerates(t *testing.T) {
	f := newFakeOpenAIServer(t, 0, func(system, user string) string {
		if strings.Contains(system, "You write chat messages") {
			return "**Party** on Friday!\n\n- bring snacks"
		}
		if strings.Contains(user, "fail") {
			return ""
		}
		return strings.ToUpper(user[strings.LastIndex(user, "\n")+1:])
	})
	svc := NewService(memory.NewAIComposeStore(), WithProvider(selfHostedProvider(t, f, nil)))
	ctx := context.Background()
	out, err := svc.ComposeRich(ctx, domain.AIComposeRichRequest{
		UserID:    1001,
		Segments:  []string{"hello <x1>world</x1>", "1. 2. 3.", "please fail"},
		Proofread: true,
	})
	if err != nil {
		t.Fatalf("ComposeRich rewrite: %v", err)
	}
	if out[0] != "HELLO <X1>WORLD</X1>" || out[1] != "1. 2. 3." || out[2] != "please fail" {
		t.Fatalf("segments = %#v (rewritten, untouched without letters, unchanged on failure)", out)
	}
	gen, err := svc.ComposeRich(ctx, domain.AIComposeRichRequest{
		UserID: 1001,
		Tone:   domain.AIComposeToneRef{Kind: domain.AIComposeToneRefSingleUse, CustomPrompt: "invite friends to a party"},
	})
	if err != nil || len(gen) != 1 || !strings.Contains(gen[0], "**Party**") {
		t.Fatalf("ComposeRich generate = %#v, %v", gen, err)
	}
	if user := f.lastBody()["messages"].([]any)[1].(map[string]any)["content"]; user != "invite friends to a party" {
		t.Fatalf("generation prompt = %q", user)
	}
	if _, err := svc.ComposeRich(ctx, domain.AIComposeRichRequest{UserID: 1001}); !errors.Is(err, domain.ErrAIComposeInvalid) {
		t.Fatalf("generation without a prompt err = %v", err)
	}
}

func TestChatStyleRoundTrip(t *testing.T) {
	svc := NewService(memory.NewAIComposeStore(), WithProvider(&fakeProvider{text: "x"}))
	ctx := context.Background()
	peer := domain.Peer{Type: domain.PeerTypeChannel, ID: 42}
	style := domain.AIComposeStyle{
		Tone:   domain.AIComposeToneRef{Kind: domain.AIComposeToneRefDefault, DefaultTone: "formal"},
		ToLang: " UK ",
	}
	if err := svc.SetChatStyle(ctx, 1001, peer, &style); err != nil {
		t.Fatalf("SetChatStyle: %v", err)
	}
	got, ok, err := svc.ChatStyle(ctx, 1001, peer)
	if err != nil || !ok || got.ToLang != "uk" || got.Tone.DefaultTone != "formal" {
		t.Fatalf("ChatStyle = %#v %v %v", got, ok, err)
	}
	all, _ := svc.ChatStyles(ctx, 1001)
	if len(all) != 1 {
		t.Fatalf("ChatStyles = %#v", all)
	}
	if err := svc.SetChatStyle(ctx, 1001, peer, &domain.AIComposeStyle{ToLang: "ukrainian!"}); !errors.Is(err, domain.ErrAIComposeLanguageInvalid) {
		t.Fatalf("bad language err = %v", err)
	}
	single := domain.AIComposeStyle{Tone: domain.AIComposeToneRef{Kind: domain.AIComposeToneRefSingleUse, CustomPrompt: "x"}}
	if err := svc.SetChatStyle(ctx, 1001, peer, &single); !errors.Is(err, domain.ErrAIComposeToneInvalid) {
		t.Fatalf("single-use tone style err = %v", err)
	}
	if err := svc.SetChatStyle(ctx, 1001, peer, &domain.AIComposeStyle{}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if _, ok, _ := svc.ChatStyle(ctx, 1001, peer); ok {
		t.Fatal("style still stored after clearing")
	}
}

func TestTextGenerationIsPremiumOnly(t *testing.T) {
	svc := NewService(memory.NewAIComposeStore(),
		WithProvider(&fakeProvider{text: "hi"}),
		WithPremiumOnly(true),
		WithPremiumChecker(func(_ context.Context, userID int64) bool { return userID == 2002 }),
	)
	req := domain.AITextGenerationRequest{UserID: 1001, Text: domain.AIComposeText{Text: "hello"}, Instruction: "Answer."}
	if _, err := svc.GenerateText(context.Background(), req); !errors.Is(err, domain.ErrAIComposePremiumRequired) {
		t.Fatalf("free GenerateText err = %v", err)
	}
	if _, err := svc.GenerateTextStream(context.Background(), req, nil); !errors.Is(err, domain.ErrAIComposePremiumRequired) {
		t.Fatalf("free GenerateTextStream err = %v", err)
	}
	req.UserID = 2002
	if out, err := svc.GenerateText(context.Background(), req); err != nil || out.Text != "hi" {
		t.Fatalf("premium GenerateText = %#v, %v", out, err)
	}
}
