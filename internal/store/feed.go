package store

import (
	"context"

	"telesrv/internal/domain"
)

// FeedStore persists the news feed state (Layer 235-237): news-only channel
// subscriptions, per-account feed settings, the feed read mark and hidden
// channels, and answers the cross-channel post queries of feed.getFeed.
type FeedStore interface {
	// AddNewsSubscription subscribes userID to channelID news-only. It reports
	// whether a new subscription was created.
	AddNewsSubscription(ctx context.Context, userID, channelID int64, date int) (bool, error)
	// RemoveNewsSubscription drops the subscription and reports whether one
	// existed.
	RemoveNewsSubscription(ctx context.Context, userID, channelID int64) (bool, error)
	// GetNewsSubscription returns the subscription of userID to channelID.
	GetNewsSubscription(ctx context.Context, userID, channelID int64) (domain.FeedNewsSubscription, bool, error)
	// ListNewsSubscriptions returns every news-only subscription of userID.
	ListNewsSubscriptions(ctx context.Context, userID int64) ([]domain.FeedNewsSubscription, error)
	// NewsSubscribedChannels returns which of channelIDs userID subscribed to.
	NewsSubscribedChannels(ctx context.Context, userID int64, channelIDs []int64) (map[int64]bool, error)

	// GetFeedSettings returns the stored settings (zero value when unset).
	GetFeedSettings(ctx context.Context, userID int64) (domain.FeedSettings, error)
	// SaveFeedSettings replaces the stored settings.
	SaveFeedSettings(ctx context.Context, userID int64, settings domain.FeedSettings) error

	// GetFeedReadPosition returns the feed read mark of one filter.
	GetFeedReadPosition(ctx context.Context, userID int64, filterID int) (domain.FeedPosition, bool, error)
	// AdvanceFeedReadPosition moves the read mark forward (never backward) and
	// returns the stored mark.
	AdvanceFeedReadPosition(ctx context.Context, userID int64, filterID int, pos domain.FeedPosition) (domain.FeedPosition, error)

	// SetChannelHidden hides or unhides a channel in the account's feed.
	SetChannelHidden(ctx context.Context, userID, channelID int64, hidden bool, date int) error
	// ListHiddenChannels returns hidden channels, most recently hidden first,
	// skipping offset entries, and the total count.
	ListHiddenChannels(ctx context.Context, userID int64, offset, limit int) ([]domain.FeedHiddenChannel, int, error)

	// ListMemberBroadcastChannels returns the broadcast channels userID is an
	// active member of, with dialog folder and read state.
	ListMemberBroadcastChannels(ctx context.Context, userID int64) ([]domain.FeedMemberChannel, error)
	// ListFeedMessages returns one feed page across req.ChannelIDs, newest
	// first, together with the channels of the returned posts.
	ListFeedMessages(ctx context.Context, viewerUserID int64, req domain.FeedMessagesRequest) (domain.ChannelHistory, error)
	// FeedChannelReadMaxIDs returns, per channel, the newest post id that is
	// not newer than pos. Channels without such a post are absent.
	FeedChannelReadMaxIDs(ctx context.Context, channelIDs []int64, pos domain.FeedPosition) (map[int64]int, error)

	// --- For You ---

	// ListForYouCandidates returns recent posts of public broadcast channels
	// the viewer may see, skipping channels it hid and posts it marked not
	// interesting.
	ListForYouCandidates(ctx context.Context, viewerUserID int64, req domain.ForYouCandidatesRequest) (domain.ForYouCandidates, error)
	// ListFeedPostsByPicks returns the picked posts (albums whole) with their
	// channels and the viewer's reactions.
	ListFeedPostsByPicks(ctx context.Context, viewerUserID int64, picks []domain.ForYouPick) (domain.ChannelHistory, error)
	// SetChannelFeedExcluded takes a channel out of For You (an operator
	// action) or puts it back; it reports whether anything changed.
	SetChannelFeedExcluded(ctx context.Context, channelID int64, excluded bool) (bool, error)
	// ChannelFeedExcluded reports whether the channel is out of For You.
	ChannelFeedExcluded(ctx context.Context, channelID int64) (bool, error)

	// GetFeedInterests returns the chosen interest categories and whether
	// the account answered the picker at all.
	GetFeedInterests(ctx context.Context, userID int64) ([]int, bool, error)
	// SetFeedInterests stores the chosen interest categories.
	SetFeedInterests(ctx context.Context, userID int64, categoryIDs []int, date int) error

	// SetFeedPostFeedback stores like/dislike on a post and returns the
	// previous kind (0 when none).
	SetFeedPostFeedback(ctx context.Context, userID int64, key domain.FeedPostKey, kind domain.FeedFeedbackKind, date int) (domain.FeedFeedbackKind, error)

	// ListFeedChannelAffinity returns the stored channel affinities.
	ListFeedChannelAffinity(ctx context.Context, userID int64) (map[int64]domain.FeedChannelAffinity, error)
	// AddFeedChannelAffinity decays each stored score to now and adds the
	// delta.
	AddFeedChannelAffinity(ctx context.Context, userID int64, deltas map[int64]float64, now int) error

	// ListForYouServed returns the posts served to one device (the account's
	// permanent auth key; 0 when unknown) since the given date, newest first.
	ListForYouServed(ctx context.Context, userID, authKeyID int64, since int) ([]domain.ForYouServed, error)
	// RecordForYouServed remembers a batch served to one device and prunes
	// the account's entries (every device) older than the retention window.
	RecordForYouServed(ctx context.Context, userID, authKeyID, sessionID int64, keys []domain.FeedPostKey, now int) error
}
