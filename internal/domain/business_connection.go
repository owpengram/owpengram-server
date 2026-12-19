package domain

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
)

// wave4-business: Telegram Business connected bots, the Bot API side.
//
// A BusinessBotConnection is the Bot API BusinessConnection: one row per
// (business account, bot) pair. Its id is what the bot passes as
// business_connection_id. The row is kept when the owner disconnects the bot
// (Enabled=false), so the bot can still read it with getBusinessConnection
// and a later reconnect gets the same id back.

// Bot API update kinds of connected business bots.
const (
	BotAPIUpdateBusinessConnection      BotAPIUpdateKind = "business_connection"
	BotAPIUpdateBusinessMessage         BotAPIUpdateKind = "business_message"
	BotAPIUpdateEditedBusinessMessage   BotAPIUpdateKind = "edited_business_message"
	BotAPIUpdateDeletedBusinessMessages BotAPIUpdateKind = "deleted_business_messages"
	BusinessPeerUsageWindowSeconds                       = 24 * 60 * 60
	BusinessEditWindowSeconds                            = 48 * 60 * 60
	MaxBusinessDeleteMessageIDs                          = 100
	MaxBusinessStarTransfer             int64            = 10000
)

// StarsReasonBusinessTransfer is transferBusinessAccountStars: Stars moved
// from a business account's balance to its connected bot.
const StarsReasonBusinessTransfer StarsTransactionReason = "business_transfer"

var (
	// ErrBusinessConnectionNotFound: the id is unknown or belongs to another bot.
	ErrBusinessConnectionNotFound = errors.New("business connection not found")
	// ErrBusinessConnectionDisabled: the owner disconnected the bot or lost
	// Telegram Premium.
	ErrBusinessConnectionDisabled = errors.New("business connection disabled")
)

// BusinessBotConnection is one business account's connection to a bot.
type BusinessBotConnection struct {
	ID          string
	OwnerUserID int64
	BotUserID   int64
	Rights      BusinessBotRights
	// Enabled is false once the owner disconnected the bot (or connected
	// another one). The Bot API is_enabled is Enabled && the owner has Premium.
	Enabled   bool
	Date      int // when the connection was first made
	UpdatedAt int
}

// BusinessBotMessage is a message of a business account's chat that its
// bot saw (a business_message) or sent. It answers what the bot needs later:
// which chat a deleted id was in, and whether the bot sent the message.
type BusinessBotMessage struct {
	OwnerUserID  int64
	MessageID    int
	PeerUserID   int64
	BotUserID    int64
	ConnectionID string
	Outgoing     bool
	SentByBot    bool
	Date         int
}

// BusinessBotStory is a story a bot posted for a business account.
type BusinessBotStory struct {
	OwnerUserID  int64
	StoryID      int
	BotUserID    int64
	ConnectionID string
	Date         int
}

// BotAPIBusinessEvent is the payload of the four business update kinds.
type BotAPIBusinessEvent struct {
	ConnectionID string `json:"connection_id"`
	OwnerUserID  int64  `json:"owner_user_id"`
	BotUserID    int64  `json:"bot_user_id"`
	// business_connection
	Enabled        bool              `json:"enabled,omitempty"`
	Rights         BusinessBotRights `json:"rights"`
	ConnectionDate int               `json:"connection_date,omitempty"`
	// business_message / edited_business_message: the id in the owner's box.
	MessageID int  `json:"message_id,omitempty"`
	SentByBot bool `json:"sent_by_bot,omitempty"`
	// deleted_business_messages
	MessageIDs []int `json:"message_ids,omitempty"`
}

// ValidateBusinessEvent checks a business payload for its kind. Chat is the
// customer for the message kinds.
func ValidateBusinessEvent(kind BotAPIUpdateKind, e *BotAPIEvent) bool {
	b := e.Business
	if b == nil || b.ConnectionID == "" || len(b.ConnectionID) > 64 || b.OwnerUserID <= 0 || b.BotUserID <= 0 {
		return false
	}
	switch kind {
	case BotAPIUpdateBusinessConnection:
		return e.ActorUserID == b.OwnerUserID
	case BotAPIUpdateBusinessMessage, BotAPIUpdateEditedBusinessMessage:
		return e.Chat.Type == PeerTypeUser && e.Chat.ID > 0 && b.MessageID > 0
	case BotAPIUpdateDeletedBusinessMessages:
		return e.Chat.Type == PeerTypeUser && e.Chat.ID > 0 && len(b.MessageIDs) > 0
	default:
		return false
	}
}

