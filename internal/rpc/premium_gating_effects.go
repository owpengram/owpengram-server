package rpc

import (
	"context"

	"telesrv/internal/domain"
)

// messageEffectErr validates the message effect of a user send. An id outside
// the messages.getAvailableEffects catalog is EFFECT_ID_INVALID; an effect
// whose catalog entry has premium_required needs Premium and is refused with
// PREMIUM_ACCOUNT_REQUIRED (the clients only offer those effects to Premium
// accounts and show the Premium offer otherwise). Bots are exempt, as the Bot
// API documents every effect for bots, and so are the system accounts.
func (r *Router) messageEffectErr(ctx context.Context, userID int64, effect int64) error {
	if effect == 0 {
		return nil
	}
	if r.deps.Files == nil {
		return effectIDInvalidErr()
	}
	effects, _, err := r.deps.Files.AvailableEffects(ctx)
	if err != nil {
		return effectIDInvalidErr()
	}
	var entry domain.AvailableEffect
	found := false
	for _, e := range effects {
		if e.ID == effect {
			entry, found = e, true
			break
		}
	}
	if !found {
		return effectIDInvalidErr()
	}
	if !entry.PremiumRequired || domain.IsSystemUserID(userID) || r.deps.Users == nil {
		return nil
	}
	u, err := r.deps.Users.Self(ctx, userID)
	if err != nil {
		return internalErr()
	}
	if u.Bot || u.PremiumActiveAt(r.clock.Now().Unix()) {
		return nil
	}
	return premiumAccountRequiredErr()
}
