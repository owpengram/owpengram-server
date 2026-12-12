package help

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"

	"telesrv/internal/domain"
)

// premiumGatingAppConfig advertises the Premium limits the server enforces
// (domain.PremiumGatingLimits, Telegram's values). The clients read these keys
// to show the limit / Premium offer before asking the server, and the server
// answers with the matching Telegram error when they are exceeded anyway:
//   - story_expiring_limit_* (and the stories_all_active_limit_* alias):
//     active stories, STORIES_TOO_MUCH;
//   - stories_sent_weekly/monthly_limit_*: STORY_SEND_FLOOD_WEEKLY/MONTHLY_*;
//   - story_caption_length_limit_*: MEDIA_CAPTION_TOO_LONG;
//   - stories_suggested_reactions_limit_*: reaction areas on one story;
//   - stories_entities "premium": links/formatting in story captions;
//   - transcribe_audio_trial_*: the weekly voice-to-text trial; the
//     per-account transcribe_audio_trial_cooldown_until is overlaid by
//     accountAppConfig while that account's trial is exhausted.
//
// Operator values (TELESRV_STORIES_*, TELESRV_STORY_*,
// TELESRV_TRANSCRIBE_TRIAL_*) replace these defaults in withPremiumGating.
const premiumGatingAppConfig = `,"story_expiring_limit_default":3,"story_expiring_limit_premium":100,"stories_all_active_limit_default":3,"stories_all_active_limit_premium":100,"stories_sent_weekly_limit_default":7,"stories_sent_weekly_limit_premium":700,"stories_sent_monthly_limit_default":30,"stories_sent_monthly_limit_premium":3000,"stories_suggested_reactions_limit_default":1,"stories_suggested_reactions_limit_premium":5,"story_caption_length_limit_default":200,"story_caption_length_limit_premium":2048,"stories_entities":"premium","transcribe_audio_trial_weekly_number":2,"transcribe_audio_trial_duration_max":300,"transcribe_audio_trial_cooldown_until":0`

// TranscribeTrialCooldownKey is the per-account app config key carrying the
// unix time an exhausted voice-to-text trial comes back.
const TranscribeTrialCooldownKey = "transcribe_audio_trial_cooldown_until"

// TranscribeTrialProvider reports when an account's exhausted transcription
// trial comes back (0 while it has uses left, or has Premium).
type TranscribeTrialProvider interface {
	TranscribeTrialCooldownUntil(ctx context.Context, userID int64) (int, error)
}

// WithPremiumGating advertises the configured free/premium limits. The zero
// value keeps Telegram's defaults already in the base config.
func WithPremiumGating(limits domain.PremiumGatingLimits) Option {
	return func(s *Service) {
		s.premiumGating = limits
	}
}

// WithTranscribeTrialProvider enables the per-account
// transcribe_audio_trial_cooldown_until overlay.
func WithTranscribeTrialProvider(provider TranscribeTrialProvider) Option {
	return func(s *Service) {
		s.transcribeTrials = provider
	}
}

// premiumGatingValues lists the app config keys for limits.
func premiumGatingValues(l domain.PremiumGatingLimits) map[string]int {
	return map[string]int{
		"story_expiring_limit_default":              l.StoriesActiveDefault,
		"story_expiring_limit_premium":              l.StoriesActivePremium,
		"stories_all_active_limit_default":          l.StoriesActiveDefault,
		"stories_all_active_limit_premium":          l.StoriesActivePremium,
		"stories_sent_weekly_limit_default":         l.StoriesWeeklyDefault,
		"stories_sent_weekly_limit_premium":         l.StoriesWeeklyPremium,
		"stories_sent_monthly_limit_default":        l.StoriesMonthlyDefault,
		"stories_sent_monthly_limit_premium":        l.StoriesMonthlyPremium,
		"stories_suggested_reactions_limit_default": l.StorySuggestedReactionsDefault,
		"stories_suggested_reactions_limit_premium": l.StorySuggestedReactionsPremium,
		"story_caption_length_limit_default":        l.StoryCaptionDefault,
		"story_caption_length_limit_premium":        l.StoryCaptionPremium,
		"transcribe_audio_trial_weekly_number":      l.TranscribeTrialWeekly,
		"transcribe_audio_trial_duration_max":       l.TranscribeTrialDurationMax,
	}
}

// withPremiumGating writes the configured limits over the code default or an
// operator's DB row. When that changes the content the hash moves by an
// offset derived from the values, so cached clients refetch.
func withPremiumGating(cfg domain.AppConfig, limits domain.PremiumGatingLimits) domain.AppConfig {
	if limits == (domain.PremiumGatingLimits{}) {
		return cfg
	}
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	changed := false
	offset := 5000011
	for key, value := range premiumGatingValues(limits) {
		raw := strconv.Itoa(value)
		if string(values[key]) == raw {
			continue
		}
		values[key] = json.RawMessage(raw)
		changed = true
	}
	if !changed {
		return cfg
	}
	for i, key := range sortedPremiumGatingKeys {
		offset += (i + 1) * premiumGatingValues(limits)[key]
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	return domain.AppConfig{Client: cfg.Client, Hash: cfg.Hash + offset, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}

var sortedPremiumGatingKeys = []string{
	"story_expiring_limit_default", "story_expiring_limit_premium",
	"stories_sent_weekly_limit_default", "stories_sent_weekly_limit_premium",
	"stories_sent_monthly_limit_default", "stories_sent_monthly_limit_premium",
	"stories_suggested_reactions_limit_default", "stories_suggested_reactions_limit_premium",
	"story_caption_length_limit_default", "story_caption_length_limit_premium",
	"transcribe_audio_trial_weekly_number", "transcribe_audio_trial_duration_max",
}

// transcribeTrialOverlay sets the account's trial cooldown in values; it
// reports whether anything was added. Best effort: a lookup failure only
// means the client learns about the cooldown from the next FLOOD_WAIT.
func (s *Service) transcribeTrialOverlay(ctx context.Context, userID int64, values map[string]json.RawMessage) bool {
	if s == nil || s.transcribeTrials == nil || userID <= 0 {
		return false
	}
	until, err := s.transcribeTrials.TranscribeTrialCooldownUntil(ctx, userID)
	if err != nil || until <= 0 {
		return false
	}
	values[TranscribeTrialCooldownKey] = json.RawMessage(strconv.Itoa(until))
	return true
}
