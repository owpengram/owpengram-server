package rpc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// wave5-guest: guest mode for bots (core.telegram.org/api/bots/guest-mode,
// Bot API 10.0). See internal/domain/bot_guest_query.go for the model.
//
// Calling: a user sends a message that mentions a guest bot by @username in
// a private chat or a group the bot is not a member of. Up to three guest
// bots per message are called; each gets one query with the calling message
// and the message it replies to, and nothing else of the chat.
//
// Answering: messages.setBotGuestChatResult / answerGuestQuery posts the
// result into the chat as a reply to the calling message. It is the caller's
// message as far as rights go (membership, bans, send permissions; slow mode
// is not counted) and the bot's message as far as everyone sees it
// (from = bot, guestchat_via_from = caller).

func (r *Router) registerBotGuestChat(d *tlprofile.Dispatcher) {
	registerRPC[*tg.MessagesSetBotGuestChatResultRequest](d, tlprofile.SemanticMethodMessagesSetBotGuestChatResult, func(ctx context.Context, layerRequest *tg.MessagesSetBotGuestChatResultRequest) (any, error) {
		return r.onMessagesSetBotGuestChatResult(ctx, layerRequest)
	})
}

// applyGuestChatViaFrom marks a projected message as a guest bot's answer.
// It is never outgoing: the author is the bot, not the viewer.
func applyGuestChatViaFrom(msg *tg.Message, caller int64) {
	msg.Out = false
	msg.SetGuestchatViaFrom(&tg.PeerUser{UserID: caller})
}

func (r *Router) onMessagesSetBotGuestChatResult(ctx context.Context, req *tg.MessagesSetBotGuestChatResultRequest) (tg.InputBotInlineMessageIDClass, error) {
	botID, err := r.callerBotID(ctx)
	if err != nil {
		return nil, err
	}
	if req.QueryID == 0 {
		return nil, queryIDInvalidErr()
	}
	result, err := r.domainInlineResultFromTG(ctx, botID, req.Result)
	if err != nil {
		return nil, err
	}
	if err := r.prepareTelegramLoginMarkup(ctx, botID, result.ReplyMarkup); err != nil {
		return nil, replyMarkupErr(err)
	}
	id, err := r.answerBotGuestQuery(ctx, botID, req.QueryID, result)
	if err != nil {
		return nil, err
	}
	return tgInputBotInlineMessageID(id), nil
}

// BotAPIAnswerGuestQuery implements Bot API answerGuestQuery. The returned id
// is the posted message's inline_message_id.
func (r *Router) BotAPIAnswerGuestQuery(ctx context.Context, botID, queryID int64, result domain.BotInlineResult) (domain.BotInlineMessageID, error) {
	if queryID == 0 {
		return domain.BotInlineMessageID{}, queryIDInvalidErr()
	}
	if r.deps.Bots == nil || botID == 0 {
		return domain.BotInlineMessageID{}, userBotRequiredErr()
	}
	if _, found, err := r.deps.Bots.BotInfo(ctx, botID); err != nil {
		return domain.BotInlineMessageID{}, internalErr()
	} else if !found {
		return domain.BotInlineMessageID{}, userBotRequiredErr()
	}
	if err := r.prepareTelegramLoginMarkup(ctx, botID, result.ReplyMarkup); err != nil {
		return domain.BotInlineMessageID{}, replyMarkupErr(err)
	}
	return r.answerBotGuestQuery(ctx, botID, queryID, result)
}

// botGuestSent receives the stored message of a guest answer from
// sendOutgoing.
type botGuestSent struct {
	private *domain.Message
	channel *domain.ChannelMessage
}

