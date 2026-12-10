package rpc

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// News feed (Layer 235-237).
//
// The Added tab (filter 0) is real: posts of news-only subscriptions plus the
// member broadcast channels picked by the feed settings, newest first, with a
// persisted read mark. For You, interests, likes and feed events are in
// feed_foryou.go. Translation and sponsored posts are answered with empty
// results so the client renders an empty tab instead of an error. None of these methods ever returns
// ACCESS_DENIED or PREMIUM_ACCOUNT_REQUIRED: the desktop client closes the
// whole News section on those.

const (
	defaultFeedLimit = 20
	// maxFeedReadChannels bounds the member channels feed.readFeed advances
	// in one call.
	maxFeedReadChannels = 200
)

func (r *Router) registerFeed(d *tlprofile.Dispatcher) {
	registerRPC[*tg.FeedGetFeedRequest](d, tlprofile.SemanticMethodFeedGetFeed, func(ctx context.Context, req *tg.FeedGetFeedRequest) (any, error) {
		return r.onFeedGetFeed(ctx, req)
	})
	registerRPC[*tg.FeedReadFeedRequest](d, tlprofile.SemanticMethodFeedReadFeed, func(ctx context.Context, req *tg.FeedReadFeedRequest) (any, error) {
		return r.onFeedReadFeed(ctx, req)
	})
	registerRPC[*tg.FeedGetSettingsRequest](d, tlprofile.SemanticMethodFeedGetSettings, func(ctx context.Context, _ *tg.FeedGetSettingsRequest) (any, error) {
		return r.onFeedGetSettings(ctx)
	})
	registerRPC[*tg.FeedSetSelectedTabRequest](d, tlprofile.SemanticMethodFeedSetSelectedTab, func(ctx context.Context, req *tg.FeedSetSelectedTabRequest) (any, error) {
		return r.updateFeedSettings(ctx, func(s *domain.FeedSettings) { s.OpenAdded = req.OpenAdded })
	})
	registerRPC[*tg.FeedSetExpandedViewRequest](d, tlprofile.SemanticMethodFeedSetExpandedView, func(ctx context.Context, req *tg.FeedSetExpandedViewRequest) (any, error) {
		return r.updateFeedSettings(ctx, func(s *domain.FeedSettings) { s.ExpandedView = req.ExpandedView })
	})
	registerRPC[*tg.FeedSetForYouSettingsRequest](d, tlprofile.SemanticMethodFeedSetForYouSettings, func(ctx context.Context, req *tg.FeedSetForYouSettingsRequest) (any, error) {
		return r.onFeedSetForYouSettings(ctx, req)
	})
	registerRPC[*tg.FeedGetForYouRequest](d, tlprofile.SemanticMethodFeedGetForYou, func(ctx context.Context, req *tg.FeedGetForYouRequest) (any, error) {
		return r.onFeedGetForYou(ctx, req)
	})
	registerRPC[*tg.FeedGetInterestCategoriesRequest](d, tlprofile.SemanticMethodFeedGetInterestCategories, func(ctx context.Context, req *tg.FeedGetInterestCategoriesRequest) (any, error) {
		return r.onFeedGetInterestCategories(ctx, req)
	})
	registerRPC[*tg.FeedSetInterestCategoriesRequest](d, tlprofile.SemanticMethodFeedSetInterestCategories, func(ctx context.Context, req *tg.FeedSetInterestCategoriesRequest) (any, error) {
		return r.onFeedSetInterestCategories(ctx, req)
	})
	registerRPC[*tg.FeedLikePostRequest](d, tlprofile.SemanticMethodFeedLikePost, func(ctx context.Context, req *tg.FeedLikePostRequest) (any, error) {
		return r.onFeedPostFeedback(ctx, req.Peer, req.MsgID, domain.FeedFeedbackLike)
	})
	registerRPC[*tg.FeedDislikePostRequest](d, tlprofile.SemanticMethodFeedDislikePost, func(ctx context.Context, req *tg.FeedDislikePostRequest) (any, error) {
		return r.onFeedPostFeedback(ctx, req.Peer, req.MsgID, domain.FeedFeedbackDislike)
	})
	registerRPC[*tg.MessagesReportFeedEventsRequest](d, tlprofile.SemanticMethodMessagesReportFeedEvents, func(ctx context.Context, req *tg.MessagesReportFeedEventsRequest) (any, error) {
		return r.onMessagesReportFeedEvents(ctx, req)
	})
	registerRPC[*tg.FeedSetChannelHiddenRequest](d, tlprofile.SemanticMethodFeedSetChannelHidden, func(ctx context.Context, req *tg.FeedSetChannelHiddenRequest) (any, error) {
		return r.onFeedSetChannelHidden(ctx, req)
	})
	registerRPC[*tg.FeedGetHiddenChannelsRequest](d, tlprofile.SemanticMethodFeedGetHiddenChannels, func(ctx context.Context, req *tg.FeedGetHiddenChannelsRequest) (any, error) {
		return r.onFeedGetHiddenChannels(ctx, req)
	})
	registerRPC[*tg.FeedTranslatePostsRequest](d, tlprofile.SemanticMethodFeedTranslatePosts, func(ctx context.Context, _ *tg.FeedTranslatePostsRequest) (any, error) {
		return nil, tgerr.New(400, "TRANSLATIONS_DISABLED")
	})
	registerRPC[*tg.FeedGetSponsoredMessagesRequest](d, tlprofile.SemanticMethodFeedGetSponsoredMessages, func(ctx context.Context, _ *tg.FeedGetSponsoredMessagesRequest) (any, error) {
		return &tg.MessagesSponsoredMessagesEmpty{}, nil
	})
	registerRPC[*tg.ChannelsEditChannelNewsRequest](d, tlprofile.SemanticMethodChannelsEditChannelNews, func(ctx context.Context, req *tg.ChannelsEditChannelNewsRequest) (any, error) {
		return r.onChannelsEditChannelNews(ctx, req)
	})
}

