package transcription

import (
	"context"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// TrialUsers loads the account whose trial is asked about.
type TrialUsers interface {
	ByID(ctx context.Context, id int64) (domain.User, bool, error)
}

// TrialCooldown answers app config transcribe_audio_trial_cooldown_until
// (help.TranscribeTrialProvider): the unix time an account's exhausted
// voice-to-text trial comes back, 0 while uses are left and for accounts the
// trial does not apply to (Premium, bots, system accounts).
type TrialCooldown struct {
	users  TrialUsers
	trials store.TranscribeTrialStore
	limits domain.PremiumGatingLimits
	now    func() time.Time
}

// NewTrialCooldown creates the provider; limits zero means Telegram's values.
func NewTrialCooldown(users TrialUsers, trials store.TranscribeTrialStore, limits domain.PremiumGatingLimits) *TrialCooldown {
	return &TrialCooldown{users: users, trials: trials, limits: limits.OrDefault(), now: time.Now}
}

func (c *TrialCooldown) TranscribeTrialCooldownUntil(ctx context.Context, userID int64) (int, error) {
	if c == nil || c.users == nil || c.trials == nil || userID <= 0 || domain.IsSystemUserID(userID) || c.limits.TranscribeTrialWeekly <= 0 {
		return 0, nil
	}
	u, found, err := c.users.ByID(ctx, userID)
	if err != nil || !found {
		return 0, err
	}
	now := c.now().Unix()
	if u.Bot || u.PremiumActiveAt(now) {
		return 0, nil
	}
	state, err := c.trials.TranscribeTrialState(ctx, userID, 0, int(now), c.limits.TranscribeTrialWeekly)
	if err != nil || state.Remaining > 0 {
		return 0, err
	}
	return state.UntilDate, nil
}
