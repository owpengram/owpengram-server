package rpc

import (
	"context"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// botAPIQueuedEventValid checks a stored non-message update before it is
// delivered. An inline query is worthless once the user's client stopped
// waiting for it, so a stale one is skipped like a stale callback query.
func botAPIQueuedEventValid(item domain.BotAPIUpdate, now time.Time) bool {
	if item.Event == nil || item.Peer != (domain.Peer{}) || item.MessageID != 0 || item.Date <= 0 ||
		!item.Event.Validate(item.Kind) {
		return false
	}
	if item.Kind == domain.BotAPIUpdateInlineQuery &&
		!now.Before(time.Unix(int64(item.Date), 0).Add(botInlineQueryTTL)) {
		return false
	}
	// wave4-content: a widget query nobody waits for any more is skipped too.
	if (item.Kind == domain.BotAPIUpdateWidgetQuery || item.Kind == domain.BotAPIUpdateSharedWidgetQuery) &&
		!now.Before(time.Unix(int64(item.Date), 0).Add(widgetQueryTimeout)) {
		return false
	}
	return botGuestQueryEventFresh(item, now.Unix()) // wave5-guest
}

func botAPIQueuedEventUpdate(botID int64, item domain.BotAPIUpdate) domain.UpdateEvent {
	return domain.UpdateEvent{
		UserID:          botID,
		Type:            domain.UpdateEventBotAPIEvent,
		BotAPIUpdateID:  item.ID,
		Date:            item.Date,
		BotAPIEvent:     item.Event.Clone(),
		BotAPIEventKind: item.Kind,
	}
}

// enqueueBotAPIEvent queues one non-message update for a bot. Only real bots
// get a queue; the store applies the bot's allowed_updates (and Telegram's
// default set, which leaves out the opt-in kinds).
func (r *Router) enqueueBotAPIEvent(ctx context.Context, botID int64, kind domain.BotAPIUpdateKind, event domain.BotAPIEvent) bool {
	if r == nil || r.deps.BotAPIUpdates == nil || botID == 0 {
		return false
	}
	if event.Date <= 0 {
		event.Date = int(r.clock.Now().Unix())
	}
	if !event.Validate(kind) {
		return false
	}
	isBot, err := r.botAPIKnownBot(ctx, botID)
	if err != nil || !isBot {
		return false
	}
	_, created, err := r.deps.BotAPIUpdates.EnqueueBotAPIUpdate(ctx, domain.EnqueueBotAPIUpdateRequest{
		BotUserID: botID,
		Kind:      kind,
		Date:      event.Date,
		Event:     &event,
	})
	if err != nil {
		r.log.Debug("enqueue bot api event", zap.Int64("bot_user_id", botID), zap.String("kind", string(kind)), zap.Error(err))
		return false
	}
	if created {
		r.notifyBotAPIUpdate(botID)
	}
	return created
}

// enqueueBotAPIEventAsync runs enqueueBotAPIEvent on the Bot API enqueue
// dispatcher so the user's RPC does not wait for the bot's queue write.
func (r *Router) enqueueBotAPIEventAsync(ctx context.Context, botID int64, kind domain.BotAPIUpdateKind, event domain.BotAPIEvent) {
	if r == nil || r.deps.BotAPIUpdates == nil || botID == 0 {
		return
	}
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		r.enqueueBotAPIEvent(jobCtx, botID, kind, event)
	})
}

// botAPIChannelActionProjectable reports whether a channel service message
// reaches bots: the actions with a Bot API Message field (new_chat_members,
// left_chat_member, new_chat_title, new_chat_photo, delete_chat_photo,
// *_chat_created, forum_topic_*, video_chat_*, boost_added, checklist_tasks_*,
// direct_message_price_changed). Owner-local and admin-log-only actions do not.
func botAPIChannelActionProjectable(msg domain.Message, action domain.ChannelMessageAction) bool {
	switch action.Type {
	case domain.ChannelActionCreate, domain.ChannelActionEditTitle, domain.ChannelActionChatDeletePhoto,
		domain.ChannelActionTopicCreate, domain.ChannelActionTopicEdit, domain.ChannelActionGroupCall,
		domain.ChannelActionGroupCallScheduled, domain.ChannelActionInviteToGroupCall,
		domain.ChannelActionBoostApply, domain.ChannelActionPaidMessagesPrice,
		domain.ChannelActionTodoCompletions, domain.ChannelActionTodoAppendTasks,
		domain.ChannelActionSetMessagesTTL, // wave3-small
		domain.ChannelActionSuggestedPostApproval, domain.ChannelActionSuggestedPostSuccess, // wave4-content
		domain.ChannelActionSuggestedPostRefund: // wave4-content
		return true
	case domain.ChannelActionPinMessage: // wave3-small: pinned_message
		return msg.ReplyTo != nil && msg.ReplyTo.MessageID > 0
	case domain.ChannelActionChatAddUser, domain.ChannelActionChatJoined, domain.ChannelActionChatJoinedByLink:
		return len(action.UserIDs) > 0 || (msg.From.Type == domain.PeerTypeUser && msg.From.ID != 0)
	case domain.ChannelActionChatDelete:
		return len(action.UserIDs) > 0 && action.UserIDs[0] != 0
	case domain.ChannelActionChatEditPhoto:
		return action.Photo != nil
	default:
		return false
	}
}
