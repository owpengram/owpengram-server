package rpc

import (
	"context"
	"errors"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave4-content: channel direct messages chats in the Bot API. A bot that
// administers a channel with can_manage_direct_messages gets the messages of
// the channel's direct messages chat and its suggested post service
// messages, and sends into one of its topics with direct_messages_topic_id
// (optionally as a suggested post).

// botAPIDeliverDirectMessages sends a bot's message into a direct messages
// chat. handled is false when the destination is an ordinary channel and the
// bot asked for nothing direct-messages specific.
func (r *Router) botAPIDeliverDirectMessages(ctx context.Context, botID int64, peer domain.Peer, out botAPIOutgoing, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, bool, error) {
	if peer.Type != domain.PeerTypeChannel || r.deps.Channels == nil {
		if opts.SuggestedPost != nil {
			return domain.Message{}, true, errors.New("SUGGESTED_POST_PEER_INVALID")
		}
		return domain.Message{}, false, nil
	}
	// Only a send that names a topic or a suggested post is routed here, so
	// ordinary channel sends pay no extra lookup.
	if opts.DirectMessagesTopicID == 0 && opts.SuggestedPost == nil {
		return domain.Message{}, false, nil
	}
	mono, isAdmin, err := r.deps.Channels.ResolveMonoforumSend(ctx, botID, peer.ID)
	if err != nil {
		if errors.Is(err, domain.ErrChannelInvalid) {
			// Not a direct messages chat: the topic is ignored there, a
			// suggested post is refused.
			if opts.SuggestedPost != nil {
				return domain.Message{}, true, errors.New("SUGGESTED_POST_PEER_INVALID")
			}
			return domain.Message{}, false, nil
		}
		return domain.Message{}, true, errors.New("CHAT_ID_INVALID")
	}
	if !isAdmin {
		return domain.Message{}, true, errors.New("CHAT_WRITE_FORBIDDEN")
	}
	if opts.DirectMessagesTopicID <= 0 {
		return domain.Message{}, true, errors.New("DIRECT_MESSAGES_TOPIC_ID_INVALID")
	}
	if replyMarkup != nil {
		// Direct messages chat messages carry no keyboard here.
		return domain.Message{}, true, errors.New("REPLY_MARKUP_INVALID")
	}
	if out.rich != nil || out.groupedID != 0 {
		return domain.Message{}, true, errors.New("MEDIA_INVALID")
	}
	savedPeer := domain.Peer{Type: domain.PeerTypeUser, ID: opts.DirectMessagesTopicID}
	if r.deps.Users != nil {
		if user, found, err := r.deps.Users.ByID(ctx, botID, savedPeer.ID); err != nil || !found || user.Bot {
			return domain.Message{}, true, errors.New("DIRECT_MESSAGES_TOPIC_ID_INVALID")
		}
	}
	now := int(r.clock.Now().Unix())
	if post := opts.SuggestedPost; post != nil && post.ScheduleDate != 0 &&
		(post.ScheduleDate < now+domain.SuggestedPostMinSendDelay || post.ScheduleDate > now+domain.SuggestedPostMaxSendDelay) {
		return domain.Message{}, true, errors.New("SCHEDULE_DATE_INVALID")
	}
	var reply *domain.MessageReply
	if opts.Reply.MessageID > 0 {
		if opts.Reply.ChatID != 0 && opts.Reply.ChatID != -botAPIChannelChatIDBase-peer.ID {
			return domain.Message{}, true, errors.New("REPLY_MESSAGE_ID_INVALID")
		}
		reply, err = r.monoforumMessageReplyFromInput(ctx, botID, peer, &tg.InputReplyToMessage{ReplyToMsgID: opts.Reply.MessageID})
		if err != nil {
			if !opts.Reply.AllowSendingWithoutReply {
				return domain.Message{}, true, botAPIMsgsRPCErr(err)
			}
			reply = nil
		}
	}
	res, err := r.deps.Channels.SendMonoforumMessage(ctx, domain.SendMonoforumMessageRequest{
		MonoforumID: mono.ID, SenderUserID: botID, SavedPeer: savedPeer, RandomID: randomNonZeroInt64(),
		Message: out.text, Entities: append([]domain.MessageEntity(nil), out.entities...), Media: out.media,
		ReplyTo: reply, Forward: out.forward, Silent: opts.Silent, NoForwards: opts.NoForwards,
		SuggestedPost: opts.SuggestedPost, Date: now,
	})
	if err != nil {
		return domain.Message{}, true, botAPIMsgsRPCErr(messageSendErr(err))
	}
	if !res.Duplicate {
		r.enqueueMonoforumMessageFanout(ctx, botID, mono, savedPeer, res)
	}
	return botAPIMessageFromChannel(botID, res.Message), true, nil
}

// enqueueBotAPIDirectMessages queues a direct messages chat message for the
// bots among its recipients: the channel's administrators that may manage
// direct messages.
func (r *Router) enqueueBotAPIDirectMessages(ctx context.Context, mono domain.Channel, msg domain.ChannelMessage, pts int, recipients []int64, edited bool) {
	if r == nil || r.deps.BotAPIUpdates == nil || msg.ID <= 0 || msg.ChannelID == 0 || len(recipients) == 0 {
		return
	}
	date := msg.Date
	if edited && msg.EditDate > 0 {
		date = msg.EditDate
	}
	kind := domain.BotAPIUpdateMessage
	if edited {
		kind = domain.BotAPIUpdateEditedMessage
	}
	for _, botID := range recipients {
		if botID == 0 || botID == msg.SenderUserID {
			continue
		}
		if isBot, err := r.botAPIKnownBot(ctx, botID); err != nil || !isBot {
			continue
		}
		if _, created, err := r.deps.BotAPIUpdates.EnqueueBotAPIUpdate(ctx, domain.EnqueueBotAPIUpdateRequest{
			BotUserID: botID,
			Kind:      kind,
			Peer:      domain.Peer{Type: domain.PeerTypeChannel, ID: msg.ChannelID},
			MessageID: msg.ID,
			SourcePts: pts,
			Date:      date,
		}); err == nil && created {
			r.notifyBotAPIUpdate(botID)
		}
	}
}

// enqueueBotAPISuggestedPostDecision gives the bots of a direct messages chat
// the edited suggestion and the decision's service message.
func (r *Router) enqueueBotAPISuggestedPostDecision(ctx context.Context, result domain.ToggleSuggestedPostApprovalResult) {
	if result.OriginalMessage.ID != 0 && result.OriginalEvent.Pts != 0 {
		r.enqueueBotAPIDirectMessages(ctx, result.Monoforum, result.OriginalMessage, result.OriginalEvent.Pts, result.Recipients, true)
	}
	if result.ServiceMessage.ID != 0 && result.ServiceEvent.Pts != 0 {
		r.enqueueBotAPIDirectMessages(ctx, result.Monoforum, result.ServiceMessage, result.ServiceEvent.Pts, result.Recipients, false)
	}
}
