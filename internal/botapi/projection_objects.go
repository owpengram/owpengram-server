package botapi

import (
	"strconv"

	"telesrv/internal/domain"
)

// Telegram's fake sender users for messages sent on behalf of a chat
// (Client.cpp group_anonymous_bot_user_id_ / channel_bot_user_id_) are not
// emitted: the server has no such accounts, so a bot sees sender_chat with
// no from, which the Bot API also allows ("from ... may be empty").

// apiChat is the Bot API Chat of a message's chat (Client.cpp JsonChat):
// private chats carry the user's names; channels are "channel" when they
// are broadcast channels and "supergroup" otherwise, with title, username,
// is_forum and is_direct_messages.
func apiChat(peer domain.Peer, users map[int64]domain.User, channels ...map[int64]domain.Channel) map[string]any {
	switch peer.Type {
	case domain.PeerTypeUser:
		out := map[string]any{
			"id":   peer.ID,
			"type": "private",
		}
		if u := users[peer.ID]; u.ID != 0 {
			out["first_name"] = apiUserFirstName(u)
			if u.LastName != "" {
				out["last_name"] = u.LastName
			}
			if u.Username != "" {
				out["username"] = u.Username
			}
		}
		return out
	case domain.PeerTypeChannel:
		out := map[string]any{
			"id":   botAPIChannelChatID(peer.ID),
			"type": "supergroup",
		}
		var channel domain.Channel
		if len(channels) > 0 {
			channel = channels[0][peer.ID]
		}
		if channel.ID == 0 {
			return out
		}
		out["title"] = channel.Title
		if channel.Username != "" {
			out["username"] = channel.Username
		}
		if apiChannelIsBroadcast(channel) {
			out["type"] = "channel"
			return out
		}
		if channel.Forum {
			out["is_forum"] = true
		}
		if channel.Monoforum {
			out["is_direct_messages"] = true
		}
		return out
	default:
		return map[string]any{
			"id":   peer.ID,
			"type": "private",
		}
	}
}

func botAPIChannelChatID(channelID int64) int64 {
	return -1000000000000 - channelID
}

// apiChannelIsBroadcast reports whether the Bot API shows the channel as a
// "channel" (TDLib: a supergroup that is not is_supergroup).
func apiChannelIsBroadcast(channel domain.Channel) bool {
	return channel.Broadcast && !channel.Megagroup
}

// apiMessageUpdateKey is the Update field a new or edited message goes in:
// channel_post / edited_channel_post for posts in a broadcast channel,
// message / edited_message otherwise.
func apiMessageUpdateKey(msg domain.Message, channels []domain.Channel, edited bool) string {
	post := false
	if msg.Peer.Type == domain.PeerTypeChannel {
		for _, channel := range channels {
			if channel.ID == msg.Peer.ID {
				post = apiChannelIsBroadcast(channel)
				break
			}
		}
	}
	switch {
	case post && edited:
		return "edited_channel_post"
	case post:
		return "channel_post"
	case edited:
		return "edited_message"
	default:
		return "message"
	}
}

// apiMessageWithReply projects msg with reply_to_message set to the whole
// replied message, as Telegram does, one level deep: the replied message has
// no reply_to_message of its own. When reply is nil the replied message is
// unknown or deleted and, like TDLib, the field is left out.
func apiMessageWithReply(msg domain.Message, reply *domain.Message, users []domain.User, channels []domain.Channel) map[string]any {
	out := apiMessage(msg, users, channels)
	delete(out, "reply_to_message")
	if apiPinnedMessageService(msg) {
		// wave2-updates: a pin service message carries the pinned message in
		// pinned_message, not in reply_to_message.
		apiAttachPinnedMessage(out, msg, reply, users, channels)
		return out
	}
	if apiAttachSuggestedPostMessage(out, msg, reply, users, channels) { // suggested-money
		return out
	}
	if reply != nil && msg.ReplyTo != nil && reply.ID == msg.ReplyTo.MessageID && reply.ID > 0 {
		replied := apiMessage(*reply, users, channels)
		delete(replied, "reply_to_message")
		out["reply_to_message"] = replied
	}
	return out
}