// --- conversions ---

func tgFeedPosition(pos domain.FeedPosition) tg.FeedPosition {
	return tg.FeedPosition{Date: pos.Date, Peer: &tg.PeerChannel{ChannelID: pos.ChannelID}, ID: pos.MsgID}
}

func domainFeedPosition(pos tg.FeedPosition) domain.FeedPosition {
	out := domain.FeedPosition{Date: pos.Date, MsgID: pos.ID}
	if peer, ok := pos.Peer.(*tg.PeerChannel); ok {
		out.ChannelID = peer.ChannelID
	}
	return out
}

func tgFeedSettings(s domain.FeedSettings) *tg.FeedSettings {
	out := &tg.FeedSettings{FilterIDs: append([]int{}, s.FilterIDs...)}
	out.SetExcludeArchive(s.ExcludeArchive)
	out.SetOpenAdded(s.OpenAdded)
	out.SetExpandedView(s.ExpandedView)
	if s.TranslateToLang != "" {
		out.SetForYouTranslateToLang(s.TranslateToLang)
	}
	if len(s.DoNotTranslateLangs) > 0 {
		out.SetForYouDoNotTranslateLangs(append([]string{}, s.DoNotTranslateLangs...))
	}
	return out
}

func normalizeFeedFilterIDs(ids []int) []int {
	out := make([]int, 0, len(ids))
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) == domain.MaxFeedFilterIDs {
			break
		}
	}
	return out
}

func normalizeFeedLang(code string) string {
	code = strings.TrimSpace(code)
	if len(code) > domain.MaxFeedLangLength {
		return ""
	}
	return code
}

func normalizeFeedLangs(codes []string) []string {
	out := make([]string, 0, len(codes))
	seen := make(map[string]struct{}, len(codes))
	for _, code := range codes {
		code = normalizeFeedLang(code)
		if code == "" {
			continue
		}
		if _, ok := seen[code]; ok {
			continue
		}
		seen[code] = struct{}{}
		out = append(out, code)
		if len(out) == domain.MaxFeedLangs {
			break
		}
	}
	return out
}