func (r *Router) answerBotGuestQuery(ctx context.Context, botID, queryID int64, result domain.BotInlineResult) (domain.BotInlineMessageID, error) {
	queries := r.deps.BotGuestQueries
	if queries == nil {
		return domain.BotInlineMessageID{}, queryIDInvalidErr()
	}
	if err := r.checkMessageTextPolicy(ctx, "messages.setBotGuestChatResult", result.Message); err != nil {
		return domain.BotInlineMessageID{}, err
	}
	now := r.clock.Now()
	query, found, err := queries.ClaimBotGuestQuery(ctx, botID, queryID, int(now.Unix()))
	if err != nil {
		return domain.BotInlineMessageID{}, internalErr()
	}
	if !found {
		return domain.BotInlineMessageID{}, queryIDInvalidErr()
	}
	posted := false
	defer func() {
		if !posted {
			if err := queries.ReleaseBotGuestQuery(context.WithoutCancel(ctx), botID, queryID); err != nil {
				r.log.Warn("release bot guest query", zap.Int64("bot_user_id", botID), zap.Int64("query_id", queryID), zap.Error(err))
			}
		}
	}()
	// Guest mode may have been turned off since the query was made.
	profile, found, err := r.deps.Bots.BotInfo(ctx, botID)
	if err != nil {
		return domain.BotInlineMessageID{}, internalErr()
	}
	if !found || !profile.GuestChat {
		return domain.BotInlineMessageID{}, queryIDInvalidErr()
	}
	if err := r.checkSendRateLimit(ctx, query.CallerUserID, 1); err != nil {
		return domain.BotInlineMessageID{}, err
	}
	media := cloneInlineMedia(result.Media)
	if media.IsGame() {
		if err := r.checkGamePeer(ctx, query.CallerUserID, query.Peer); err != nil {
			return domain.BotInlineMessageID{}, err
		}
	}
	if result.MediaAuto {
		if result.Content != nil {
			r.inlines.registerWebDocumentContext(ctx, now, *result.Content, webViewSessionTTL)
		}
		media, err = r.domainInlineExternalContentMedia(ctx, result)
		if err != nil {
			return domain.BotInlineMessageID{}, err
		}
	}
	r.resolveInlineContactMediaForSender(ctx, query.CallerUserID, media)
	sent := &botGuestSent{}
	send := outgoingSend{
		randomID:       randomNonZeroInt64(),
		message:        result.Message,
		entities:       tgMessageEntities(result.Entities),
		media:          media,
		replyToInput:   &tg.InputReplyToMessage{ReplyToMsgID: query.MessageID},
		sendAsReady:    true,
		replyMarkup:    result.ReplyMarkup,
		viaBotID:       botID,
		guestBotID:     botID,
		guestSent:      sent,
		paidStarsReady: true,
	}
	_, _, err = r.sendOutgoing(ctx, query.CallerUserID, query.Peer, send)
	if err != nil && tgerr.Is(err, "REPLY_MESSAGE_ID_INVALID") {
		// The calling message is gone: post the answer without the reply.
		send.randomID = randomNonZeroInt64()
		send.replyToInput = nil
		_, _, err = r.sendOutgoing(ctx, query.CallerUserID, query.Peer, send)
	}
	if err != nil {
		return domain.BotInlineMessageID{}, err
	}
	posted = true
	var id tg.InputBotInlineMessageIDClass
	switch {
	case sent.private != nil:
		id = r.inputInlineMessageIDForPrivateMessage(botID, *sent.private)
	case sent.channel != nil:
		id = r.inputInlineMessageIDForChannelMessage(botID, *sent.channel)
	}
	id64, _ := id.(*tg.InputBotInlineMessageID64)
	inline := domainInlineMessageID(id64)
	if inline == nil {
		return domain.BotInlineMessageID{}, internalErr()
	}
	return *inline, nil
}

// botGuestAfterSend runs after every message sendOutgoing stored. It hands a
// guest answer back to answerBotGuestQuery, and starts guest queries for the
// guest bots an ordinary message mentions.
func (r *Router) botGuestAfterSend(ctx context.Context, callerID int64, peer domain.Peer, p outgoingSend, private *domain.SendPrivateTextResult, channel *domain.SendChannelMessageResult) {
	if p.guestSent != nil {
		if private != nil {
			msg := private.SenderMessage
			p.guestSent.private = &msg
		}
		if channel != nil {
			msg := channel.Message
			p.guestSent.channel = &msg
		}
		return
	}
	if p.viaBotID != 0 || p.guestBotID != 0 || r.deps.BotGuestQueries == nil || !strings.Contains(p.message, "@") {
		return
	}
	usernames := extractMentionUsernames(p.message, domain.MaxChannelMentionRecipients, botGuestBlockedSpans(p.message, p.entities))
	if len(usernames) == 0 {
		return
	}
	var call botGuestCall
	switch {
	case private != nil && !private.Duplicate:
		call = botGuestCall{callerID: callerID, peer: peer, private: &private.SenderMessage}
	case channel != nil && !channel.Duplicate:
		call = botGuestCall{callerID: callerID, peer: peer, channel: &channel.Message, chat: channel.Channel}
	default:
		return
	}
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		r.startBotGuestQueries(jobCtx, call, usernames)
	})
}

// botGuestBlockedSpans: links, code and pre blocks mention nobody.
func botGuestBlockedSpans(message string, entities []tg.MessageEntityClass) []byteSpan {
	out := mentionScanBlockedSpansFromTGEntities(message, entities)
	var bounds []int
	for _, entity := range entities {
		switch entity.(type) {
		case *tg.MessageEntityCode, *tg.MessageEntityPre:
		default:
			continue
		}
		if bounds == nil {
			bounds = utf16ByteBoundaries(message)
		}
		if span, ok := byteSpanFromUTF16Bounds(bounds, entity.GetOffset(), entity.GetLength()); ok {
			out = append(out, span)
		}
	}
	return out
}

