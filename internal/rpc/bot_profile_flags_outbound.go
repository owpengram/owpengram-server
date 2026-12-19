package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// Bot profile flags on user#… (bot_inline_placeholder, bot_inline_geo,
// bot_chat_history, bot_nochats, bot_has_main_app, bot_attach_menu) live in the
// bot profile, not in domain.User, so the plain tgUser projection cannot carry
// them. Clients keep the last user object they receive, which makes a single
// stripped copy destructive: one history page, difference or pushed update
// without the flags turns an inline bot back into a plain bot (DrKLO stops
// sending getInlineBotResults, iOS stops attaching geo_point).
//
// Instead of threading the overlay through every builder (dozens of bare
// tgUser/tgUsers call sites), the router applies it at the boundaries every
// user object crosses on its way to a client:
//   - the RPC result, in dispatchGeneratedSafely;
//   - the update push sinks (pushUserMessage*, pushCurrentSessionMessage, the
//     outbox update builder, ephemeral and welcome deliveries).
//
// Each pass is one batched, cache-backed BotInfos read and only runs when the
// payload actually carries a bot user. Objects that already carry the profile's
// flags are left untouched, so a shared or already-decorated object is never
// written again.

type outboundUsersCarrier interface {
	GetUsers() []tg.UserClass
}

// outboundUserSets returns the user vectors a canonical RPC result or an
// updates envelope puts on the wire.
func outboundUserSets(value any) [][]tg.UserClass {
	switch v := value.(type) {
	case nil:
		return nil
	case *tg.User:
		if v == nil {
			return nil
		}
		return [][]tg.UserClass{{v}}
	case []tg.UserClass:
		return [][]tg.UserClass{v}
	case *tg.UserClassVector:
		if v == nil {
			return nil
		}
		return [][]tg.UserClass{v.Elems}
	case outboundUsersCarrier:
		if users := v.GetUsers(); len(users) > 0 {
			return [][]tg.UserClass{users}
		}
	}
	return nil
}

// applyBotProfileFlagsToOutbound decorates every bot user carried by the given
// RPC results / updates envelopes with one batched profile read.
func (r *Router) applyBotProfileFlagsToOutbound(ctx context.Context, values ...any) {
	if r == nil || r.deps.Bots == nil || len(values) == 0 {
		return
	}
	var sets [][]tg.UserClass
	for _, value := range values {
		sets = append(sets, outboundUserSets(value)...)
	}
	r.applyBotProfileFlagsToUserSets(ctx, sets...)
}

func (r *Router) applyBotProfileFlagsToUpdatesBatch(ctx context.Context, updates []*tg.Updates) {
	if r == nil || r.deps.Bots == nil || len(updates) == 0 {
		return
	}
	sets := make([][]tg.UserClass, 0, len(updates))
	for _, update := range updates {
		if update != nil && len(update.Users) > 0 {
			sets = append(sets, update.Users)
		}
	}
	r.applyBotProfileFlagsToUserSets(ctx, sets...)
}

func (r *Router) applyBotProfileFlagsToUserSets(ctx context.Context, sets ...[]tg.UserClass) {
	if r == nil || r.deps.Bots == nil || len(sets) == 0 {
		return
	}
	var (
		botUsers map[int64][]*tg.User
		ids      []int64
	)
	for _, users := range sets {
		for _, item := range users {
			u, ok := item.(*tg.User)
			if !ok || u == nil || !u.Bot || u.Deleted || u.ID == 0 {
				continue
			}
			if botUsers == nil {
				botUsers = make(map[int64][]*tg.User)
			}
			if _, seen := botUsers[u.ID]; !seen {
				ids = append(ids, u.ID)
			}
			botUsers[u.ID] = append(botUsers[u.ID], u)
		}
	}
	if len(ids) == 0 {
		return
	}
	profiles := r.botProfilesByID(ctx, ids)
	for id, items := range botUsers {
		profile, found := profiles[id]
		if !found {
			continue
		}
		for _, u := range items {
			if botProfileFlagsMissing(u, profile) {
				applyBotProfileFlags(u, profile)
			}
		}
	}
}

// botProfilesByID loads bot profiles in one batch when the bots service
// supports it; the per-id fallback only exists for minimal test doubles.
func (r *Router) botProfilesByID(ctx context.Context, ids []int64) map[int64]domain.BotProfile {
	if batch, ok := r.deps.Bots.(botProfileBatchResolver); ok {
		if profiles, err := batch.BotInfos(ctx, ids); err == nil {
			return profiles
		}
	}
	profiles := make(map[int64]domain.BotProfile, len(ids))
	for _, id := range ids {
		if profile, found, err := r.deps.Bots.BotInfo(ctx, id); err == nil && found {
			profiles[id] = profile
		}
	}
	return profiles
}

// botProfileFlagsMissing reports whether applyBotProfileFlags would change u.
func botProfileFlagsMissing(u *tg.User, profile domain.BotProfile) bool {
	if u == nil {
		return false
	}
	if profile.ChatHistory && !u.BotChatHistory {
		return true
	}
	if profile.GuestChat && !u.BotGuestchat { // wave5-guest
		return true
	}
	if profile.Nochats && !u.BotNochats {
		return true
	}
	if profile.InlineGeo && !u.BotInlineGeo {
		return true
	}
	if profile.InlinePlaceholder != "" {
		if placeholder, ok := u.GetBotInlinePlaceholder(); !ok || placeholder != profile.InlinePlaceholder {
			return true
		}
	}
	if profile.HasMainApp && !u.BotHasMainApp {
		return true
	}
	if botProfileAttachMenu(profile) && !u.BotAttachMenu {
		return true
	}
	if profile.JoinRequestQueries && !u.BotGuard { // wave5-joinq
		return true
	}
	if profile.Managed.CanManageBots && !u.BotCanManageBots { // wave5-managed
		return true
	}
	return false
}

// botProfileAttachMenu reports whether the user object should carry
// bot_attach_menu. The built-in @BotFather/@PremiumBot mini apps are
// first-party: flagging them as attach-menu bots makes clients ask for the
// third-party mini app Terms of Use before every first launch (tweb, Android).
func botProfileAttachMenu(profile domain.BotProfile) bool {
	return profile.HasAttachMenu && profile.BotUserID != domain.BotFatherUserID && profile.BotUserID != domain.PremiumBotUserID
}
