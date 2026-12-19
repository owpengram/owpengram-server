package domain

import "errors"

// wave5-guest: guest mode for bots (Bot API 10.0;
// core.telegram.org/api/bots/guest-mode).
//
// A bot with guest mode on (user.bot_guestchat) can be called by @username
// in a private chat, group or supergroup it is not a member of. Each such
// mention is a guest query: the bot gets the calling message
// (updateBotGuestChatQuery / the guest_message update) and answers it once
// (messages.setBotGuestChatResult / answerGuestQuery) with an inline-query
// style result. The answer is posted into the chat by the bot itself, with
// guestchat_via_from naming the caller.
//
// A guest answer is stored as an ordinary message of the caller (so the
// caller's rights in the chat apply and every member gets it the usual way)
// whose author is the bot and whose via_bot_id is the bot. Bots never send
// messages via themselves otherwise, so "from == via bot" marks a guest
// answer everywhere it is projected (GuestBotCaller).

// BotAPIUpdateGuestMessage is the guest_message update kind.
const BotAPIUpdateGuestMessage BotAPIUpdateKind = "guest_message"

const (
	// MaxGuestBotsPerMessage is how many guest bots one message may call.
	MaxGuestBotsPerMessage = 3
	// BotGuestQueryTTLSeconds is how long a guest query can be answered.
	// Telegram does not document it; guest bots are often slow (AI answers),
	// so the window is generous.
	BotGuestQueryTTLSeconds = 15 * 60
)

// ErrBotGuestQueryInvalid: the query id is unknown, belongs to another bot,
// was answered already or expired.
var ErrBotGuestQueryInvalid = errors.New("bot guest query invalid")

// BotGuestQuery is one guest bot called by one message.
type BotGuestQuery struct {
	ID           int64
	BotUserID    int64
	CallerUserID int64
	// Peer is the chat as the caller sees it: the other user of a private
	// chat, or the supergroup.
	Peer Peer
	// MessageID is the calling message: the caller's own box id in a private
	// chat, the channel message id in a supergroup.
	MessageID        int
	ReplyToMessageID int
	Date             int
	ExpiresAt        int
	AnsweredAt       int
}

// Valid checks the stored shape.
func (q BotGuestQuery) Valid() bool {
	return q.ID != 0 && q.BotUserID > 0 && q.CallerUserID > 0 && q.BotUserID != q.CallerUserID &&
		(q.Peer.Type == PeerTypeUser || q.Peer.Type == PeerTypeChannel) && q.Peer.ID > 0 &&
		q.MessageID > 0 && q.ReplyToMessageID >= 0 && q.Date > 0 && q.ExpiresAt > q.Date && q.AnsweredAt >= 0
}

// Open reports whether the query can still be answered at now (unix seconds).
func (q BotGuestQuery) Open(now int) bool {
	return q.AnsweredAt == 0 && now < q.ExpiresAt
}

// BotAPIGuestQuery is the guest_message payload: the calling message as the
// bot sees it, and the message it replies to when there is one. Nothing else
// of the chat is given to the bot.
type BotAPIGuestQuery struct {
	QueryID int64    `json:"query_id"`
	Message Message  `json:"message"`
	ReplyTo *Message `json:"reply_to,omitempty"`
}

// GuestBotCaller returns the user who called the guest bot that posted m, or
// 0 when m is not a guest answer. In a private chat the caller is the owner
// of an outgoing box and the other user of an incoming one; a channel
// message projected for the Bot API carries GuestCallerUserID.
func (m Message) GuestBotCaller() int64 {
	if m.ViaBotID == 0 || m.From.Type != PeerTypeUser || m.From.ID != m.ViaBotID {
		return 0
	}
	if m.GuestCallerUserID != 0 {
		return m.GuestCallerUserID
	}
	if m.Peer.Type != PeerTypeUser {
		return 0
	}
	if m.Out {
		return m.OwnerUserID
	}
	return m.Peer.ID
}

// GuestBotCaller returns the user who called the guest bot that posted m, or
// 0 when m is not a guest answer.
func (m ChannelMessage) GuestBotCaller() int64 {
	if m.ViaBotID == 0 || m.From.Type != PeerTypeUser || m.From.ID != m.ViaBotID ||
		m.SenderUserID == 0 || m.SenderUserID == m.ViaBotID {
		return 0
	}
	return m.SenderUserID
}
