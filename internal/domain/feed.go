package domain

// News feed (Layer 235-237: feed.*, channels.editChannelNews,
// channels.joinChannel for_news, channel.in_news).
//
// The "Added" feed (filter_id 0) merges posts of the broadcast channels the
// account follows: channels it subscribed to news-only (in_news: not shown in
// the chat list) plus the broadcast channels it is a member of, restricted to
// the folders chosen in the feed settings.

const (
	// FeedAddedFilterID is the only feed filter the server materializes.
	FeedAddedFilterID = 0
	// MaxFeedLimit caps one feed.getFeed page. Clients may ask for more (the
	// desktop client asks for up to 200); the request is clamped, not rejected.
	MaxFeedLimit = 100
	// MaxFeedSourceChannels bounds the channel set of one feed query.
	MaxFeedSourceChannels = 2000
	// MaxFeedHiddenChannelsLimit caps one feed.getHiddenChannels page.
	MaxFeedHiddenChannelsLimit = 100
	// MaxFeedFilterIDs bounds the folder list stored in the feed settings.
	MaxFeedFilterIDs = 64
	// MaxFeedLangs bounds the do-not-translate language list.
	MaxFeedLangs = 64
	// MaxFeedLangLength bounds one language code.
	MaxFeedLangLength = 16
)

// FeedPosition is a feed cursor: a channel post identified by its date,
// channel and message id.
//
// Feed order (newest first) matches the client's comparison: a later date is
// newer; at the same date the smaller channel id is newer; in the same channel
// the larger message id is newer.
type FeedPosition struct {
	Date      int
	ChannelID int64
	MsgID     int
}

// IsZero reports whether the position is unset.
func (p FeedPosition) IsZero() bool {
	return p.Date == 0 && p.ChannelID == 0 && p.MsgID == 0
}

// CompareFeedPositions returns +1 when a is newer than b, -1 when a is older
// and 0 when both name the same post.
func CompareFeedPositions(a, b FeedPosition) int {
	switch {
	case a.Date != b.Date:
		if a.Date > b.Date {
			return 1
		}
		return -1
	case a.ChannelID != b.ChannelID:
		if a.ChannelID < b.ChannelID {
			return 1
		}
		return -1
	case a.MsgID != b.MsgID:
		if a.MsgID > b.MsgID {
			return 1
		}
		return -1
	}
	return 0
}

// FeedPositionOf returns the feed position of a channel post.
func FeedPositionOf(msg ChannelMessage) FeedPosition {
	return FeedPosition{Date: msg.Date, ChannelID: msg.ChannelID, MsgID: msg.ID}
}

// FeedSettings is the per-account feed configuration (TL feedSettings).
type FeedSettings struct {
	ExcludeArchive bool
	OpenAdded      bool
	ExpandedView   bool
	// FilterIDs lists the dialog folders whose broadcast channels feed the
	// Added tab; empty means every member broadcast channel.
	FilterIDs           []int
	TranslateToLang     string
	DoNotTranslateLangs []string
}

// Clone returns a deep copy of the settings.
func (s FeedSettings) Clone() FeedSettings {
	s.FilterIDs = append([]int(nil), s.FilterIDs...)
	s.DoNotTranslateLangs = append([]string(nil), s.DoNotTranslateLangs...)
	return s
}

// FeedMemberChannel is a broadcast channel the account is an active member
// of, with the data the feed needs to pick sources and advance read state.
type FeedMemberChannel struct {
	ChannelID      int64
	FolderID       int
	ReadInboxMaxID int
	Creator        bool
}

// FeedNewsSubscription is a news-only subscription to a broadcast channel.
type FeedNewsSubscription struct {
	ChannelID    int64
	SubscribedAt int
}

// FeedMessagesRequest selects one page of feed posts.
type FeedMessagesRequest struct {
	ChannelIDs []int64
	// Offset is exclusive: only posts strictly older than it are returned.
	Offset FeedPosition
	// MaxPosition (inclusive) drops posts newer than it.
	MaxPosition FeedPosition
	// MinPosition (exclusive) drops posts that are not newer than it.
	MinPosition FeedPosition
	Limit       int
}

// FeedHiddenChannel is a channel the account hid from its feed.
type FeedHiddenChannel struct {
	ChannelID int64
	HiddenAt  int
}
