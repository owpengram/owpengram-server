package rpc

import (
	"context"
	"errors"
	"strings"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave4-misc: read-only profile methods: getUserProfileAudios,
// getChatShareThemeBackdrops, getUserPersonalChatMessages, getUserGifts,
// getChatGifts and getUniqueGift. Each shows the bot what a client of the
// same account would see, with the same privacy rules.

// BotAPIGetUserProfileAudios implements getUserProfileAudios: the user's
// saved music, empty when the user's privacy hides it from the bot.
func (r *Router) BotAPIGetUserProfileAudios(ctx context.Context, botID, userID int64, offset, limit int) (domain.BotAPIUserProfileAudios, error) {
	if r == nil || botID == 0 {
		return domain.BotAPIUserProfileAudios{}, errors.New("BOT_INVALID")
	}
	user, err := r.botAPIChatUser(ctx, botID, userID)
	if err != nil {
		return domain.BotAPIUserProfileAudios{}, err
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > maxSavedMusicLimit {
		limit = maxSavedMusicLimit
	}
	if r.deps.Account == nil || user.Deleted {
		return domain.BotAPIUserProfileAudios{}, nil
	}
	allowed, err := r.canSeeSavedMusic(ctx, botID, userID)
	if err != nil {
		return domain.BotAPIUserProfileAudios{}, err
	}
	if !allowed {
		return domain.BotAPIUserProfileAudios{}, nil
	}
	list, err := r.deps.Account.ListSavedMusic(ctx, userID, offset, limit)
	if err != nil {
		return domain.BotAPIUserProfileAudios{}, err
	}
	return domain.BotAPIUserProfileAudios{TotalCount: list.Count, Audios: list.Documents}, nil
}

// BotAPIGetChatShareThemeBackdrops implements getChatShareThemeBackdrops:
// the same catalog messages.getShareThemeBackdrops serves.
func (r *Router) BotAPIGetChatShareThemeBackdrops(context.Context, int64) ([]domain.BotAPIShareThemeBackdrop, error) {
	catalog, ok := shareThemeBackdrops(0).(*tg.ShareThemeBackdrops)
	if !ok || catalog == nil {
		return []domain.BotAPIShareThemeBackdrop{}, nil
	}
	options := catalog.Backdrops
	out := make([]domain.BotAPIShareThemeBackdrop, 0, len(options))
	for _, option := range options {
		out = append(out, domain.BotAPIShareThemeBackdrop{
			ID:           option.BackdropID,
			Name:         option.Name,
			CenterColor:  option.CenterColor,
			EdgeColor:    option.EdgeColor,
			PatternColor: option.PatternColor,
			TextColor:    option.TextColor,
		})
	}
	return out, nil
}

// botAPIMaxPersonalChatMessages is getUserPersonalChatMessages' limit.
const botAPIMaxPersonalChatMessages = 20

// BotAPIGetUserPersonalChatMessages implements getUserPersonalChatMessages:
// the last messages of the channel the user shows on the profile. A user
// with no personal channel, or one the bot cannot read, has none.
func (r *Router) BotAPIGetUserPersonalChatMessages(ctx context.Context, botID, userID int64, limit int) ([]domain.Message, error) {
	if r == nil || botID == 0 {
		return nil, errors.New("BOT_INVALID")
	}
	if limit < 1 || limit > botAPIMaxPersonalChatMessages {
		return nil, errors.New("LIMIT_INVALID")
	}
	user, err := r.botAPIChatUser(ctx, botID, userID)
	if err != nil {
		return nil, err
	}
	if user.Deleted || user.PersonalChannelID == 0 || r.deps.Channels == nil {
		return []domain.Message{}, nil
	}
	view, err := r.deps.Channels.ResolveChannel(ctx, botID, user.PersonalChannelID)
	if err != nil || view.Channel.ID == 0 || view.Channel.Deleted {
		return []domain.Message{}, nil
	}
	history, err := r.deps.Channels.GetHistory(ctx, botID, domain.ChannelHistoryFilter{
		ChannelID: view.Channel.ID,
		Limit:     limit,
	})
	if err != nil {
		return []domain.Message{}, nil
	}
	out := make([]domain.Message, 0, len(history.Messages))
	for _, msg := range history.Messages {
		if msg.Action != nil || len(out) == limit {
			continue
		}
		out = append(out, botAPIMessageFromChannel(botID, msg))
	}
	return out, nil
}

// BotAPIGetUserGifts implements getUserGifts: the gifts a user shows on the
// profile. Hidden (unsaved) gifts are the owner's only.
func (r *Router) BotAPIGetUserGifts(ctx context.Context, botID, userID int64, filter domain.BotAPIGiftFilter) (domain.BotAPIOwnedGifts, error) {
	if r == nil || botID == 0 {
		return domain.BotAPIOwnedGifts{}, errors.New("BOT_INVALID")
	}
	user, err := r.botAPIChatUser(ctx, botID, userID)
	if err != nil {
		return domain.BotAPIOwnedGifts{}, err
	}
	if user.Deleted {
		return domain.BotAPIOwnedGifts{}, nil
	}
	filter.ExcludeUnsaved = userID != botID || filter.ExcludeUnsaved
	if userID != botID {
		filter.ExcludeSaved = false
	}
	return r.botAPIOwnedGifts(ctx, botID, domain.Peer{Type: domain.PeerTypeUser, ID: userID}, filter)
}

// BotAPIGetChatGifts implements getChatGifts: a channel's gifts. Without
// can_post_messages the bot sees only the gifts saved to the profile.
func (r *Router) BotAPIGetChatGifts(ctx context.Context, botID, chatID int64, filter domain.BotAPIGiftFilter) (domain.BotAPIOwnedGifts, error) {
	if r == nil || botID == 0 {
		return domain.BotAPIOwnedGifts{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.BotAPIOwnedGifts{}, errors.New("CHAT_ID_INVALID")
	}
	if peer.Type == domain.PeerTypeUser {
		return r.BotAPIGetUserGifts(ctx, botID, peer.ID, filter)
	}
	if peer.Type != domain.PeerTypeChannel {
		return domain.BotAPIOwnedGifts{}, errors.New("CHAT_NOT_FOUND")
	}
	view, err := r.botAPIChatChannel(ctx, botID, peer.ID, false)
	if err != nil {
		return domain.BotAPIOwnedGifts{}, err
	}
	self := view.Self
	manages := self.Status == domain.ChannelMemberActive && (self.Role == domain.ChannelRoleCreator ||
		(self.Role == domain.ChannelRoleAdmin && (self.AdminRights.PostMessages || view.Channel.Megagroup)))
	if !manages {
		filter.ExcludeUnsaved = true
		filter.ExcludeSaved = false
	}
	return r.botAPIOwnedGifts(ctx, botID, peer, filter)
}

func (r *Router) botAPIOwnedGifts(ctx context.Context, botID int64, owner domain.Peer, filter domain.BotAPIGiftFilter) (domain.BotAPIOwnedGifts, error) {
	if filter.Limit <= 0 || filter.Limit > domain.MaxSavedStarGiftsLimit {
		filter.Limit = domain.MaxSavedStarGiftsLimit
	}
	if len(filter.Offset) > domain.MaxStarGiftsOffsetBytes {
		return domain.BotAPIOwnedGifts{}, errors.New("OFFSET_INVALID")
	}
	if r.deps.Gifts == nil || (filter.ExcludeUnsaved && filter.ExcludeSaved) {
		return domain.BotAPIOwnedGifts{}, nil
	}
	page, err := r.deps.Gifts.ListSavedFiltered(ctx, domain.SavedStarGiftFilter{
		Owner:               owner,
		ExcludeUnsaved:      filter.ExcludeUnsaved,
		ExcludeSaved:        filter.ExcludeSaved,
		ExcludeUnlimited:    filter.ExcludeUnlimited,
		ExcludeUnique:       filter.ExcludeUnique,
		ExcludeUpgradable:   filter.ExcludeLimitedUpgradable,
		ExcludeUnupgradable: filter.ExcludeLimitedNonUpgradable,
		Offset:              filter.Offset,
		Limit:               filter.Limit,
	})
	if err != nil {
		if errors.Is(err, domain.ErrStarGiftInvalid) {
			return domain.BotAPIOwnedGifts{}, errors.New("OFFSET_INVALID")
		}
		return domain.BotAPIOwnedGifts{}, err
	}
	gifts := page.Gifts
	uniqueIDs := make([]int64, 0)
	for _, gift := range gifts {
		if gift.UniqueGiftID != 0 {
			uniqueIDs = append(uniqueIDs, gift.UniqueGiftID)
		}
	}
	if len(uniqueIDs) > 0 {
		uniques, err := r.deps.Gifts.UniqueByIDs(ctx, uniqueIDs)
		if err != nil {
			return domain.BotAPIOwnedGifts{}, err
		}
		for i := range gifts {
			if unique, ok := uniques[gifts[i].UniqueGiftID]; ok {
				copied := unique
				gifts[i].Unique = &copied
			}
		}
	}
	catalog, err := r.resolveStarGiftCatalog(ctx, gifts)
	if err != nil {
		return domain.BotAPIOwnedGifts{}, err
	}
	// The sender and the message of a private gift are the receiver's only.
	for i := range gifts {
		if !savedStarGiftOriginalDetailsVisible(botID, gifts[i]) {
			gifts[i].FromUserID = 0
			gifts[i].Message = ""
			gifts[i].MessageEntities = nil
		}
	}
	return domain.BotAPIOwnedGifts{
		TotalCount: page.Count,
		NextOffset: page.NextOffset,
		Gifts:      gifts,
		Catalog:    catalog,
		Users:      r.domainUsersForIDs(ctx, botID, savedStarGiftUserIDs(botID, gifts)),
	}, nil
}

// BotAPIGetUniqueGift implements getUniqueGift: a collectible by its name
// (the t.me/nft/<name> slug).
func (r *Router) BotAPIGetUniqueGift(ctx context.Context, botID int64, name string) (domain.UniqueStarGift, error) {
	if r == nil || botID == 0 {
		return domain.UniqueStarGift{}, errors.New("BOT_INVALID")
	}
	slug := strings.ToLower(strings.TrimSpace(name))
	if slug == "" || len(slug) > domain.MaxStarGiftSlugBytes || r.deps.Gifts == nil {
		return domain.UniqueStarGift{}, errors.New("STARGIFT_SLUG_INVALID")
	}
	unique, found, err := r.deps.Gifts.UniqueBySlug(ctx, slug)
	if err != nil {
		return domain.UniqueStarGift{}, err
	}
	if !found {
		return domain.UniqueStarGift{}, errors.New("STARGIFT_SLUG_INVALID")
	}
	return unique, nil
}
