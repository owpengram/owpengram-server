package domain

import (
	"errors"
	"strconv"
	"strings"
)

var (
	// ErrBotCommandScopeInvalid: a bot command scope with a bad type or chat.
	ErrBotCommandScopeInvalid = errors.New("bot command scope invalid")
	// ErrBotCommandLangCodeInvalid: language_code is not "" or ISO 639-1.
	ErrBotCommandLangCodeInvalid = errors.New("bot command lang code invalid")
	// ErrBotScopedSettingsUnsupported: the bot store cannot keep per-scope
	// commands or per-user menu buttons.
	ErrBotScopedSettingsUnsupported = errors.New("bot scoped settings unsupported")
)

// BotCommandScopeType is a Bot API BotCommandScope type (MTProto botCommandScope*).
type BotCommandScopeType string

const (
	BotCommandScopeDefault               BotCommandScopeType = "default"
	BotCommandScopeAllPrivateChats       BotCommandScopeType = "all_private_chats"
	BotCommandScopeAllGroupChats         BotCommandScopeType = "all_group_chats"
	BotCommandScopeAllChatAdministrators BotCommandScopeType = "all_chat_administrators"
	BotCommandScopeChat                  BotCommandScopeType = "chat"
	BotCommandScopeChatAdministrators    BotCommandScopeType = "chat_administrators"
	BotCommandScopeChatMember            BotCommandScopeType = "chat_member"
)

// BotCommandScope says where a bot command list applies. Peer is set for the
// chat, chat_administrators and chat_member scopes (a private chat is the
// user peer, a group is the channel peer); UserID only for chat_member.
type BotCommandScope struct {
	Type   BotCommandScopeType
	Peer   Peer
	UserID int64
}

// IsDefault reports whether the scope is the bot-wide default one.
func (s BotCommandScope) IsDefault() bool {
	return s.Type == "" || s.Type == BotCommandScopeDefault
}

// Valid checks the scope's shape. Group-only scopes need a channel peer.
func (s BotCommandScope) Valid() bool {
	switch s.Type {
	case "", BotCommandScopeDefault, BotCommandScopeAllPrivateChats, BotCommandScopeAllGroupChats, BotCommandScopeAllChatAdministrators:
		return s.Peer == (Peer{}) && s.UserID == 0
	case BotCommandScopeChat:
		return (s.Peer.Type == PeerTypeUser || s.Peer.Type == PeerTypeChannel) && s.Peer.ID > 0 && s.UserID == 0
	case BotCommandScopeChatAdministrators:
		return s.Peer.Type == PeerTypeChannel && s.Peer.ID > 0 && s.UserID == 0
	case BotCommandScopeChatMember:
		return s.Peer.Type == PeerTypeChannel && s.Peer.ID > 0 && s.UserID > 0
	default:
		return false
	}
}

// Key is the stable storage key of the scope.
func (s BotCommandScope) Key() string {
	switch s.Type {
	case "", BotCommandScopeDefault:
		return string(BotCommandScopeDefault)
	case BotCommandScopeChat, BotCommandScopeChatAdministrators:
		return string(s.Type) + ":" + string(s.Peer.Type) + ":" + strconv.FormatInt(s.Peer.ID, 10)
	case BotCommandScopeChatMember:
		return string(s.Type) + ":" + string(s.Peer.Type) + ":" + strconv.FormatInt(s.Peer.ID, 10) + ":" + strconv.FormatInt(s.UserID, 10)
	default:
		return string(s.Type)
	}
}

// BotCommandBucket is one stored command list: a scope plus a language code
// ("" = every language).
type BotCommandBucket struct {
	Scope    string
	LangCode string
}

// DefaultBotCommandBucket is the bot-wide list kept on the bot profile itself.
var DefaultBotCommandBucket = BotCommandBucket{Scope: string(BotCommandScopeDefault)}

// NormalizeBotCommandLangCode accepts "" or a two-letter ISO 639-1 code, as
// the Bot API language_code parameter of setMyCommands does.
func NormalizeBotCommandLangCode(raw string) (string, bool) {
	code := strings.ToLower(strings.TrimSpace(raw))
	if code == "" {
		return "", true
	}
	if len(code) != 2 || code[0] < 'a' || code[0] > 'z' || code[1] < 'a' || code[1] > 'z' {
		return "", false
	}
	return code, true
}

// BotLangCodeFromClient turns a client language code ("en", "pt-br",
// "zh-hans") into the two-letter code bots see, or "".
func BotLangCodeFromClient(raw string) string {
	code := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.IndexAny(code, "-_"); i >= 0 {
		code = code[:i]
	}
	out, ok := NormalizeBotCommandLangCode(code)
	if !ok {
		return ""
	}
	return out
}

// BotCommandBucketsForPrivateChat is the Bot API lookup order for the user's
// private chat with the bot: chat, all_private_chats, default; each with the
// user's language first.
func BotCommandBucketsForPrivateChat(userID int64, lang string) []BotCommandBucket {
	return botCommandBuckets(lang,
		BotCommandScope{Type: BotCommandScopeChat, Peer: Peer{Type: PeerTypeUser, ID: userID}},
		BotCommandScope{Type: BotCommandScopeAllPrivateChats},
		BotCommandScope{Type: BotCommandScopeDefault},
	)
}

// BotCommandBucketsForGroup is the Bot API lookup order for a member of a
// group: chat_member, chat_administrators (admins), chat,
// all_chat_administrators (admins), all_group_chats, default; each with the
// user's language first.
func BotCommandBucketsForGroup(channelID, userID int64, isAdmin bool, lang string) []BotCommandBucket {
	group := Peer{Type: PeerTypeChannel, ID: channelID}
	scopes := []BotCommandScope{{Type: BotCommandScopeChatMember, Peer: group, UserID: userID}}
	if isAdmin {
		scopes = append(scopes, BotCommandScope{Type: BotCommandScopeChatAdministrators, Peer: group})
	}
	scopes = append(scopes, BotCommandScope{Type: BotCommandScopeChat, Peer: group})
	if isAdmin {
		scopes = append(scopes, BotCommandScope{Type: BotCommandScopeAllChatAdministrators})
	}
	scopes = append(scopes, BotCommandScope{Type: BotCommandScopeAllGroupChats}, BotCommandScope{Type: BotCommandScopeDefault})
	return botCommandBuckets(lang, scopes...)
}

func botCommandBuckets(lang string, scopes ...BotCommandScope) []BotCommandBucket {
	out := make([]BotCommandBucket, 0, 2*len(scopes))
	for _, scope := range scopes {
		if scope.Type == BotCommandScopeChatMember && scope.UserID <= 0 {
			continue
		}
		key := scope.Key()
		if lang != "" {
			out = append(out, BotCommandBucket{Scope: key, LangCode: lang})
		}
		out = append(out, BotCommandBucket{Scope: key})
	}
	return out
}