// --- settings ---

func (r *Router) loadFeedSettings(ctx context.Context, userID int64) (domain.FeedSettings, error) {
	if r.deps.Feed == nil {
		return domain.FeedSettings{}, nil
	}
	settings, err := r.deps.Feed.GetFeedSettings(ctx, userID)
	if err != nil {
		return domain.FeedSettings{}, internalErr()
	}
	return settings, nil
}

func (r *Router) onFeedGetSettings(ctx context.Context) (*tg.FeedSettings, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	settings, err := r.loadFeedSettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	return tgFeedSettings(settings), nil
}

// updateFeedSettings applies mutate to the stored settings and returns the
// full result. Without a feed store the change is applied to defaults and not
// kept.
func (r *Router) updateFeedSettings(ctx context.Context, mutate func(*domain.FeedSettings)) (*tg.FeedSettings, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	settings, err := r.loadFeedSettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	mutate(&settings)
	if r.deps.Feed != nil {
		if err := r.deps.Feed.SaveFeedSettings(ctx, userID, settings); err != nil {
			return nil, internalErr()
		}
	}
	return tgFeedSettings(settings), nil
}

func (r *Router) onFeedSetForYouSettings(ctx context.Context, req *tg.FeedSetForYouSettingsRequest) (*tg.FeedSettings, error) {
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	return r.updateFeedSettings(ctx, func(s *domain.FeedSettings) {
		// An absent translate_to_lang means "do not translate".
		lang, _ := req.GetTranslateToLang()
		s.TranslateToLang = normalizeFeedLang(lang)
		// An absent do_not_translate_langs keeps the stored exceptions.
		if langs, ok := req.GetDoNotTranslateLangs(); ok {
			s.DoNotTranslateLangs = normalizeFeedLangs(langs)
		}
	})
}

// --- sources ---

