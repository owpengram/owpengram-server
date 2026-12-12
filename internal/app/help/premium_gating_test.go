package help

import (
	"context"
	"encoding/json"
	"testing"

	"telesrv/internal/domain"
)

func decodeAppConfigInts(t *testing.T, cfg domain.AppConfig) map[string]any {
	t.Helper()
	var values map[string]any
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		t.Fatalf("decode app config: %v", err)
	}
	return values
}

func TestAppConfigAdvertisesPremiumGatingDefaults(t *testing.T) {
	cfg, _, err := NewService(nil, nil).GetAppConfig(context.Background(), 0, 0)
	if err != nil {
		t.Fatalf("GetAppConfig: %v", err)
	}
	values := decodeAppConfigInts(t, cfg)
	want := map[string]float64{
		"story_expiring_limit_default":              3,
		"story_expiring_limit_premium":              100,
		"stories_all_active_limit_default":          3,
		"stories_all_active_limit_premium":          100,
		"stories_sent_weekly_limit_default":         7,
		"stories_sent_weekly_limit_premium":         700,
		"stories_sent_monthly_limit_default":        30,
		"stories_sent_monthly_limit_premium":        3000,
		"stories_suggested_reactions_limit_default": 1,
		"stories_suggested_reactions_limit_premium": 5,
		"story_caption_length_limit_default":        200,
		"story_caption_length_limit_premium":        2048,
		"transcribe_audio_trial_weekly_number":      2,
		"transcribe_audio_trial_duration_max":       300,
		"transcribe_audio_trial_cooldown_until":     0,
	}
	for key, v := range want {
		if got, ok := values[key].(float64); !ok || got != v {
			t.Fatalf("%s = %v, want %v", key, values[key], v)
		}
	}
	if values["stories_entities"] != "premium" {
		t.Fatalf("stories_entities = %v, want premium", values["stories_entities"])
	}
}

func TestAppConfigPremiumGatingOverridesMoveHash(t *testing.T) {
	base, _, err := NewService(nil, nil, WithPremiumGating(domain.DefaultPremiumGatingLimits())).GetAppConfig(context.Background(), 0, 0)
	if err != nil {
		t.Fatalf("GetAppConfig defaults: %v", err)
	}
	if base.Hash != defaultAppConfigHash {
		t.Fatalf("Telegram defaults moved the hash: %d, want %d", base.Hash, defaultAppConfigHash)
	}
	limits := domain.DefaultPremiumGatingLimits()
	limits.StoriesActiveDefault = 5
	limits.TranscribeTrialWeekly = 4
	cfg, _, err := NewService(nil, nil, WithPremiumGating(limits)).GetAppConfig(context.Background(), 0, 0)
	if err != nil {
		t.Fatalf("GetAppConfig custom: %v", err)
	}
	if cfg.Hash == base.Hash {
		t.Fatalf("custom limits kept hash %d", cfg.Hash)
	}
	values := decodeAppConfigInts(t, cfg)
	if values["story_expiring_limit_default"] != float64(5) || values["stories_all_active_limit_default"] != float64(5) || values["transcribe_audio_trial_weekly_number"] != float64(4) {
		t.Fatalf("custom limits not advertised: %v %v %v", values["story_expiring_limit_default"], values["stories_all_active_limit_default"], values["transcribe_audio_trial_weekly_number"])
	}
}

type stubTrialProvider map[int64]int

func (s stubTrialProvider) TranscribeTrialCooldownUntil(_ context.Context, userID int64) (int, error) {
	return s[userID], nil
}

func TestAppConfigTranscribeTrialCooldownPerAccount(t *testing.T) {
	svc := NewService(nil, nil, WithTranscribeTrialProvider(stubTrialProvider{1000000001: 1_800_600_000}))
	exhausted, _, err := svc.GetAppConfig(context.Background(), 1000000001, 0)
	if err != nil {
		t.Fatalf("GetAppConfig: %v", err)
	}
	if got := decodeAppConfigInts(t, exhausted)[TranscribeTrialCooldownKey]; got != float64(1_800_600_000) {
		t.Fatalf("cooldown = %v, want 1800600000", got)
	}
	other, _, err := svc.GetAppConfig(context.Background(), 1000000002, 0)
	if err != nil {
		t.Fatalf("GetAppConfig other: %v", err)
	}
	if got := decodeAppConfigInts(t, other)[TranscribeTrialCooldownKey]; got != float64(0) {
		t.Fatalf("other account cooldown = %v, want 0", got)
	}
	if other.Hash == exhausted.Hash {
		t.Fatalf("per-account cooldown did not change the hash")
	}
}
