package domain

import "errors"

// wave4-misc: shared domain values of the Bot API wave 4 "misc" area.

// ErrForumTopicClosed refuses a message into a closed forum topic (General
// included) from a member who cannot manage topics. Telegram answers the
// MTProto error TOPIC_CLOSED; the Bot API passes the code through.
var ErrForumTopicClosed = errors.New("TOPIC_CLOSED")

// GeneralForumTopicClosedFor reports whether a message the request would post
// lands in a closed General topic: a forum message that is not in any other
// topic (reply is the resolved reply header, nil for none). Service messages
// are never refused.
func GeneralForumTopicClosedFor(channel Channel, req SendChannelMessageRequest, reply *MessageReply, general GeneralForumTopicState) bool {
	if !channel.Forum || req.Action != nil || !general.Closed {
		return false
	}
	return reply == nil || !reply.ForumTopic
}

// BotAPIUserProfileAudios is the Bot API UserProfileAudios: the audios a user
// shows on the profile (saved music).
type BotAPIUserProfileAudios struct {
	TotalCount int
	Audios     []Document
}

// BotAPIShareThemeBackdrop is one Bot API ChatShareThemeBackdrop.
type BotAPIShareThemeBackdrop struct {
	ID           int
	Name         string
	CenterColor  int
	EdgeColor    int
	PatternColor int
	TextColor    int
}

// BotAPIGiftFilter holds the filters of getUserGifts / getChatGifts.
type BotAPIGiftFilter struct {
	ExcludeUnsaved              bool
	ExcludeSaved                bool
	ExcludeUnlimited            bool
	ExcludeLimitedUpgradable    bool
	ExcludeLimitedNonUpgradable bool
	ExcludeFromBlockchain       bool
	ExcludeUnique               bool
	SortByPrice                 bool
	Offset                      string
	Limit                       int
}

// BotAPIOwnedGifts is one page of the gifts a user or chat owns, with what a
// Bot API projection needs: the catalog revision of each gift (by
// SavedStarGift.RevisionID) and the senders the bot may see.
type BotAPIOwnedGifts struct {
	TotalCount int
	NextOffset string
	Gifts      []SavedStarGift
	Catalog    map[int64]StarGift
	Users      []User
}

// BotAPIMySettings holds setMySettings: nil leaves a setting unchanged.
type BotAPIMySettings struct {
	SupportsInlineQueries          *bool
	InlineQueryPlaceholder         *string
	NeedsInlineQueryLocation       *bool
	InlineFeedbackShareDenominator *int
	CanJoinGroups                  *bool
	CanReadAllGroupMessages        *bool
	SupportsJoinRequestQueries     *bool // wave5-joinq
	SupportsGuestQueries           *bool // wave5-guest
	CanManageBots                  *bool // wave5-managed
}