// feedSources returns the channels that feed the Added tab: every news-only
// subscription plus the member broadcast channels picked by the settings.
// members holds only the picked member channels.
func (r *Router) feedSources(ctx context.Context, userID int64, settings domain.FeedSettings) (ids []int64, members []domain.FeedMemberChannel, err error) {
	if r.deps.Feed == nil {
		return nil, nil, nil
	}
	subs, err := r.deps.Feed.ListNewsSubscriptions(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	all, err := r.deps.Feed.ListMemberBroadcastChannels(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	folders := r.feedFolders(ctx, userID, settings.FilterIDs)
	seen := make(map[int64]struct{}, len(subs)+len(all))
	for _, ch := range all {
		if settings.ExcludeArchive && ch.FolderID == domain.DialogArchiveFolderID {
			continue
		}
		if len(folders) > 0 && !feedFoldersInclude(folders, ch) {
			continue
		}
		seen[ch.ChannelID] = struct{}{}
		ids = append(ids, ch.ChannelID)
		members = append(members, ch)
	}
	for _, sub := range subs {
		if _, ok := seen[sub.ChannelID]; ok {
			continue
		}
		seen[sub.ChannelID] = struct{}{}
		ids = append(ids, sub.ChannelID)
	}
	if len(ids) > domain.MaxFeedSourceChannels {
		ids = ids[:domain.MaxFeedSourceChannels]
	}
	return ids, members, nil
}

// feedFolders loads the dialog folders named by filterIDs. Unknown ids are
// ignored; when none of them exists the result is empty and every member
// broadcast channel is a source.
func (r *Router) feedFolders(ctx context.Context, userID int64, filterIDs []int) []domain.DialogFolder {
	if len(filterIDs) == 0 || r.deps.Dialogs == nil {
		return nil
	}
	list, err := r.deps.Dialogs.GetDialogFolders(ctx, userID)
	if err != nil {
		if r.log != nil {
			r.log.Warn("feed: load dialog folders failed", zap.Error(err))
		}
		return nil
	}
	wanted := make(map[int]struct{}, len(filterIDs))
	for _, id := range filterIDs {
		wanted[id] = struct{}{}
	}
	var out []domain.DialogFolder
	for _, folder := range list.Folders {
		if _, ok := wanted[folder.ID]; ok {
			out = append(out, folder)
		}
	}
	return out
}

func feedFoldersInclude(folders []domain.DialogFolder, ch domain.FeedMemberChannel) bool {
	for _, folder := range folders {
		if feedFolderIncludes(folder, ch) {
			return true
		}
	}
	return false
}

// feedFolderIncludes evaluates the folder rules that apply to a broadcast
// channel. Muted/read exclusions are not evaluated: the feed is a post list,
// not a chat list.
func feedFolderIncludes(folder domain.DialogFolder, ch domain.FeedMemberChannel) bool {
	matches := func(peers []domain.DialogFolderPeer) bool {
		for _, p := range peers {
			if p.Peer.Type == domain.PeerTypeChannel && p.Peer.ID == ch.ChannelID {
				return true
			}
		}
		return false
	}
	if matches(folder.ExcludePeers) {
		return false
	}
	if matches(folder.PinnedPeers) || matches(folder.IncludePeers) {
		return true
	}
	if folder.IsChatlist || !folder.Broadcasts {
		return false
	}
	return !(folder.ExcludeArchived && ch.FolderID == domain.DialogArchiveFolderID)
}

// --- feed.getFeed ---

func (r *Router) onFeedGetFeed(ctx context.Context, req *tg.FeedGetFeedRequest) (tg.FeedFeedMessagesClass, error) {
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	settings, err := r.loadFeedSettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	if sources, ok := req.GetSettings(); ok {
		settings.ExcludeArchive = sources.ExcludeArchive
		if ids, ok := sources.GetFilterIDs(); ok {
			settings.FilterIDs = normalizeFeedFilterIDs(ids)
		}
		if r.deps.Feed != nil {
			if err := r.deps.Feed.SaveFeedSettings(ctx, userID, settings); err != nil {
				return nil, internalErr()
			}
		}
	}
	// Never feedMessagesNotModified: the desktop client treats it as an empty
	// first page without an end marker.
	out := &tg.FeedFeedMessages{
		Settings: *tgFeedSettings(settings),
		Messages: []tg.MessageClass{},
		Chats:    []tg.ChatClass{},
		Users:    []tg.UserClass{},
	}
	if r.deps.Feed == nil || req.FilterID != domain.FeedAddedFilterID {
		return out, nil
	}
	readPos, hasRead, err := r.deps.Feed.GetFeedReadPosition(ctx, userID, domain.FeedAddedFilterID)
	if err != nil {
		return nil, internalErr()
	}
	if hasRead {
		out.SetReadMaxPosition(tgFeedPosition(readPos))
	}
	ids, _, err := r.feedSources(ctx, userID, settings)
	if err != nil {
		return nil, internalErr()
	}
	if len(ids) == 0 {
		return out, nil
	}
	limit := req.Limit
	if limit <= 0 {
		limit = defaultFeedLimit
	}
	if limit > domain.MaxFeedLimit {
		limit = domain.MaxFeedLimit
	}
	query := domain.FeedMessagesRequest{ChannelIDs: ids, Limit: limit}
	if pos, ok := req.GetOffsetPosition(); ok {
		query.Offset = domainFeedPosition(pos)
	} else if req.OffsetToMaxRead && hasRead {
		query.Offset = readPos
	}
	if pos, ok := req.GetMaxPosition(); ok {
		query.MaxPosition = domainFeedPosition(pos)
	}
	if pos, ok := req.GetMinPosition(); ok {
		query.MinPosition = domainFeedPosition(pos)
	}
	history, err := r.deps.Feed.ListFeedMessages(ctx, userID, query)
	if err != nil {
		return nil, internalErr()
	}
	if len(history.Messages) == 0 {
		return out, nil
	}
	feedChannelIDs := make([]int64, 0, len(history.Channels))
	for _, ch := range history.Channels {
		feedChannelIDs = append(feedChannelIDs, ch.ID)
	}
	feedChannels := history.Channels
	history = r.enrichChannelHistory(ctx, userID, history)
	r.maybeEnqueueExpiredChannelWebPageResolves(userID, history.Messages)
	for _, msg := range history.Messages {
		if item := tgChannelMessage(userID, msg); item != nil {
			out.Messages = append(out.Messages, item)
		}
	}
	out.Users = tgUsersForViewer(userID, history.Users)
	out.Chats = r.feedChats(ctx, userID, feedChannels, feedChannelIDs, history.Channels)
	r.applyPeerReadModels(ctx, userID, out.Users, out.Chats)
	out.SetMaxPosition(tgFeedPosition(domain.FeedPositionOf(history.Messages[0])))
	out.SetMinPosition(tgFeedPosition(domain.FeedPositionOf(history.Messages[len(history.Messages)-1])))
	return out, nil
}

// feedChats projects the channels of feed posts with the viewer's own state
// (member, or left + in_news for news-only subscriptions), and companion
// channels (forward sources) in their min form.
func (r *Router) feedChats(ctx context.Context, userID int64, feedChannels []domain.Channel, feedIDs []int64, all []domain.Channel) []tg.ChatClass {
	chats := make([]tg.ChatClass, 0, len(all))
	seen := make(map[int64]struct{}, len(all))
	var views map[int64]domain.ChannelView
	if r.deps.Channels != nil && len(feedIDs) > 0 {
		list, err := r.deps.Channels.GetChannels(ctx, userID, feedIDs)
		if err == nil {
			views = make(map[int64]domain.ChannelView, len(list))
			for _, view := range list {
				views[view.Channel.ID] = view
			}
		}
	}
	for _, ch := range feedChannels {
		if _, ok := seen[ch.ID]; ok {
			continue
		}
		seen[ch.ID] = struct{}{}
		if view, ok := views[ch.ID]; ok {
			chats = append(chats, tgChannelChatForView(userID, view))
			continue
		}
		chats = append(chats, tgChannelChatMin(userID, ch))
	}
	for _, ch := range all {
		if _, ok := seen[ch.ID]; ok {
			continue
		}
		seen[ch.ID] = struct{}{}
		chats = append(chats, tgChannelChatMin(userID, ch))
	}
	return chats
}

// --- feed.readFeed ---

func (r *Router) onFeedReadFeed(ctx context.Context, req *tg.FeedReadFeedRequest) (tg.UpdatesClass, error) {
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	stored := domainFeedPosition(req.MaxPosition)
	if r.deps.Feed != nil && req.FilterID == domain.FeedAddedFilterID && !stored.IsZero() {
		stored, err = r.deps.Feed.AdvanceFeedReadPosition(ctx, userID, req.FilterID, stored)
		if err != nil {
			return nil, internalErr()
		}
		r.readFeedMemberChannels(ctx, userID, stored)
	}
	// The client confirms its read only when the reply carries
	// updateReadFeed(filter, max_position >= sent); the stored mark is never
	// older than the sent one.
	return &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateReadFeed{FilterID: req.FilterID, MaxPosition: tgFeedPosition(stored)}},
		Users:   []tg.UserClass{},
		Chats:   []tg.ChatClass{},
		Date:    int(r.clock.Now().Unix()),
	}, nil
}

