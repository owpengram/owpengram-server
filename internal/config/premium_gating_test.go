package config

import (
	"testing"

	"telesrv/internal/domain"
)

func TestLoadPremiumGatingDefaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PremiumGating != domain.DefaultPremiumGatingLimits() {
		t.Fatalf("premium gating = %+v, want Telegram defaults", cfg.PremiumGating)
	}
}

func TestLoadPremiumGatingOverrideAndValidation(t *testing.T) {
	t.Setenv("TELESRV_STORIES_ACTIVE_LIMIT_DEFAULT", "5")
	t.Setenv("TELESRV_STORIES_WEEKLY_LIMIT_PREMIUM", "1000")
	t.Setenv("TELESRV_STORY_CAPTION_LIMIT_DEFAULT", "300")
	t.Setenv("TELESRV_TRANSCRIBE_TRIAL_WEEKLY", "0")
	t.Setenv("TELESRV_TRANSCRIBE_TRIAL_DURATION_MAX", "60")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	g := cfg.PremiumGating
	if g.StoriesActiveDefault != 5 || g.StoriesWeeklyPremium != 1000 || g.StoryCaptionDefault != 300 || g.TranscribeTrialWeekly != 0 || g.TranscribeTrialDurationMax != 60 {
		t.Fatalf("premium gating overrides = %+v", g)
	}
	for key, value := range map[string]string{
		"TELESRV_STORIES_ACTIVE_LIMIT_DEFAULT":  "200",
		"TELESRV_STORY_CAPTION_LIMIT_PREMIUM":   "5000",
		"TELESRV_TRANSCRIBE_TRIAL_DURATION_MAX": "0",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, err := Load(); err == nil {
				t.Fatalf("Load accepted %s=%s", key, value)
			}
		})
	}
}