// IsBusinessKind reports whether kind is one of the business update kinds.
func (k BotAPIUpdateKind) IsBusinessKind() bool {
	switch k {
	case BotAPIUpdateBusinessConnection, BotAPIUpdateBusinessMessage,
		BotAPIUpdateEditedBusinessMessage, BotAPIUpdateDeletedBusinessMessages:
		return true
	default:
		return false
	}
}

// BotAPIBusinessContext is the business connection a Bot API call acts
// through, checked by the HTTP layer and carried in the request context.
type BotAPIBusinessContext struct {
	Connection BusinessBotConnection
}

type botAPIBusinessContextKey struct{}

// WithBotAPIBusinessConnection marks ctx as acting through conn.
func WithBotAPIBusinessConnection(ctx context.Context, conn BusinessBotConnection) context.Context {
	return context.WithValue(ctx, botAPIBusinessContextKey{}, BotAPIBusinessContext{Connection: conn})
}

// BotAPIBusinessConnectionFrom returns the business connection of ctx.
func BotAPIBusinessConnectionFrom(ctx context.Context) (BusinessBotConnection, bool) {
	if ctx == nil {
		return BusinessBotConnection{}, false
	}
	v, ok := ctx.Value(botAPIBusinessContextKey{}).(BotAPIBusinessContext)
	if !ok || v.Connection.ID == "" {
		return BusinessBotConnection{}, false
	}
	return v.Connection, true
}

// BusinessStarsTransfer moves Stars from a business account to its bot.
type BusinessStarsTransfer struct {
	OwnerUserID int64
	BotUserID   int64
	Amount      int64
	// Key is the ledger idempotency key: a replay with the same key moves
	// nothing and answers the stored result.
	Key  string
	Date int
}

// Valid checks the transfer before any ledger access.
func (t BusinessStarsTransfer) Valid() bool {
	return t.OwnerUserID > 0 && t.BotUserID > 0 && t.OwnerUserID != t.BotUserID &&
		t.Amount >= 1 && t.Amount <= MaxBusinessStarTransfer && t.Key != "" && len(t.Key) <= 128 && t.Date > 0
}

// BusinessStarsTransferResult is the settled transfer.
type BusinessStarsTransferResult struct {
	OwnerBalance int64
	BotBalance   int64
	Duplicate    bool
}

// NewBusinessConnectionID returns a fresh random business_connection_id.
func NewBusinessConnectionID() string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic(err)
	}
	return "bc" + base64.RawURLEncoding.EncodeToString(buf[:])
}

// BotAPIBusinessConnectionView is getBusinessConnection's answer.
type BotAPIBusinessConnectionView struct {
	Connection BusinessBotConnection
	Owner      User
	// IsEnabled is the Bot API is_enabled: connected and the owner has Premium.
	IsEnabled bool
}

// BotAPIAcceptedGiftTypes is the Bot API AcceptedGiftTypes object.
type BotAPIAcceptedGiftTypes struct {
	UnlimitedGifts      bool
	LimitedGifts        bool
	UniqueGifts         bool
	PremiumSubscription bool
	GiftsFromChannels   bool
}

// BotAPIOwnedGiftsFilter is the filter of getBusinessAccountGifts.
type BotAPIOwnedGiftsFilter struct {
	ExcludeUnsaved              bool
	ExcludeSaved                bool
	ExcludeUnlimited            bool
	ExcludeLimitedUpgradable    bool
	ExcludeLimitedNonUpgradable bool
	ExcludeUnique               bool
	Offset                      string
	Limit                       int
}

// BotAPIBusinessOwnedGifts is a page of a business account's gifts.
type BotAPIBusinessOwnedGifts struct {
	Total      int
	NextOffset string
	Gifts      []SavedStarGift
	Catalog    map[int64]StarGift
	Users      []User
	Now        int
}

// BotAPIBusinessStoryInput is the story a business bot posts or edits.
type BotAPIBusinessStoryInput struct {
	Kind           string // photo or video
	File           BotAPIFileInput
	Caption        string
	Entities       []MessageEntity
	Period         int
	PostToChatPage bool
	ProtectContent bool
}

// BotAPIBusinessStoryView is a Bot API Story of a business account.
type BotAPIBusinessStoryView struct {
	StoryID int
	Owner   User
}