// readFeedMemberChannels marks the member source channels read up to the
// feed read mark, as channels.readHistory would. Best effort: the feed mark is
// already stored.
func (r *Router) readFeedMemberChannels(ctx context.Context, userID int64, pos domain.FeedPosition) {
	if r.deps.Channels == nil || r.deps.Feed == nil {
		return
	}
	settings, err := r.deps.Feed.GetFeedSettings(ctx, userID)
	if err != nil {
		return
	}
	_, members, err := r.feedSources(ctx, userID, settings)
	if err != nil || len(members) == 0 {
		return
	}
	ids := make([]int64, 0, len(members))
	readInbox := make(map[int64]int, len(members))
	for _, m := range members {
		ids = append(ids, m.ChannelID)
		readInbox[m.ChannelID] = m.ReadInboxMaxID
	}
	maxIDs, err := r.deps.Feed.FeedChannelReadMaxIDs(ctx, ids, pos)
	if err != nil {
		if r.log != nil {
			r.log.Warn("feed: read bounds failed", zap.Error(err))
		}
		return
	}
	pending := make([]int64, 0, len(maxIDs))
	for channelID, maxID := range maxIDs {
		if maxID > readInbox[channelID] {
			pending = append(pending, channelID)
		}
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i] < pending[j] })
	if len(pending) > maxFeedReadChannels {
		pending = pending[:maxFeedReadChannels]
	}
	now := int(r.clock.Now().Unix())
	for _, channelID := range pending {
		read, err := r.deps.Channels.ReadHistory(ctx, userID, domain.ReadChannelHistoryRequest{
			UserID:    userID,
			ChannelID: channelID,
			MaxID:     maxIDs[channelID],
			Date:      now,
		})
		if err != nil || read.ReadOnly {
			continue
		}
		if _, err := r.recordChannelReadInbox(ctx, userID, read); err != nil {
			continue
		}
		r.pushChannelReadOutboxUpdates(ctx, read.ChannelID, read.OutboxUpdates)
	}
}

