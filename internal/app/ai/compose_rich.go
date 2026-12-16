package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"go.uber.org/zap"

	"telesrv/internal/app/aimarkup"
	"telesrv/internal/domain"
)

// richComposeParallelism is how many segments of one rich message run at
// once; the provider's ConcurrencyLimiter still caps the whole server.
const richComposeParallelism = 2

// MaxAIComposeRichSegments bounds the text pieces of one rich message.
const MaxAIComposeRichSegments = 64

// RequirePremium returns domain.ErrAIComposePremiumRequired when AI tools are
// Premium-only and userID has no active Premium.
func (s *Service) RequirePremium(ctx context.Context, userID int64) error {
	if s == nil || !s.premiumOnly {
		return nil
	}
	if s.premium != nil && s.premium(ctx, userID) {
		return nil
	}
	return domain.ErrAIComposePremiumRequired
}

// composeMarkup sends the draft with its entities as aimarkup and rebuilds
// text + entities from the answer. When the model loses a placeholder the
// draft is sent once more as plain text and the result has no entities.
func (s *Service) composeMarkup(ctx context.Context, req domain.AIComposeRequest, tone domain.AIComposeTone, fields []zap.Field) (domain.AIComposeText, error) {
	instruction := composeInstruction(req, tone)
	enc := aimarkup.EncodeEntities(req.Text.Text, req.Text.Entities)
	marked := req
	marked.Text = domain.AIComposeText{Text: enc.Text}
	out, err := s.composeWithProviders(ctx, marked, tone, instruction, ProviderPurposeCompose, fields)
	if err != nil {
		return domain.AIComposeText{}, err
	}
	if s.drifted(req, out.Text) {
		// One more try, insisting on the language; a second miss is returned
		// as it is rather than failing the request.
		if again, err := s.composeWithProviders(ctx, marked, tone, instruction+"\n"+driftRetryRule(req), ProviderPurposeCompose, append(fields, zap.Bool("language_retry", true))); err == nil {
			out = again
		}
	}
	text, entities, decodeErr := enc.Decode(out.Text)
	if decodeErr == nil && strings.TrimSpace(text) != "" {
		return domain.AIComposeText{Text: text, Entities: entities}, nil
	}
	plain := req
	plain.Text = domain.AIComposeText{Text: req.Text.Text}
	out, err = s.composeWithProviders(ctx, plain, tone, instruction, ProviderPurposeCompose, fields)
	if err != nil {
		return domain.AIComposeText{}, err
	}
	return domain.AIComposeText{Text: aimarkup.StripMarkup(out.Text)}, nil
}

// drifted reports an answer that left the draft's language although no
// translation was asked for.
func (s *Service) drifted(req domain.AIComposeRequest, out string) bool {
	return req.TranslateToLang == "" && languageDrifted(req.Text.Text, out)
}

func driftRetryRule(req domain.AIComposeRequest) string {
	if lang := draftLanguage(req.Text.Text); lang != "" {
		return "- Important: answer in " + lang + " only, like the draft. An answer in English is wrong."
	}
	return "- Important: answer in the draft's language only. An answer in English is wrong."
}

