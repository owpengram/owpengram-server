package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// storyStealthService is the optional stealth-mode part of the stories
// service (*app/stories.Service implements it).
type storyStealthService interface {
	GetStealthMode(ctx context.Context, userID int64) (domain.StoryStealthMode, error)
	ActivateStealthMode(ctx context.Context, userID int64, now int, past, future bool) (domain.StoryStealthActivation, error)
}

func (r *Router) storyStealthSvc() (storyStealthService, bool) {
	svc, ok := r.deps.Stories.(storyStealthService)
	return svc, ok
}

// onStoriesGetAllStories returns the story feed together with the caller's
// current stealth mode, which clients take from every
// stories.allStories / stories.allStoriesNotModified.
func (r *Router) onStoriesGetAllStories(ctx context.Context, req *tg.StoriesGetAllStoriesRequest) (tg.StoriesAllStoriesClass, error) {
	out, err := r.onStoriesGetAllStoriesFeed(ctx, req)
	if err != nil || out == nil {
		return out, err
	}
	userID, _, uerr := r.currentUserID(ctx)
	if uerr != nil || userID == 0 {
		return out, nil
	}
	mode := r.storyStealthModeFor(ctx, userID)
	switch v := out.(type) {
	case *tg.StoriesAllStories:
		v.StealthMode = mode
	case *tg.StoriesAllStoriesNotModified:
		v.StealthMode = mode
	}
	return out, nil
}

// storyStealthModeFor returns the TL stealth state at now (expired timers
// dropped). A read failure degrades to "no stealth": it only drives client UI.
func (r *Router) storyStealthModeFor(ctx context.Context, userID int64) tg.StoriesStealthMode {
	svc, ok := r.storyStealthSvc()
	if !ok || userID == 0 {
		return tg.StoriesStealthMode{}
	}
	mode, err := svc.GetStealthMode(ctx, userID)
	if err != nil {
		r.log.Warn("load story stealth mode", zap.Int64("user_id", userID), zap.Error(err))
		return tg.StoriesStealthMode{}
	}
	return tgStoriesStealthMode(mode, int(r.clock.Now().Unix()))
}

func tgStoriesStealthMode(mode domain.StoryStealthMode, now int) tg.StoriesStealthMode {
	mode = mode.At(now)
	out := tg.StoriesStealthMode{}
	if mode.ActiveUntil > 0 {
		out.SetActiveUntilDate(mode.ActiveUntil)
	}
	if mode.CooldownUntil > 0 {
		out.SetCooldownUntilDate(mode.CooldownUntil)
	}
	return out
}

func tgStoriesStealthModeUpdates(mode domain.StoryStealthMode, date int) *tg.Updates {
	return &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateStoriesStealthMode{StealthMode: tgStoriesStealthMode(mode, date)}},
		Users:   []tg.UserClass{},
		Chats:   []tg.ChatClass{},
		Date:    date,
		Seq:     0,
	}
}

// activateStoryStealthMode implements stories.activateStealthMode (Telegram
// Premium):
//   - past: the caller's plain views from the last stories_stealth_past_period
//     (300 s) are erased;
//   - future: the caller's views are not recorded for the next
//     stories_stealth_future_period (1500 s);
//   - either starts stories_stealth_cooldown_period (10800 s); a call inside the
//     cooldown changes nothing and returns the current state.
//
// The new state goes back as updateStoriesStealthMode and to the caller's
// other sessions.
func (r *Router) activateStoryStealthMode(ctx context.Context, req *tg.StoriesActivateStealthModeRequest) (tg.UpdatesClass, error) {
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	past, future := storyStealthPastRequested(req), storyStealthFutureRequested(req)
	if !past && !future {
		return nil, inputRequestInvalidErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if userID == 0 {
		return nil, authKeyUnregisteredErr()
	}
	if !r.userIsPremium(ctx, userID) {
		return nil, premiumAccountRequiredErr()
	}
	now := int(r.clock.Now().Unix())
	svc, ok := r.storyStealthSvc()
	if !ok {
		// No stories backend wired: nothing can be stored, report no state.
		return tgStoriesStealthModeUpdates(domain.StoryStealthMode{}, now), nil
	}
	act, err := svc.ActivateStealthMode(ctx, userID, now, past, future)
	if err != nil {
		return nil, storyErr(err)
	}
	for _, owner := range act.AffectedOwners {
		// The authors' own view counters/recent viewers changed.
		if owner.Type == domain.PeerTypeUser {
			r.invalidateStoryProjectionCache(owner.ID, owner)
		} else {
			r.invalidateStoryProjectionCacheForPeer(owner)
		}
	}
	updates := tgStoriesStealthModeUpdates(act.Mode, now)
	if act.Activated {
		r.pushUserMessage(ctx, userID, "push stories stealth mode", tgStoriesStealthModeUpdates(act.Mode, now))
	}
	return updates, nil
}

// storyViewsListRestricted reports whether stories.getStoryViewsList must hide
// the full viewers list of an expired story: only Premium authors keep it
// (Telegram "permanent views history").
func (r *Router) storyViewsListRestricted(ctx context.Context, userID int64, owner domain.Peer) bool {
	return owner.Type == domain.PeerTypeUser && !r.userIsPremium(ctx, userID)
}
