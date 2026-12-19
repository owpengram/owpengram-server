package domain

import (
	"encoding/json"
	"strings"
)

// Bot API update kinds that are not chat messages. They carry a self-contained
// BotAPIEvent payload instead of a reference to a stored message, so the queue
// row keeps no peer and no message id (like pre_checkout_query).
const (
	BotAPIUpdateMyChatMember         BotAPIUpdateKind = "my_chat_member"
	BotAPIUpdateChatMember           BotAPIUpdateKind = "chat_member"
	BotAPIUpdateChatJoinRequest      BotAPIUpdateKind = "chat_join_request"
	BotAPIUpdatePoll                 BotAPIUpdateKind = "poll"
	BotAPIUpdatePollAnswer           BotAPIUpdateKind = "poll_answer"
	BotAPIUpdateMessageReaction      BotAPIUpdateKind = "message_reaction"
	BotAPIUpdateMessageReactionCount BotAPIUpdateKind = "message_reaction_count"
	BotAPIUpdateShippingQuery        BotAPIUpdateKind = "shipping_query"
	BotAPIUpdateInlineQuery          BotAPIUpdateKind = "inline_query"
	BotAPIUpdateChosenInlineResult   BotAPIUpdateKind = "chosen_inline_result"
)

// UpdateEventBotAPIEvent is the queue projection of a BotAPIEvent. Like the
// callback and pre-checkout events it exists only on the Bot API update_id
// queue and never touches account pts.
const UpdateEventBotAPIEvent UpdateEventType = "bot_api_event"

// IsEventKind reports whether the kind is carried by a BotAPIEvent payload.
func (k BotAPIUpdateKind) IsEventKind() bool {
	switch k {
	case BotAPIUpdateMyChatMember, BotAPIUpdateChatMember, BotAPIUpdateChatJoinRequest,
		BotAPIUpdatePoll, BotAPIUpdatePollAnswer, BotAPIUpdateMessageReaction,
		BotAPIUpdateMessageReactionCount, BotAPIUpdateShippingQuery,
		BotAPIUpdateInlineQuery, BotAPIUpdateChosenInlineResult,
		BotAPIUpdatePurchasedPaidMedia,                         // wave3-paidmedia
		BotAPIUpdateWidgetQuery, BotAPIUpdateSharedWidgetQuery, // wave4-content
		BotAPIUpdateBusinessConnection, BotAPIUpdateBusinessMessage, // wave4-business
		BotAPIUpdateEditedBusinessMessage, BotAPIUpdateDeletedBusinessMessages, // wave4-business
		BotAPIUpdateGuestMessage, // wave5-guest
		BotAPIUpdateManagedBot:   // wave5-managed
		return true
	default:
		return false
	}
}

// BotAPIUpdateKindOptIn reports whether Telegram leaves the kind out of the
// default update set: a bot gets chat_member, message_reaction and
// message_reaction_count only when it names them in allowed_updates.
func BotAPIUpdateKindOptIn(k BotAPIUpdateKind) bool {
	switch k {
	case BotAPIUpdateChatMember, BotAPIUpdateMessageReaction, BotAPIUpdateMessageReactionCount:
		return true
	default:
		return false
	}
}

// BotAPIUpdateAllowed applies a bot's allowed_updates to a kind. A nil or
// empty list is Telegram's default: every kind except the opt-in ones.
func BotAPIUpdateAllowed(allowed []BotAPIUpdateKind, kind BotAPIUpdateKind) bool {
	if len(allowed) == 0 {
		return !BotAPIUpdateKindOptIn(kind)
	}
	for _, item := range allowed {
		if item == kind {
			return true
		}
	}
	return false
}

