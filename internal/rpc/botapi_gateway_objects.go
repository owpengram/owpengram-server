package rpc

import (
	"context"

	"telesrv/internal/domain"
)

// botAPIChannelMessageSender is the sender of a channel message as the Bot API
// shows it (Client.cpp, MessageInfo sender_user_id / sender_chat_id): a post
// in a broadcast channel is sent by the channel, a message sent on behalf of
// a chat (send_as) by that chat, anything else by its author.
func botAPIChannelMessageSender(msg domain.ChannelMessage) domain.Peer {
	if msg.Post {
		if msg.From.Type == domain.PeerTypeChannel && msg.From.ID != 0 {
			return msg.From
		}
		if msg.ChannelID != 0 {
			return domain.Peer{Type: domain.PeerTypeChannel, ID: msg.ChannelID}
		}
	}
	if msg.SendAs != nil && msg.SendAs.ID != 0 && msg.SendAs.Type != "" {
		return *msg.SendAs
	}
	if msg.From.Type == "" && msg.SenderUserID != 0 {
		return domain.Peer{Type: domain.PeerTypeUser, ID: msg.SenderUserID}
	}
	return msg.From
}

// botAPIChannelMessageKind picks the update kind of a channel message: posts
// in a broadcast channel are channel_post / edited_channel_post, messages in
// groups are message / edited_message.
func botAPIChannelMessageKind(channel domain.Channel, msg domain.ChannelMessage, edited bool) domain.BotAPIUpdateKind {
	post := msg.Post
	if channel.ID != 0 {
		post = channel.Broadcast && !channel.Megagroup
	}
	switch {
	case post && edited:
		return domain.BotAPIUpdateEditedChannelPost
	case post:
		return domain.BotAPIUpdateChannelPost
	case edited:
		return domain.BotAPIUpdateEditedMessage
	default:
		return domain.BotAPIUpdateMessage
	}
}

// botAPISameChatReplyID is the id of the message msg replies to when that
// message is in the same chat. Replies to another chat (external_reply) or to
// a story have none, as in Client.cpp get_same_chat_reply_to_message_id.
func botAPISameChatReplyID(msg domain.Message) int {
	reply := msg.ReplyTo
	if reply == nil || reply.MessageID <= 0 || reply.StoryID != 0 || reply.External != nil {
		return 0
	}
	if reply.Peer.ID != 0 && reply.Peer != msg.Peer {
		return 0
	}
	return reply.MessageID
}

// botAPIAttachReplies loads the message each message event replies to, so the
// Bot API can send it whole in reply_to_message (Client.cpp JsonMessage stores
// the replied message one level deep and leaves the field out when that
// message is unknown or deleted).
func (r *Router) botAPIAttachReplies(ctx context.Context, botID int64, events []domain.UpdateEvent) {
	if r == nil || botID == 0 || len(events) == 0 {
		return
	}
	var privateIDs []int
	privateSeen := make(map[int]struct{})
	channelIDs := make(map[int64][]int)
	channelSeen := make(map[int64]map[int]struct{})
	for i := range events {
		if !botAPIEventCarriesMessage(events[i]) {
			continue
		}
		msg := events[i].Message
		id := botAPISameChatReplyID(msg)
		if id == 0 || msg.Peer.ID <= 0 {
			continue
		}
		switch msg.Peer.Type {
		case domain.PeerTypeUser:
			if _, ok := privateSeen[id]; !ok {
				privateSeen[id] = struct{}{}
				privateIDs = append(privateIDs, id)
			}
		case domain.PeerTypeChannel:
			seen := channelSeen[msg.Peer.ID]
			if seen == nil {
				seen = make(map[int]struct{})
				channelSeen[msg.Peer.ID] = seen
			}
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				channelIDs[msg.Peer.ID] = append(channelIDs[msg.Peer.ID], id)
			}
		}
	}
	if len(privateIDs) == 0 && len(channelIDs) == 0 {
		return
	}
	privateMessages := r.botAPIQueuedPrivateMessages(ctx, botID, privateIDs)
	channelMessages := r.botAPIQueuedChannelMessages(ctx, botID, channelIDs)
	for i := range events {
		if !botAPIEventCarriesMessage(events[i]) {
			continue
		}
		msg := events[i].Message
		id := botAPISameChatReplyID(msg)
		if id == 0 {
			continue
		}
		switch msg.Peer.Type {
		case domain.PeerTypeUser:
			if reply, ok := privateMessages[id]; ok && reply.Peer == msg.Peer {
				events[i].BotAPIReplyTo = &reply
			}
		case domain.PeerTypeChannel:
			if reply, ok := channelMessages[msg.Peer.ID][id]; ok {
				projected := botAPIMessageFromChannel(botID, reply)
				events[i].BotAPIReplyTo = &projected
			}
		}
	}
}

func botAPIEventCarriesMessage(event domain.UpdateEvent) bool {
	if event.EphemeralMessage != nil || event.Message.ID <= 0 {
		return false
	}
	switch event.Type {
	case domain.UpdateEventNewMessage, domain.UpdateEventEditMessage, domain.UpdateEventBotCallbackQuery:
		return true
	default:
		return false
	}
}

// BotAPIMessageContext returns what the Bot API needs to project a message
// the bot has just sent or edited: the users and chats it refers to, with
// title, type and names, and the message it replies to.
func (r *Router) BotAPIMessageContext(ctx context.Context, botID int64, msg domain.Message) (domain.UpdateEvent, error) {
	events := []domain.UpdateEvent{{UserID: botID, Type: domain.UpdateEventNewMessage, Peer: msg.Peer, Message: msg}}
	if r == nil || botID == 0 {
		return events[0], nil
	}
	r.botAPIAttachReplies(ctx, botID, events)
	events = r.enrichUpdateEvents(ctx, botID, events)
	if len(events) == 0 {
		return domain.UpdateEvent{}, nil
	}
	return events[0], nil
}
