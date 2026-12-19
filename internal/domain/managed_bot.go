package domain

import "errors"

// wave5-managed: managed bots (MTProto https://core.telegram.org/api/bots/managed-bots,
// Bot API 9.6). A user creates a bot of their own through a manager bot
// (bots.createBot with manager_id); the user owns it like any BotFather bot,
// and the manager bot may read and replace its token and edit who can use it.

// MaxManagedBotAccessUsers is the most users bots.editAccessSettings /
// setManagedBotAccessSettings may add besides the owner.
const MaxManagedBotAccessUsers = 10

// RequestPeerTypeCreateBot is the MarkupButton.RequestPeerType of a
// requestPeerTypeCreateBot button (Bot API request_managed_bot).
const RequestPeerTypeCreateBot = "create_bot"

// MessageServiceActionManagedBotCreated maps messageActionManagedBotCreated:
// the user created a bot managed by the bot of this private chat
// (Bot API Message.managed_bot_created).
const MessageServiceActionManagedBotCreated MessageServiceActionKind = "managed_bot_created"

// BotAPIUpdateManagedBot is Update.managed_bot (ManagedBotUpdated).
const BotAPIUpdateManagedBot BotAPIUpdateKind = "managed_bot"

// ManagedBotSettings are the manager-bot facts of a bot.
type ManagedBotSettings struct {
	// CanManageBots is user.bot_can_manage_bots: users may create bots
	// managed by this bot (BotFather toggle, setMySettings can_manage_bots).
	CanManageBots bool
	// ManagerBotID is userFull.bot_manager_id: the bot managing this one.
	ManagerBotID int64
	// AccessRestricted is bots.accessSettings.restricted: only the owner and
	// AccessUserIDs may use the bot.
	AccessRestricted bool
	AccessUserIDs    []int64
}

// Clone returns a copy that shares no slice.
func (m ManagedBotSettings) Clone() ManagedBotSettings {
	if m.AccessUserIDs != nil {
		m.AccessUserIDs = append([]int64(nil), m.AccessUserIDs...)
	}
	return m
}

// ManagedBy reports whether managerID is the manager bot of the bot.
func (p BotProfile) ManagedBy(managerID int64) bool {
	return managerID != 0 && p.Managed.ManagerBotID == managerID && p.BotUserID != managerID
}

// AllowsAccess reports whether userID may use the bot: always, unless the
// manager restricted it to the owner and the listed users.
func (p BotProfile) AllowsAccess(userID int64) bool {
	if !p.Managed.AccessRestricted || userID == 0 || userID == p.OwnerUserID || userID == p.BotUserID ||
		userID == p.Managed.ManagerBotID {
		return true
	}
	for _, id := range p.Managed.AccessUserIDs {
		if id == userID {
			return true
		}
	}
	return false
}

// NormalizeManagedBotAccessUsers drops zero ids, duplicates and the owner,
// and reports false when more than MaxManagedBotAccessUsers remain.
func NormalizeManagedBotAccessUsers(ownerUserID int64, ids []int64) ([]int64, bool) {
	out := make([]int64, 0, len(ids))
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 || id == ownerUserID {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, len(out) <= MaxManagedBotAccessUsers
}

// Managed bot failures.
var (
	// ErrBotManagerInvalid: manager_id is not a bot.
	ErrBotManagerInvalid = errors.New("bot manager invalid")
	// ErrBotManagerPermissionMissing: the manager bot has no bot_can_manage_bots.
	ErrBotManagerPermissionMissing = errors.New("bot manager permission missing")
	// ErrBotNotManaged: the bot is not managed by the caller.
	ErrBotNotManaged = errors.New("bot not managed by caller")
	// ErrManagedBotAccessUsersTooMany: more than MaxManagedBotAccessUsers users.
	ErrManagedBotAccessUsersTooMany = errors.New("too many managed bot access users")
)

// BotAPIManagedBotUpdated is ManagedBotUpdated: the owner is the event's
// ActorUserID.
type BotAPIManagedBotUpdated struct {
	BotUserID int64 `json:"bot_user_id"`
}

// BotAPIManagedBotAccessSettings is Bot API BotAccessSettings.
type BotAPIManagedBotAccessSettings struct {
	Restricted bool
	Users      []User
}

// validCreateBotRequestButton checks a requestPeerTypeCreateBot button: one
// bot, none of the name/username/photo flags (the manager learns the bot
// itself), and only the create-bot filter fields.
func validCreateBotRequestButton(b MarkupButton) bool {
	if b.ButtonID == 0 || b.MaxQuantity != 1 || b.NameRequested || b.UsernameRequested || b.PhotoRequested {
		return false
	}
	f := b.RequestPeerFilter
	if f == nil {
		return true
	}
	return !f.UserIsBotSet && !f.UserIsPremiumSet && !f.ChatHasUsernameSet && !f.ChatIsForumSet &&
		!f.ChatIsCreated && !f.BotIsMember && f.UserAdminRights == nil && f.BotAdminRights == nil &&
		len(f.SuggestedName) <= MaxBotNameLength*4 && len(f.SuggestedUsername) <= 32
}
