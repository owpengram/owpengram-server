package rpc

import "telesrv/internal/store"

// wave4-misc: TELESRV_STARREF_ENABLED=false (Config.StarRefDisabled). The
// user-facing affiliate paths see no program store, so they answer exactly
// as on a server without affiliate programs: no starref_program in bot
// profiles, empty suggested/connected lists, connectStarRefBot STARREF_EXPIRED,
// updateStarRefProgram BOT_INVALID, and no referral binding. Releasing held
// commissions and naming past commissions in the history keep working.
func (r *Router) starRefOffered() store.StarRefPrograms {
	if r == nil || r.cfg.StarRefDisabled {
		return nil
	}
	return r.starRefPrograms()
}
