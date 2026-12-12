package config

import "telesrv/internal/domain"

// loadPremiumGatingLimits reads the free/premium limits for stories and the
// voice transcription trial. Defaults are Telegram's production values.
func loadPremiumGatingLimits(env envSource) domain.PremiumGatingLimits {
	def := domain.DefaultPremiumGatingLimits()
	return domain.PremiumGatingLimits{
		StoriesActiveDefault:           env.envIntOr("TELESRV_STORIES_ACTIVE_LIMIT_DEFAULT", def.StoriesActiveDefault),
		StoriesActivePremium:           env.envIntOr("TELESRV_STORIES_ACTIVE_LIMIT_PREMIUM", def.StoriesActivePremium),
		StoriesWeeklyDefault:           env.envIntOr("TELESRV_STORIES_WEEKLY_LIMIT_DEFAULT", def.StoriesWeeklyDefault),
		StoriesWeeklyPremium:           env.envIntOr("TELESRV_STORIES_WEEKLY_LIMIT_PREMIUM", def.StoriesWeeklyPremium),
		StoriesMonthlyDefault:          env.envIntOr("TELESRV_STORIES_MONTHLY_LIMIT_DEFAULT", def.StoriesMonthlyDefault),
		StoriesMonthlyPremium:          env.envIntOr("TELESRV_STORIES_MONTHLY_LIMIT_PREMIUM", def.StoriesMonthlyPremium),
		StoryCaptionDefault:            env.envIntOr("TELESRV_STORY_CAPTION_LIMIT_DEFAULT", def.StoryCaptionDefault),
		StoryCaptionPremium:            env.envIntOr("TELESRV_STORY_CAPTION_LIMIT_PREMIUM", def.StoryCaptionPremium),
		StorySuggestedReactionsDefault: env.envIntOr("TELESRV_STORY_SUGGESTED_REACTIONS_LIMIT_DEFAULT", def.StorySuggestedReactionsDefault),
		StorySuggestedReactionsPremium: env.envIntOr("TELESRV_STORY_SUGGESTED_REACTIONS_LIMIT_PREMIUM", def.StorySuggestedReactionsPremium),
		TranscribeTrialWeekly:          env.envIntOr("TELESRV_TRANSCRIBE_TRIAL_WEEKLY", def.TranscribeTrialWeekly),
		TranscribeTrialDurationMax:     env.envIntOr("TELESRV_TRANSCRIBE_TRIAL_DURATION_MAX", def.TranscribeTrialDurationMax),
	}
}
