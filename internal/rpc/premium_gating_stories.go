package rpc

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// Story posting limits and Premium-only story options, as on Telegram:
//
//   - active stories (story_expiring_limit_*, 3 / 100): STORIES_TOO_MUCH;
//   - stories sent in a rolling 7 / 30 days (stories_sent_weekly_limit_* 7 /
//     700, stories_sent_monthly_limit_* 30 / 3000):
//     STORY_SEND_FLOOD_WEEKLY_<date> / STORY_SEND_FLOOD_MONTHLY_<date>, where
//     <date> is the unix time the next story becomes possible (DrKLO compares
//     it with the current time, StoriesController.checkStoryError);
//   - caption length (story_caption_length_limit_*, 200 / 2048):
//     MEDIA_CAPTION_TOO_LONG;
//   - suggested-reaction areas (stories_suggested_reactions_limit_*, 1 / 5);
//   - lifetimes other than 24h (6h, 12h, 48h) and links/formatting in the
//     caption (stories_entities = "premium") need Premium.
//
// The counters apply to stories on the user's own profile; channel stories
// are governed by boosts. stories.canSendStory reports the same errors, which
// is where the clients learn about a limit before uploading. Premium lapsing
// changes nothing already posted: stories stay up until they expire.

// storyPostingStatsService is implemented by app/stories.Service.
type storyPostingStatsService interface {
	StoryPostingStats(ctx context.Context, userID int64, q domain.StoryPostingStatsQuery) (domain.StoryPostingStats, bool, error)
}

// storyPosterPremium reports whether userID posts stories with Premium
// limits; the system accounts are treated as Premium.
func (r *Router) storyPosterPremium(ctx context.Context, userID int64) (bool, error) {
	if domain.IsSystemUserID(userID) {
		return true, nil
	}
	return r.senderPremium(ctx, userID)
}

// storyPostingRemaining enforces the active/weekly/monthly limits for a story
// userID is about to post as peer and returns how many more active stories
// fit (stories.canSendStory count_remains).
func (r *Router) storyPostingRemaining(ctx context.Context, userID int64, peer domain.Peer, premium bool) (int, error) {
	if peer.Type != domain.PeerTypeUser || peer.ID != userID {
		return domain.DefaultStoryCanSendRemaining, nil
	}
	svc, ok := r.deps.Stories.(storyPostingStatsService)
	if !ok {
		return domain.DefaultStoryCanSendRemaining, nil
	}
	limits := r.premiumGatingLimits()
	activeLimit := limits.StoriesActive(premium)
	now := int(r.clock.Now().Unix())
	stats, counted, err := svc.StoryPostingStats(ctx, userID, domain.StoryPostingStatsQuery{
		Owner:      peer,
		Now:        now,
		WeekLimit:  limits.StoriesWeekly(premium),
		MonthLimit: limits.StoriesMonthly(premium),
	})
	if err != nil {
		return 0, storyErr(err)
	}
	if !counted {
		return domain.DefaultStoryCanSendRemaining, nil
	}
	return storyPostingRemainingFromStats(stats, activeLimit)
}

func storyPostingRemainingFromStats(stats domain.StoryPostingStats, activeLimit int) (int, error) {
	if stats.Active >= activeLimit {
		return 0, tgerr400("STORIES_TOO_MUCH")
	}
	if stats.WeekBlockingDate != 0 {
		return 0, tgerr400(fmt.Sprintf("STORY_SEND_FLOOD_WEEKLY_%d", stats.WeekBlockingDate+domain.StoryWeeklyWindowSeconds))
	}
	if stats.MonthBlockingDate != 0 {
		return 0, tgerr400(fmt.Sprintf("STORY_SEND_FLOOD_MONTHLY_%d", stats.MonthBlockingDate+domain.StoryMonthlyWindowSeconds))
	}
	return activeLimit - stats.Active, nil
}

// gateStorySend checks a stories.sendStory request against the posting
// limits and the Premium-only options; it returns the caption entities to
// store (formatting removed for non-premium posters).
func (r *Router) gateStorySend(ctx context.Context, userID int64, peer domain.Peer, req *tg.StoriesSendStoryRequest, period int) ([]tg.MessageEntityClass, error) {
	premium, err := r.storyPosterPremium(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !premium && !domain.StoryPeriodFree(period) {
		return nil, premiumAccountRequiredErr()
	}
	areas, _ := req.GetMediaAreas()
	if err := r.checkStoryCaptionAndAreas(premium, req.Caption, areas); err != nil {
		return nil, err
	}
	if _, err := r.storyPostingRemaining(ctx, userID, peer, premium); err != nil {
		return nil, err
	}
	return storyCaptionEntitiesFor(premium, req.Entities), nil
}

// gateStoryEdit applies the caption, area and formatting rules to a
// stories.editStory request; the counters do not apply to edits.
func (r *Router) gateStoryEdit(ctx context.Context, userID int64, req *tg.StoriesEditStoryRequest, entities []tg.MessageEntityClass) ([]tg.MessageEntityClass, error) {
	caption, updateCaption := req.GetCaption()
	areas, updateAreas := req.GetMediaAreas()
	if !updateCaption && !updateAreas {
		return entities, nil
	}
	premium, err := r.storyPosterPremium(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !updateCaption {
		caption = ""
	}
	if !updateAreas {
		areas = nil
	}
	if err := r.checkStoryCaptionAndAreas(premium, caption, areas); err != nil {
		return nil, err
	}
	return storyCaptionEntitiesFor(premium, entities), nil
}

func (r *Router) checkStoryCaptionAndAreas(premium bool, caption string, areas []tg.MediaAreaClass) error {
	limits := r.premiumGatingLimits()
	if utf8.RuneCountInString(caption) > limits.StoryCaption(premium) {
		return mediaCaptionTooLongErr()
	}
	reactions := 0
	for _, area := range areas {
		if _, ok := area.(*tg.MediaAreaSuggestedReaction); ok {
			reactions++
		}
	}
	if reactions > limits.StorySuggestedReactions(premium) {
		if !premium && reactions <= limits.StorySuggestedReactions(true) {
			return premiumAccountRequiredErr()
		}
		return limitInvalidErr()
	}
	return nil
}

// storyCaptionEntitiesFor keeps only @mentions, #hashtags and $cashtags in a
// non-premium caption: links, formatting and custom emoji in story captions
// are Premium (app config stories_entities = "premium", which the clients
// already assume by default).
func storyCaptionEntitiesFor(premium bool, entities []tg.MessageEntityClass) []tg.MessageEntityClass {
	if premium || len(entities) == 0 {
		return entities
	}
	out := make([]tg.MessageEntityClass, 0, len(entities))
	for _, entity := range entities {
		switch entity.(type) {
		case *tg.MessageEntityMention, *tg.MessageEntityHashtag, *tg.MessageEntityCashtag:
			out = append(out, entity)
		}
	}
	return out
}