// BotAPIEvent is the stored payload of a non-message update. Key makes a
// replay of the same event collapse into one queue row; it is unique per bot
// and kind. Exactly one of the typed fields is set, matching the kind.
//
// The payload is a snapshot: names and titles are re-read when the update is
// delivered, but the state change itself (old/new member status, the answer,
// the reaction) is fixed at the moment it happened, as in Telegram.
type BotAPIEvent struct {
	Key string `json:"key"`
	// Chat is the chat the event happened in: a user for private chats, a
	// channel for groups and channels. Zero for inline queries, poll and
	// poll_answer, which are not tied to a chat.
	Chat Peer `json:"chat"`
	// ActorUserID is the Bot API "from"/"user": who caused the event.
	ActorUserID int64 `json:"actor_user_id,omitempty"`
	// ActorChat is set instead of ActorUserID when a chat acted (an anonymous
	// reaction from a channel).
	ActorChat Peer `json:"actor_chat"`
	Date      int  `json:"date"`

	ChatMember  *BotAPIChatMemberUpdate `json:"chat_member,omitempty"`
	JoinRequest *BotAPIChatJoinRequest  `json:"join_request,omitempty"`
	Poll        *MessagePoll            `json:"poll,omitempty"`
	PollAnswer  *BotAPIPollAnswer       `json:"poll_answer,omitempty"`
	// PollState keeps the poll's results, which MessagePoll does not
	// serialise.
	PollState     *BotAPIPollState            `json:"poll_state,omitempty"`
	Reaction      *BotAPIMessageReaction      `json:"reaction,omitempty"`
	ReactionCount *BotAPIMessageReactionCount `json:"reaction_count,omitempty"`
	InlineQuery   *BotAPIInlineQuery          `json:"inline_query,omitempty"`
	ChosenInline  *BotAPIChosenInlineResult   `json:"chosen_inline,omitempty"`
	// PaidMediaPurchased is purchased_paid_media. // wave3-paidmedia
	PaidMediaPurchased *BotAPIPaidMediaPurchased `json:"paid_media_purchased,omitempty"`
	// WidgetQuery is widget_query / shared_widget_query. // wave4-content
	WidgetQuery *BotAPIWidgetQuery `json:"widget_query,omitempty"`
	// Business is the payload of the business update kinds. // wave4-business
	Business *BotAPIBusinessEvent `json:"business,omitempty"`
	// GuestQuery is guest_message. // wave5-guest
	GuestQuery *BotAPIGuestQuery `json:"guest_query,omitempty"`
	// ManagedBot is managed_bot. // wave5-managed
	ManagedBot *BotAPIManagedBotUpdated `json:"managed_bot,omitempty"`
}

// BotAPIChatMemberStatus and its values live in botapi_chat.go.

// BotAPIChatMemberState is one side of a ChatMemberUpdated.
type BotAPIChatMemberState struct {
	UserID       int64                  `json:"user_id"`
	Status       BotAPIChatMemberStatus `json:"status"`
	Rank         string                 `json:"rank,omitempty"`
	AdminRights  ChannelAdminRights     `json:"admin_rights"`
	BannedRights ChannelBannedRights    `json:"banned_rights"`
	// IsMember is ChatMemberRestricted.is_member.
	IsMember  bool `json:"is_member,omitempty"`
	UntilDate int  `json:"until_date,omitempty"`
	// CanBeEdited is ChatMemberAdministrator.can_be_edited, seen by the bot.
	CanBeEdited bool `json:"can_be_edited,omitempty"`
}

// BotAPIChatMemberUpdate is ChatMemberUpdated (my_chat_member, chat_member).
type BotAPIChatMemberUpdate struct {
	Old             BotAPIChatMemberState `json:"old"`
	New             BotAPIChatMemberState `json:"new"`
	ViaJoinRequest  bool                  `json:"via_join_request,omitempty"`
	InviteLinkTitle string                `json:"invite_link_title,omitempty"`
}

// BotAPIChatJoinRequest is ChatJoinRequest.
type BotAPIChatJoinRequest struct {
	UserID int64  `json:"user_id"`
	Bio    string `json:"bio,omitempty"`
	// InviteLink is the link the request came through, when the bot may see it.
	InviteLink        string `json:"invite_link,omitempty"`
	InviteLinkTitle   string `json:"invite_link_title,omitempty"`
	InviteLinkCreator int64  `json:"invite_link_creator,omitempty"`
	// QueryID is the join request query of the chat's guard bot (query_id;
	// only the guard bot gets it). wave5-joinq
	QueryID int64 `json:"query_id,omitempty"`
}

// BotAPIPollAnswer is PollAnswer: OptionIDs is empty when the vote was retracted.
type BotAPIPollAnswer struct {
	PollID    int64 `json:"poll_id"`
	OptionIDs []int `json:"option_ids"`
	// OptionPersistentIDs are the stable ids of the chosen options.
	OptionPersistentIDs []string `json:"option_persistent_ids,omitempty"`
}