// ComposeRich runs messages.composeRichMessageWithAI.
//
// With segments it rewrites/translates each text piece of a rich message
// (aimarkup in, aimarkup out; the RPC layer owns the markup tables and
// rebuilds the blocks). A segment that fails comes back unchanged, but if
// every segment fails the request fails.
//
// Without segments it writes a new message from the single-use tone's prompt
// and returns it as Markdown in out[0].
func (s *Service) ComposeRich(ctx context.Context, req domain.AIComposeRichRequest) ([]string, error) {
	if !s.ready() || !s.enabled {
		return nil, domain.ErrAIComposeDisabled
	}
	if req.UserID == 0 || len(req.Segments) > MaxAIComposeRichSegments {
		return nil, domain.ErrAIComposeInvalid
	}
	total := 0
	for _, seg := range req.Segments {
		total += utf8.RuneCountInString(seg)
	}
	if total > 2*domain.MaxAIComposeTextLength {
		return nil, domain.ErrAIComposeInvalid
	}
	generate := len(req.Segments) == 0
	if generate && req.Tone.Kind != domain.AIComposeToneRefSingleUse {
		return nil, domain.ErrAIComposeInvalid
	}
	if !generate && !req.Proofread && !req.Emojify && strings.TrimSpace(req.TranslateToLang) == "" && req.Tone.Empty() {
		return nil, domain.ErrAIComposeInvalid
	}
	if err := s.RequirePremium(ctx, req.UserID); err != nil {
		return nil, err
	}
	tone, _, err := s.resolveTone(ctx, req.UserID, req.Tone)
	if err != nil {
		return nil, err
	}
	if err := s.consumeRateLimit(ctx, fmt.Sprintf("ai:compose:%d", req.UserID)); err != nil {
		return nil, err
	}
	fields := []zap.Field{
		zap.Int64("user_id", req.UserID),
		zap.Int("segments", len(req.Segments)),
		zap.Int("text_len", total),
		zap.Bool("rich", true),
		zap.String("translate_to_lang", req.TranslateToLang),
	}
	if generate {
		composeReq := domain.AIComposeRequest{
			UserID: req.UserID,
			Text:   domain.AIComposeText{Text: tone.Prompt},
		}
		out, err := s.composeWithProviders(ctx, composeReq, domain.AIComposeTone{}, generateInstruction(req), ProviderPurposeTextGeneration, append(fields, zap.Bool("generate", true)))
		if err != nil {
			return nil, err
		}
		return []string{out.Text}, nil
	}

	composeReq := domain.AIComposeRequest{
		UserID:          req.UserID,
		Proofread:       req.Proofread,
		Emojify:         req.Emojify,
		TranslateToLang: req.TranslateToLang,
		Tone:            req.Tone,
	}
	out := make([]string, len(req.Segments))
	errs := make([]error, len(req.Segments))
	sem := make(chan struct{}, richComposeParallelism)
	var wg sync.WaitGroup
	for i, seg := range req.Segments {
		if !aimarkup.HasLetters(seg) {
			out[i] = seg
			continue
		}
		wg.Add(1)
		go func(i int, seg string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r := composeReq
			r.Text = domain.AIComposeText{Text: seg}
			instruction := composeInstruction(r, tone)
			res, err := s.composeWithProviders(ctx, r, tone, instruction, ProviderPurposeCompose, fields)
			if err != nil {
				errs[i] = err
				out[i] = seg
				return
			}
			if s.drifted(r, res.Text) {
				if again, err := s.composeWithProviders(ctx, r, tone, instruction+"\n"+driftRetryRule(r), ProviderPurposeCompose, append(fields, zap.Bool("language_retry", true))); err == nil {
					res = again
				}
			}
			out[i] = res.Text
		}(i, seg)
	}
	wg.Wait()
	var firstErr error
	failed := 0
	tried := 0
	for i, seg := range req.Segments {
		if !aimarkup.HasLetters(seg) {
			continue
		}
		tried++
		if errs[i] != nil {
			failed++
			if firstErr == nil || errors.Is(errs[i], domain.ErrAIComposeProviderTimeout) {
				firstErr = errs[i]
			}
		}
	}
	if tried > 0 && failed == tried {
		return nil, firstErr
	}
	return out, nil
}

func generateInstruction(req domain.AIComposeRichRequest) string {
	parts := []string{
		"You write chat messages for the user. The user describes the message they want; you write that message.",
		"Rules:",
		"- Output only the message itself. No preface, notes or explanations.",
		"- Use Markdown for structure: blank lines between paragraphs, **bold**, _italic_, and lines starting with \"- \" for lists.",
		"- Keep it suitable for a chat: clear and not longer than needed.",
	}
	if req.TranslateToLang != "" {
		parts = append(parts, "- Write the message in "+aimarkup.LanguageName(req.TranslateToLang)+".")
	} else {
		parts = append(parts, "- Write the message in the language of the user's request.")
	}
	if req.Emojify {
		parts = append(parts, "- Use a few emoji that fit the text.")
	}
	return strings.Join(parts, "\n")
}