// apiMessageObjectFields adds the optional Message fields that come straight
// from the stored message (Client.cpp JsonMessage::store): sender_chat,
// author_signature, forward_origin and the legacy forward_* fields, quote,
// via_bot, media_group_id, has_protected_content, message_thread_id /
// is_topic_message, effect_id and paid_star_count. Each is left out when it
// has no value, as Telegram does.
func apiMessageObjectFields(out map[string]any, msg domain.Message, users map[int64]domain.User, channels map[int64]domain.Channel) {
	if msg.From.Type == domain.PeerTypeChannel && msg.From.ID != 0 {
		out["sender_chat"] = apiChat(msg.From, users, channels)
	}
	if msg.PostAuthor != "" {
		out["author_signature"] = msg.PostAuthor
	}
	apiMessageForwardFields(out, msg, users, channels)
	if reply := msg.ReplyTo; reply != nil && reply.QuoteText != "" {
		quote := map[string]any{
			"text":     reply.QuoteText,
			"position": reply.QuoteOffset,
			// A stored quote is always one the sender picked.
			"is_manual": true,
		}
		if entities := apiMessageEntities(reply.QuoteEntities, users); len(entities) > 0 {
			quote["entities"] = entities
		}
		out["quote"] = quote
	}
	if caller := msg.GuestBotCaller(); caller != 0 { // wave5-guest
		out["guest_bot_caller_user"] = apiUser(apiKnownUser(users, caller))
	} else if msg.ViaBotID != 0 {
		out["via_bot"] = apiUser(apiKnownUser(users, msg.ViaBotID))
	}
	if msg.GroupedID != 0 {
		out["media_group_id"] = strconv.FormatInt(msg.GroupedID, 10)
	}
	if msg.NoForwards {
		out["has_protected_content"] = true
	}
	if msg.Peer.Type == domain.PeerTypeChannel && msg.ReplyTo != nil && msg.ReplyTo.ForumTopic {
		if channel := channels[msg.Peer.ID]; channel.ID != 0 && channel.Forum {
			topicID := msg.ReplyTo.TopMessageID
			if topicID == 0 {
				topicID = msg.ReplyTo.MessageID
			}
			if topicID > 0 {
				out["message_thread_id"] = topicID
				out["is_topic_message"] = true
			}
		}
	}
	if msg.Effect != 0 {
		out["effect_id"] = strconv.FormatInt(msg.Effect, 10)
	}
	if msg.PaidStars > 0 {
		out["paid_star_count"] = msg.PaidStars
	}
}

// apiMessageForwardFields projects a forwarded message's origin as
// forward_origin (MessageOrigin) and, like TDLib, the older forward_from /
// forward_from_chat / forward_from_message_id / forward_signature /
// forward_sender_name / forward_date fields.
func apiMessageForwardFields(out map[string]any, msg domain.Message, users map[int64]domain.User, channels map[int64]domain.Channel) {
	forward := msg.Forward
	if forward == nil || forward.Date <= 0 {
		return
	}
	var origin map[string]any
	switch {
	case forward.From.Type == domain.PeerTypeUser && forward.From.ID != 0:
		sender := apiUser(apiKnownUser(users, forward.From.ID))
		origin = map[string]any{"type": "user", "sender_user": sender}
		out["forward_from"] = sender
	case forward.From.Type == domain.PeerTypeChannel && forward.From.ID != 0:
		chat := apiChat(forward.From, users, channels)
		source, known := channels[forward.From.ID]
		if forward.ChannelPost > 0 && (!known || source.ID == 0 || apiChannelIsBroadcast(source)) {
			origin = map[string]any{"type": "channel", "chat": chat, "message_id": forward.ChannelPost}
			out["forward_from_message_id"] = forward.ChannelPost
		} else {
			origin = map[string]any{"type": "chat", "sender_chat": chat}
		}
		out["forward_from_chat"] = chat
		if msg.Peer.Type == domain.PeerTypeChannel && msg.From == forward.From && forward.SavedFrom == forward.From &&
			known && apiChannelIsBroadcast(source) {
			// A post the linked channel copied into its discussion group.
			out["is_automatic_forward"] = true
		}
	case forward.FromName != "":
		origin = map[string]any{"type": "hidden_user", "sender_user_name": forward.FromName}
		out["forward_sender_name"] = forward.FromName
	default:
		return
	}
	origin["date"] = forward.Date
	out["forward_origin"] = origin
	out["forward_date"] = forward.Date
}

func apiKnownUser(users map[int64]domain.User, id int64) domain.User {
	if u := users[id]; u.ID != 0 {
		return u
	}
	return domain.User{ID: id}
}

// apiBotFullInfo adds getMe's bot-only fields (Bot API User returned by
// getMe; Client.cpp JsonUser with full_bot_info) from the bot's profile.
func apiBotFullInfo(out map[string]any, profile domain.BotProfile) {
	out["can_join_groups"] = !profile.Nochats
	out["can_read_all_group_messages"] = profile.ChatHistory
	out["supports_inline_queries"] = profile.InlinePlaceholder != ""
	if profile.InlinePlaceholder != "" {
		out["inline_query_placeholder"] = profile.InlinePlaceholder
	}
	out["needs_inline_query_location"] = profile.InlineGeo
	// wave5-guest: guest mode switch.
	out["supports_guest_queries"] = profile.GuestChat
	out["can_connect_to_business"] = true // wave4-business: every bot has Business Mode (bot_business)
	out["has_main_web_app"] = profile.HasMainApp
	out["has_topics_enabled"] = false
	out["has_topic_sidebar"] = false
	out["allows_users_to_create_topics"] = false
	out["can_manage_bots"] = profile.Managed.CanManageBots            // wave5-managed
	out["supports_join_request_queries"] = profile.JoinRequestQueries // wave5-joinq
}