// --- hidden channels ---

func (r *Router) onFeedSetChannelHidden(ctx context.Context, req *tg.FeedSetChannelHiddenRequest) (bool, error) {
	if req == nil {
		return false, inputRequestInvalidErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return false, internalErr()
	}
	if r.deps.Feed == nil {
		return true, nil
	}
	channelID, err := r.channelIDFromInput(ctx, userID, req.Channel)
	if err != nil {
		return false, err
	}
	if err := r.deps.Feed.SetChannelHidden(ctx, userID, channelID, req.Hidden, int(r.clock.Now().Unix())); err != nil {
		return false, internalErr()
	}
	return true, nil
}

func (r *Router) onFeedGetHiddenChannels(ctx context.Context, req *tg.FeedGetHiddenChannelsRequest) (*tg.FeedHiddenChannels, error) {
	out := &tg.FeedHiddenChannels{Items: []tg.FeedHiddenChannel{}, Chats: []tg.ChatClass{}, Users: []tg.UserClass{}}
	if req == nil {
		return out, nil
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if r.deps.Feed == nil {
		return out, nil
	}
	offset, _ := strconv.Atoi(req.Offset)
	if offset < 0 {
		offset = 0
	}
	limit := req.Limit
	if limit <= 0 || limit > domain.MaxFeedHiddenChannelsLimit {
		limit = domain.MaxFeedHiddenChannelsLimit
	}
	items, total, err := r.deps.Feed.ListHiddenChannels(ctx, userID, offset, limit)
	if err != nil {
		return nil, internalErr()
	}
	out.Count = total
	if offset+len(items) < total {
		out.NextOffset = strconv.Itoa(offset + len(items))
	}
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		out.Items = append(out.Items, tg.FeedHiddenChannel{Peer: &tg.PeerChannel{ChannelID: item.ChannelID}, HiddenAt: item.HiddenAt})
		ids = append(ids, item.ChannelID)
	}
	if r.deps.Channels != nil && len(ids) > 0 {
		if views, err := r.deps.Channels.GetChannels(ctx, userID, ids); err == nil {
			for _, view := range views {
				out.Chats = append(out.Chats, tgChannelChatForView(userID, view))
			}
		}
	}
	r.applyPeerReadModels(ctx, userID, nil, out.Chats)
	return out, nil
}