// BotAPIPollState is the result part of a Poll update.
type BotAPIPollState struct {
	TotalVoters      int             `json:"total_voters"`
	VoterCounts      []int           `json:"voter_counts,omitempty"` // in Answers order
	Correct          []int           `json:"correct,omitempty"`      // option indexes
	Solution         string          `json:"solution,omitempty"`
	SolutionEntities []MessageEntity `json:"solution_entities,omitempty"`
}

// NewBotAPIPollState snapshots poll.Results for a Poll update.
func NewBotAPIPollState(poll *MessagePoll) *BotAPIPollState {
	if poll == nil || poll.Results == nil {
		return nil
	}
	byOption := make(map[string]MessagePollAnswerVoters, len(poll.Results.Voters))
	for _, item := range poll.Results.Voters {
		byOption[string(item.Option)] = item
	}
	out := &BotAPIPollState{
		TotalVoters: poll.Results.TotalVoters, VoterCounts: make([]int, len(poll.Answers)),
		Solution: poll.Results.Solution, SolutionEntities: poll.Results.SolutionEntities,
	}
	for i, answer := range poll.Answers {
		item := byOption[string(answer.Option)]
		out.VoterCounts[i] = item.Voters
		if item.Correct {
			out.Correct = append(out.Correct, i)
		}
	}
	return out
}

// Apply puts the snapshot back as poll.Results.
func (s *BotAPIPollState) Apply(poll *MessagePoll) {
	if s == nil || poll == nil {
		return
	}
	results := &MessagePollResults{TotalVoters: s.TotalVoters, Solution: s.Solution, SolutionEntities: s.SolutionEntities}
	for i, answer := range poll.Answers {
		item := MessagePollAnswerVoters{Option: answer.Option}
		if i < len(s.VoterCounts) {
			item.Voters = s.VoterCounts[i]
		}
		for _, c := range s.Correct {
			if c == i {
				item.Correct = true
			}
		}
		results.Voters = append(results.Voters, item)
	}
	poll.Results = results
}

// BotAPIReactionType is a ReactionType: an emoji, a custom emoji or "paid".
type BotAPIReactionType struct {
	Emoji         string `json:"emoji,omitempty"`
	CustomEmojiID int64  `json:"custom_emoji_id,omitempty"`
	Paid          bool   `json:"paid,omitempty"`
}

// BotAPIMessageReaction is MessageReactionUpdated.
type BotAPIMessageReaction struct {
	MessageID int                  `json:"message_id"`
	Old       []BotAPIReactionType `json:"old"`
	New       []BotAPIReactionType `json:"new"`
}

// BotAPIReactionCount is ReactionCount.
type BotAPIReactionCount struct {
	Type  BotAPIReactionType `json:"type"`
	Count int                `json:"count"`
}

// BotAPIMessageReactionCount is MessageReactionCountUpdated.
type BotAPIMessageReactionCount struct {
	MessageID int                   `json:"message_id"`
	Reactions []BotAPIReactionCount `json:"reactions"`
}

// BotAPIInlineQuery is InlineQuery. ChatType is the Bot API chat_type.
type BotAPIInlineQuery struct {
	QueryID  int64            `json:"query_id"`
	Query    string           `json:"query"`
	Offset   string           `json:"offset"`
	ChatType string           `json:"chat_type,omitempty"`
	Location *MessageGeoPoint `json:"location,omitempty"`
}

// BotAPIChosenInlineResult is ChosenInlineResult.
type BotAPIChosenInlineResult struct {
	ResultID        string              `json:"result_id"`
	Query           string              `json:"query"`
	Location        *MessageGeoPoint    `json:"location,omitempty"`
	InlineMessageID *BotInlineMessageID `json:"inline_message_id,omitempty"`
}