type botGuestCall struct {
	callerID int64
	peer     domain.Peer
	private  *domain.Message
	channel  *domain.ChannelMessage
	chat     domain.Channel
}

func (c botGuestCall) messageID() int {
	if c.private != nil {
		return c.private.ID
	}
	return c.channel.ID
}

func (c botGuestCall) replyToID() int {
	var reply *domain.MessageReply
	if c.private != nil {
		reply = c.private.ReplyTo
	} else {
		reply = c.channel.ReplyTo
	}
	if reply == nil || reply.MessageID <= 0 || reply.StoryID != 0 || reply.External != nil ||
		(reply.Peer.ID != 0 && reply.Peer != c.peer) {
		return 0
	}
	return reply.MessageID
}

// botGuestChatAllowed: guest bots work in private chats and groups, not in
// Saved Messages, channels, channel direct messages or groups with content
// protection.
func botGuestChatAllowed(call botGuestCall) bool {
	if call.private != nil {
		return call.peer.Type == domain.PeerTypeUser && call.peer.ID != call.callerID
	}
	ch := call.chat
	return call.peer.Type == domain.PeerTypeChannel && ch.ID == call.peer.ID &&
		ch.Megagroup && !ch.Broadcast && !ch.Monoforum && !ch.NoForwards
}

// startBotGuestQueries resolves the mentioned usernames and calls every guest
// bot among them that is not a member of the chat (at most three).
func (r *Router) startBotGuestQueries(ctx context.Context, call botGuestCall, usernames []string) {
	identity, _ := r.deps.Users.(UserIdentityService)
	if identity == nil || r.deps.Bots == nil || !botGuestChatAllowed(call) {
		return
	}
	if _, isBot, err := r.deps.Bots.BotInfo(ctx, call.callerID); err != nil || isBot {
		return // bots do not call guest bots
	}
	called := make(map[int64]struct{}, domain.MaxGuestBotsPerMessage)
	for _, username := range usernames {
		if len(called) == domain.MaxGuestBotsPerMessage {
			break
		}
		user, found, err := identity.ResolveUsername(ctx, call.callerID, username)
		if err != nil || !found || !user.Bot || user.ID == call.callerID || user.ID == call.peer.ID {
			continue
		}
		if _, dup := called[user.ID]; dup {
			continue
		}
		profile, found, err := r.deps.Bots.BotInfo(ctx, user.ID)
		if err != nil || !found || !profile.GuestChat {
			continue
		}
		if call.channel != nil && r.botGuestIsMember(ctx, call, user.ID) {
			continue // a member bot gets the message the usual way
		}
		called[user.ID] = struct{}{}
		if err := r.callBotGuest(ctx, call, user.ID); err != nil {
			r.log.Warn("call guest bot", zap.Int64("bot_user_id", user.ID), zap.Int64("caller_user_id", call.callerID), zap.Error(err))
		}
	}
}

func (r *Router) botGuestIsMember(ctx context.Context, call botGuestCall, botID int64) bool {
	if r.deps.Channels == nil {
		return true
	}
	member, err := r.deps.Channels.GetParticipant(ctx, call.callerID, call.peer.ID, botID)
	if err != nil {
		return false
	}
	return member.Status == domain.ChannelMemberActive
}

