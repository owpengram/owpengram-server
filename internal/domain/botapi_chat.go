package domain

// Bot API chat information and chat administration (getChat, getChatMember,
// banChatMember, invite links, ...). These are the gateway's answers; the
// internal/botapi package turns them into Bot API JSON.

// BotAPIChatMemberStatus is the Bot API ChatMember.status.
type BotAPIChatMemberStatus string

const (
	BotAPIChatMemberCreator       BotAPIChatMemberStatus = "creator"
	BotAPIChatMemberAdministrator BotAPIChatMemberStatus = "administrator"
	BotAPIChatMemberMember        BotAPIChatMemberStatus = "member"
	BotAPIChatMemberRestricted    BotAPIChatMemberStatus = "restricted"
	BotAPIChatMemberLeft          BotAPIChatMemberStatus = "left"
	BotAPIChatMemberKicked        BotAPIChatMemberStatus = "kicked"
)

// BotAPIChatMember is one Bot API ChatMember.
type BotAPIChatMember struct {
	User   User
	Status BotAPIChatMemberStatus
	// Broadcast is set for members of a channel: the administrator rights
	// that only exist in channels (can_post_messages, ...) are written then.
	Broadcast   bool
	IsAnonymous bool
	CustomTitle string
	CanBeEdited bool
	AdminRights ChannelAdminRights
	// BannedRights is the member's restriction (restricted members only).
	BannedRights ChannelBannedRights
	// IsMember is ChatMemberRestricted.is_member.
	IsMember bool
	// UntilDate is the restriction or ban end, 0 = forever.
	UntilDate int
}

// BotAPIChatPhoto is the current photo of a chat.
type BotAPIChatPhoto struct {
	Photo Photo
}

// BotAPIChatFullInfo is the Bot API getChat result.
type BotAPIChatFullInfo struct {
	Peer Peer
	// User is the other party of a private chat.
	User *User
	// Channel is the supergroup or channel.
	Channel *Channel
	// Bio is the user's bio, empty when hidden by privacy settings.
	Bio string
	// HasRestrictedVoiceAndVideo: the user does not accept voice and video
	// notes from the bot.
	HasRestrictedVoiceAndVideo bool
	Birthday                   Birthday
	Photo                      *Photo
	PinnedMessage              *Message
	InviteLink                 string
	LinkedChatID               int64
	// UnrestrictBoostCount mirrors Channel.BoostsUnrestrict.
	MessageAutoDeleteTime int
	MaxReactionCount      int
	// ParentChannel is the channel of a direct messages chat (parent_chat;
	// wave4-content).
	ParentChannel *Channel
	// wave4-misc: the supergroup's sticker set.
	StickerSetName   string
	CanSetStickerSet bool
	// GuardBot is the bot that processes join request queries (guard_bot;
	// administrators only). wave5-joinq
	GuardBot *User
}

// BotAPIChatInviteLink is a Bot API ChatInviteLink.
type BotAPIChatInviteLink struct {
	Link                    string
	Creator                 User
	Name                    string
	ExpireDate              int
	MemberLimit             int
	PendingJoinRequestCount int
	CreatesJoinRequest      bool
	IsPrimary               bool
	IsRevoked               bool
	// wave3-money: Stars subscription links.
	SubscriptionPeriod int
	SubscriptionPrice  int64
}

// BotAPIChatInviteLinkInput carries create/editChatInviteLink parameters.
// The Has* flags tell which fields an edit changes.
type BotAPIChatInviteLinkInput struct {
	Name                  string
	HasName               bool
	ExpireDate            int
	HasExpireDate         bool
	MemberLimit           int
	HasMemberLimit        bool
	CreatesJoinRequest    bool
	HasCreatesJoinRequest bool
}

// BotAPIUserProfilePhotos is the getUserProfilePhotos result.
type BotAPIUserProfilePhotos struct {
	TotalCount int
	Photos     []Photo
}

// BotAPIChatBoost is one Bot API ChatBoost.
type BotAPIChatBoost struct {
	BoostID        string
	AddDate        int
	ExpirationDate int
	// Source is "premium", "gift_code" or "giveaway".
	Source            string
	User              *User
	GiveawayMessageID int
	PrizeStarCount    int64
	IsUnclaimed       bool
}