// Validate checks that the payload matches kind and is complete.
func (e *BotAPIEvent) Validate(kind BotAPIUpdateKind) bool {
	if e == nil || strings.TrimSpace(e.Key) == "" || len(e.Key) > 256 || e.Date <= 0 {
		return false
	}
	set := 0
	for _, present := range []bool{
		e.ChatMember != nil, e.JoinRequest != nil, e.Poll != nil, e.PollAnswer != nil,
		e.Reaction != nil, e.ReactionCount != nil, e.InlineQuery != nil, e.ChosenInline != nil,
		e.PaidMediaPurchased != nil, // wave3-paidmedia
		e.WidgetQuery != nil,        // wave4-content
		e.Business != nil,           // wave4-business
		e.GuestQuery != nil,         // wave5-guest
		e.ManagedBot != nil,         // wave5-managed
	} {
		if present {
			set++
		}
	}
	if set != 1 {
		return false
	}
	if kind.IsBusinessKind() { // wave4-business
		return ValidateBusinessEvent(kind, e)
	}
	chatOK := (e.Chat.Type == PeerTypeUser || e.Chat.Type == PeerTypeChannel) && e.Chat.ID > 0
	switch kind {
	case BotAPIUpdateMyChatMember, BotAPIUpdateChatMember:
		return e.ChatMember != nil && chatOK && e.ActorUserID > 0 && e.ChatMember.New.UserID > 0 &&
			e.ChatMember.Old.UserID == e.ChatMember.New.UserID
	case BotAPIUpdateChatJoinRequest:
		return e.JoinRequest != nil && e.Chat.Type == PeerTypeChannel && e.Chat.ID > 0 && e.JoinRequest.UserID > 0
	case BotAPIUpdatePoll:
		return e.Poll != nil && e.Poll.ID != 0
	case BotAPIUpdatePollAnswer:
		return e.PollAnswer != nil && e.PollAnswer.PollID != 0 && (e.ActorUserID > 0 || e.ActorChat.ID > 0)
	case BotAPIUpdateMessageReaction:
		return e.Reaction != nil && chatOK && e.Reaction.MessageID > 0 && (e.ActorUserID > 0 || e.ActorChat.ID > 0)
	case BotAPIUpdateMessageReactionCount:
		return e.ReactionCount != nil && chatOK && e.ReactionCount.MessageID > 0
	case BotAPIUpdateInlineQuery:
		return e.InlineQuery != nil && e.InlineQuery.QueryID != 0 && e.ActorUserID > 0
	case BotAPIUpdateChosenInlineResult:
		return e.ChosenInline != nil && e.ChosenInline.ResultID != "" && e.ActorUserID > 0
	case BotAPIUpdatePurchasedPaidMedia: // wave3-paidmedia
		return e.PaidMediaPurchased != nil && e.ActorUserID > 0 && e.PaidMediaPurchased.Payload != ""
	case BotAPIUpdateManagedBot: // wave5-managed
		return e.ManagedBot != nil && e.ActorUserID > 0 && e.ManagedBot.BotUserID > 0
	case BotAPIUpdateWidgetQuery: // wave4-content
		q := e.WidgetQuery
		return q != nil && q.QueryID != 0 && e.ActorUserID > 0 && q.Type != "" &&
			((chatOK && q.MessageID > 0) || q.InlineMessageID != nil)
	case BotAPIUpdateSharedWidgetQuery: // wave4-content
		q := e.WidgetQuery
		return q != nil && q.QueryID != 0 && e.ActorUserID > 0 && q.Type != "" && q.WidgetID > 0 && e.Chat.ID == 0
	case BotAPIUpdateGuestMessage: // wave5-guest
		q := e.GuestQuery
		return q != nil && q.QueryID != 0 && e.ActorUserID > 0 && chatOK && q.Message.ID > 0 && q.Message.Peer == e.Chat
	default:
		return false
	}
}

// PeerRefs lists the users and chats the projection needs names for.
func (e *BotAPIEvent) PeerRefs() (users []int64, peers []Peer) {
	if e == nil {
		return nil, nil
	}
	if e.Chat.ID != 0 {
		peers = append(peers, e.Chat)
	}
	if e.ActorChat.ID != 0 {
		peers = append(peers, e.ActorChat)
	}
	if e.ActorUserID != 0 {
		users = append(users, e.ActorUserID)
	}
	if m := e.ChatMember; m != nil {
		users = append(users, m.New.UserID)
	}
	if m := e.ManagedBot; m != nil { // wave5-managed
		users = append(users, m.BotUserID)
	}
	if b := e.Business; b != nil { // wave4-business
		users = append(users, b.OwnerUserID, b.BotUserID)
	}
	if r := e.JoinRequest; r != nil {
		users = append(users, r.UserID)
		if r.InviteLinkCreator != 0 {
			users = append(users, r.InviteLinkCreator)
		}
	}
	return users, peers
}

// Clone returns a deep copy (the payload is plain JSON data).
func (e *BotAPIEvent) Clone() *BotAPIEvent {
	if e == nil {
		return nil
	}
	data, err := json.Marshal(e)
	if err != nil {
		return nil
	}
	var out BotAPIEvent
	if json.Unmarshal(data, &out) != nil {
		return nil
	}
	return &out
}