func (r *Router) callBotGuest(ctx context.Context, call botGuestCall, botID int64) error {
	now := int(r.clock.Now().Unix())
	query := domain.BotGuestQuery{
		ID:               randomNonZeroInt64(),
		BotUserID:        botID,
		CallerUserID:     call.callerID,
		Peer:             call.peer,
		MessageID:        call.messageID(),
		ReplyToMessageID: call.replyToID(),
		Date:             now,
		ExpiresAt:        now + domain.BotGuestQueryTTLSeconds,
	}
	if err := r.deps.BotGuestQueries.CreateBotGuestQuery(ctx, query); err != nil {
		return fmt.Errorf("create guest query: %w", err)
	}
	update := &tg.UpdateBotGuestChatQuery{QueryID: query.ID}
	var apiMessage domain.Message
	var apiReply *domain.Message
	var users []tg.UserClass
	var chats []tg.ChatClass
	if call.private != nil {
		msg := botGuestPrivateView(botID, *call.private)
		update.Message = tgMessage(msg)
		apiMessage = msg
		messages := []domain.Message{msg}
		if id := query.ReplyToMessageID; id > 0 && r.deps.Messages != nil {
			if list, err := r.deps.Messages.GetMessages(ctx, call.callerID, []int{id}); err == nil {
				for _, reply := range list.Messages {
					if reply.ID == id && reply.Peer == call.peer {
						reply = botGuestPrivateView(botID, reply)
						if tgReply := tgMessage(reply); tgReply != nil {
							update.SetReferenceMessages([]tg.MessageClass{tgReply})
						}
						apiReply = &reply
						messages = append(messages, reply)
					}
				}
			}
		}
		users = r.usersForMessageUpdates(ctx, botID, messages)
	} else {
		update.Message = tgChannelMessage(botID, *call.channel)
		apiMessage = botAPIMessageFromChannel(botID, *call.channel)
		userIDs := map[int64]struct{}{}
		channelIDs := map[int64]struct{}{}
		collectChannelMessagePeerRefs(*call.channel, call.peer.ID, userIDs, channelIDs)
		if id := query.ReplyToMessageID; id > 0 && r.deps.Channels != nil {
			if history, err := r.deps.Channels.GetMessages(ctx, call.callerID, call.peer.ID, []int{id}); err == nil {
				for _, reply := range history.Messages {
					if reply.ID == id {
						if tgReply := tgChannelMessage(botID, reply); tgReply != nil {
							update.SetReferenceMessages([]tg.MessageClass{tgReply})
						}
						projected := botAPIMessageFromChannel(botID, reply)
						apiReply = &projected
						collectChannelMessagePeerRefs(reply, call.peer.ID, userIDs, channelIDs)
					}
				}
			}
		}
		ids := make([]int64, 0, len(userIDs))
		for id := range userIDs {
			ids = append(ids, id)
		}
		users = r.tgUsersForIDs(ctx, botID, ids)
		chats = []tg.ChatClass{tgChannelChatMin(botID, call.chat)}
	}
	if update.Message == nil {
		return errors.New("calling message does not project")
	}
	r.pushUserMessage(ctx, botID, "push guest chat query", &tg.Updates{
		Updates: []tg.UpdateClass{update},
		Users:   users,
		Chats:   chats,
		Date:    now,
	})
	r.enqueueBotAPIEvent(ctx, botID, domain.BotAPIUpdateGuestMessage, domain.BotAPIEvent{
		Key:         fmt.Sprintf("guest:%d", query.ID),
		Chat:        call.peer,
		ActorUserID: call.callerID,
		Date:        now,
		GuestQuery:  &domain.BotAPIGuestQuery{QueryID: query.ID, Message: apiMessage, ReplyTo: apiReply},
	})
	return nil
}

// botGuestPrivateView is a message of the caller's private chat as the guest
// bot sees it: an incoming message of that chat, kept apart from the bot's
// own chats by being delivered only inside the guest query.
func botGuestPrivateView(botID int64, m domain.Message) domain.Message {
	if caller := m.GuestBotCaller(); caller != 0 {
		m.GuestCallerUserID = caller
	}
	m.OwnerUserID = botID
	m.Out = false
	return m
}

// botAPIAttachGuestMessages puts a guest query's message where the Bot API
// projection and the user loading expect a message.
func botAPIAttachGuestMessages(events []domain.UpdateEvent) []domain.UpdateEvent {
	for i := range events {
		event := &events[i]
		if event.Type != domain.UpdateEventBotAPIEvent || event.BotAPIEventKind != domain.BotAPIUpdateGuestMessage ||
			event.BotAPIEvent == nil || event.BotAPIEvent.GuestQuery == nil {
			continue
		}
		q := event.BotAPIEvent.GuestQuery
		event.Message = q.Message
		if q.ReplyTo != nil {
			reply := *q.ReplyTo
			event.BotAPIReplyTo = &reply
		}
	}
	return events
}

// botGuestQueryEventFresh: a guest_message is not delivered after its query
// expired.
func botGuestQueryEventFresh(item domain.BotAPIUpdate, nowUnix int64) bool {
	return item.Kind != domain.BotAPIUpdateGuestMessage || nowUnix < int64(item.Date)+domain.BotGuestQueryTTLSeconds
}

// setBotGuestChat turns the bot's guest mode on or off (setMySettings).
func (r *Router) setBotGuestChat(ctx context.Context, botID int64, enabled bool) error {
	writer, ok := r.deps.Bots.(interface {
		SetGuestChat(ctx context.Context, botUserID int64, enabled bool) (int, error)
	})
	if !ok {
		return errors.New("METHOD_NOT_FOUND")
	}
	_, err := writer.SetGuestChat(ctx, botID, enabled)
	return err
}
