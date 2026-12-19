package domain

// wave5-joinq: join request queries (Bot API 10.1, MTProto Layer 226+).
//
// A chat may name a guard bot (channels.toggleJoinRequest guard_bot). When a
// user asks to join such a chat, the guard bot gets the join request with a
// query id (updateBotChatInviteRequester.query_id, Bot API
// chat_join_request.query_id) and must answer within
// JoinRequestQueryAnswerSeconds: approve, decline, queue (leave it to the
// other administrators), or show the user a mini app first
// (sendChatJoinRequestWebApp / joinChatBotResultWebView). After a mini app
// the bot answers approve, decline or queue when the user is done.

// JoinRequestQueryAnswerSeconds is how long the guard bot has to answer a
// fresh query ("within 10 seconds", Bot API ChatJoinRequest.query_id). The
// applicant's join call waits that long for the first answer.
const JoinRequestQueryAnswerSeconds = 10

// JoinRequestQueryState is where a query is in its life.
type JoinRequestQueryState string

const (
	// JoinRequestQueryPending: sent to the guard bot, no answer yet.
	JoinRequestQueryPending JoinRequestQueryState = "pending"
	// JoinRequestQueryWebApp: the bot showed a mini app; it answers later.
	JoinRequestQueryWebApp JoinRequestQueryState = "web_app"
	// JoinRequestQueryApproved: the user was let in.
	JoinRequestQueryApproved JoinRequestQueryState = "approved"
	// JoinRequestQueryDeclined: the request was dismissed.
	JoinRequestQueryDeclined JoinRequestQueryState = "declined"
	// JoinRequestQueryQueued: left to the administrators; the request stays
	// in the chat's pending list.
	JoinRequestQueryQueued JoinRequestQueryState = "queued"
	// JoinRequestQueryExpired: the bot did not answer in time; the request
	// was queued for the administrators.
	JoinRequestQueryExpired JoinRequestQueryState = "expired"
)

// Open reports whether the guard bot may still answer the query.
func (s JoinRequestQueryState) Open() bool {
	return s == JoinRequestQueryPending || s == JoinRequestQueryWebApp
}

// Valid reports whether s is a known state.
func (s JoinRequestQueryState) Valid() bool {
	switch s {
	case JoinRequestQueryPending, JoinRequestQueryWebApp, JoinRequestQueryApproved,
		JoinRequestQueryDeclined, JoinRequestQueryQueued, JoinRequestQueryExpired:
		return true
	}
	return false
}

// JoinRequestQuery is one join request handed to a guard bot.
type JoinRequestQuery struct {
	ID        int64
	ChannelID int64
	UserID    int64
	BotUserID int64
	// InviteHash is the invite link the request came through ("" for a
	// public chat joined by username).
	InviteHash string
	State      JoinRequestQueryState
	// WebAppURL is the mini app the bot asked to show (web_app state).
	WebAppURL string
	Date      int
	// AnswerDeadline is when a pending query expires (unix time).
	AnswerDeadline int
	UpdatedAt      int
}

// JoinRequestQueryResult is the guard bot's answer.
type JoinRequestQueryResult string

const (
	JoinRequestQueryResultApprove JoinRequestQueryResult = "approve"
	JoinRequestQueryResultDecline JoinRequestQueryResult = "decline"
	JoinRequestQueryResultQueue   JoinRequestQueryResult = "queue"
)

// State is the query state the answer leads to.
func (r JoinRequestQueryResult) State() (JoinRequestQueryState, bool) {
	switch r {
	case JoinRequestQueryResultApprove:
		return JoinRequestQueryApproved, true
	case JoinRequestQueryResultDecline:
		return JoinRequestQueryDeclined, true
	case JoinRequestQueryResultQueue:
		return JoinRequestQueryQueued, true
	}
	return "", false
}
