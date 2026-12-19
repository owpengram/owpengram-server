package botapi

import (
	"strconv"

	"telesrv/internal/domain"
)

// apiServiceMessageFields adds the service-message fields of msg
// (Client.cpp JsonMessage::store, the messageContent switch): channel and
// supergroup actions (new_chat_members, left_chat_member, new_chat_title,
// new_chat_photo, delete_chat_photo, *_chat_created, forum_topic_*,
// video_chat_*, boost_added, checklist_tasks_*, direct_message_price_changed)
// and the private ones (write_access_allowed). It reports whether a field
// was added. pinned_message needs the pinned message itself and is set by
// apiMessageWithReply.
func apiServiceMessageFields(out map[string]any, msg domain.Message, users map[int64]domain.User, channels map[int64]domain.Channel) bool {
	if action := msg.ChannelAction; action != nil {
		return apiChannelActionFields(out, msg, *action, users, channels)
	}
	if msg.Media == nil || msg.Media.Kind != domain.MessageMediaKindService || msg.Media.ServiceAction == nil {
		return false
	}
	action := msg.Media.ServiceAction
	switch action.Kind {
	case domain.MessageServiceActionBotAllowed:
		access := map[string]any{}
		if allowed := action.BotAllowed; allowed != nil {
			if allowed.FromRequest {
				access["from_request"] = true
			}
			if allowed.AttachMenu {
				access["from_attachment_menu"] = true
			}
			if allowed.Domain != "" {
				access["web_app_name"] = allowed.Domain
			}
		}
		out["write_access_allowed"] = access
		return true
	case domain.MessageServiceActionPinMessage:
		// The pinned message itself is attached by apiMessageWithReply; on its
		// own a pin is still a service message the bot is told about.
		return msg.ReplyTo != nil && msg.ReplyTo.MessageID > 0
	case domain.MessageServiceActionSetMessagesTTL: // wave3-small
		out["message_auto_delete_timer_changed"] = map[string]any{"message_auto_delete_time": action.TTLPeriod}
		return true
	}
	return false
}

func apiChannelActionFields(out map[string]any, msg domain.Message, action domain.ChannelMessageAction, users map[int64]domain.User, channels map[int64]domain.Channel) bool {
	switch action.Type {
	case domain.ChannelActionCreate:
		if channel := channels[msg.Peer.ID]; channel.ID != 0 && apiChannelIsBroadcast(channel) {
			out["channel_chat_created"] = true
		} else {
			out["supergroup_chat_created"] = true
		}
	case domain.ChannelActionChatAddUser, domain.ChannelActionChatJoined, domain.ChannelActionChatJoinedByLink:
		ids := action.UserIDs
		if len(ids) == 0 && msg.From.Type == domain.PeerTypeUser && msg.From.ID != 0 {
			// A join (by link or by itself) names no users: the sender joined.
			ids = []int64{msg.From.ID}
		}
		if len(ids) == 0 {
			return false
		}
		members := make([]map[string]any, 0, len(ids))
		for _, id := range ids {
			members = append(members, apiUser(apiKnownUser(users, id)))
		}
		out["new_chat_members"] = members
		// TDLib also sends the legacy single-member fields.
		out["new_chat_participant"] = members[0]
		out["new_chat_member"] = members[0]
	case domain.ChannelActionChatDelete:
		if len(action.UserIDs) == 0 || action.UserIDs[0] == 0 {
			return false
		}
		left := apiUser(apiKnownUser(users, action.UserIDs[0]))
		out["left_chat_member"] = left
		out["left_chat_participant"] = left
	case domain.ChannelActionEditTitle:
		out["new_chat_title"] = action.Title
	case domain.ChannelActionChatEditPhoto:
		if action.Photo == nil {
			return false
		}
		sizes := apiPhotoSizes(*action.Photo)
		if len(sizes) == 0 {
			return false
		}
		out["new_chat_photo"] = sizes
	case domain.ChannelActionChatDeletePhoto:
		out["delete_chat_photo"] = true
	case domain.ChannelActionSetMessagesTTL: // wave3-small
		out["message_auto_delete_timer_changed"] = map[string]any{"message_auto_delete_time": action.TTLPeriod}
	case domain.ChannelActionPinMessage: // wave3-small: pinned_message is attached by apiMessageWithReply
		return msg.ReplyTo != nil && msg.ReplyTo.MessageID > 0
	case domain.ChannelActionTopicCreate:
		topic := map[string]any{"name": action.Title, "icon_color": action.IconColor}
		if action.IconEmojiID != 0 {
			topic["icon_custom_emoji_id"] = strconv.FormatInt(action.IconEmojiID, 10)
		}
		out["forum_topic_created"] = topic
	case domain.ChannelActionTopicEdit:
		switch {
		case action.Closed != nil && *action.Closed:
			out["forum_topic_closed"] = map[string]any{}
		case action.Closed != nil:
			out["forum_topic_reopened"] = map[string]any{}
		case action.Hidden != nil && *action.Hidden:
			out["general_forum_topic_hidden"] = map[string]any{}
		case action.Hidden != nil:
			out["general_forum_topic_unhidden"] = map[string]any{}
		default:
			edited := map[string]any{}
			if action.Title != "" {
				edited["name"] = action.Title
			}
			if action.IconEmojiIDSet {
				// An empty id means the icon was removed.
				id := ""
				if action.IconEmojiID != 0 {
					id = strconv.FormatInt(action.IconEmojiID, 10)
				}
				edited["icon_custom_emoji_id"] = id
			}
			out["forum_topic_edited"] = edited
		}
	case domain.ChannelActionGroupCall:
		if action.CallDuration > 0 {
			out["video_chat_ended"] = map[string]any{"duration": action.CallDuration}
		} else {
			out["video_chat_started"] = map[string]any{}
		}
	case domain.ChannelActionGroupCallScheduled:
		out["video_chat_scheduled"] = map[string]any{"start_date": action.CallScheduleDate}
	case domain.ChannelActionInviteToGroupCall:
		invited := make([]map[string]any, 0, len(action.UserIDs))
		for _, id := range action.UserIDs {
			invited = append(invited, apiUser(apiKnownUser(users, id)))
		}
		out["video_chat_participants_invited"] = map[string]any{"users": invited}
	case domain.ChannelActionBoostApply:
		out["boost_added"] = map[string]any{"boost_count": action.Boosts}
	case domain.ChannelActionPaidMessagesPrice:
		changed := map[string]any{"are_direct_messages_enabled": action.BroadcastMessagesAllowed}
		if action.Stars > 0 {
			changed["direct_message_star_count"] = action.Stars
		}
		out["direct_message_price_changed"] = changed
	case domain.ChannelActionTodoCompletions:
		done := map[string]any{}
		if len(action.Completed) > 0 {
			done["marked_as_done_task_ids"] = action.Completed
		}
		if len(action.Incompleted) > 0 {
			done["marked_as_not_done_task_ids"] = action.Incompleted
		}
		out["checklist_tasks_done"] = done
	case domain.ChannelActionTodoAppendTasks:
		out["checklist_tasks_added"] = map[string]any{"tasks": apiChecklistTasks(action.TodoItems, nil, users)}
	default:
		return apiSuggestedPostServiceFields(out, action) // wave4-content
	}
	return true
}

// apiServiceMessageProjectable reports whether msg is a service message the
// bot is told about.
func apiServiceMessageProjectable(msg domain.Message) bool {
	return apiServiceMessageFields(map[string]any{}, msg, nil, nil)
}

// apiPinnedMessageService reports whether msg is a pin service message.
func apiPinnedMessageService(msg domain.Message) bool {
	if msg.ChannelAction != nil {
		return msg.ChannelAction.Type == domain.ChannelActionPinMessage // wave3-small
	}
	return msg.Media != nil && msg.Media.Kind == domain.MessageMediaKindService &&
		msg.Media.ServiceAction != nil && msg.Media.ServiceAction.Kind == domain.MessageServiceActionPinMessage
}

// apiExtraMessageMedia projects the media kinds apiMessageMedia leaves out:
// dice, story, giveaway, invoice and checklist.
func apiExtraMessageMedia(media *domain.MessageMedia, users map[int64]domain.User, channels map[int64]domain.Channel) map[string]any {
	if media.IsZero() {
		return nil
	}
	switch media.Kind {
	case domain.MessageMediaKindDice:
		if media.Dice == nil || media.Dice.Emoticon == "" {
			return nil
		}
		return map[string]any{"dice": map[string]any{"emoji": media.Dice.Emoticon, "value": media.Dice.Value}}
	case domain.MessageMediaKindGame: // wave3-games
		return apiGameMedia(media)
	case domain.MessageMediaKindStory:
		if media.Story == nil || media.Story.ID <= 0 || media.Story.Peer.ID == 0 {
			return nil
		}
		return map[string]any{"story": map[string]any{
			"chat": apiChat(media.Story.Peer, users, channels), "id": media.Story.ID,
		}}
	case domain.MessageMediaKindGiveaway:
		giveaway := media.Giveaway
		if giveaway == nil || len(giveaway.Channels) == 0 {
			return nil
		}
		chats := make([]map[string]any, 0, len(giveaway.Channels))
		for _, id := range giveaway.Channels {
			chats = append(chats, apiChat(domain.Peer{Type: domain.PeerTypeChannel, ID: id}, users, channels))
		}
		out := map[string]any{
			"chats": chats, "winners_selection_date": giveaway.UntilDate, "winner_count": giveaway.Quantity,
		}
		if giveaway.OnlyNewSubscribers {
			out["only_new_members"] = true
		}
		if giveaway.WinnersAreVisible {
			out["has_public_winners"] = true
		}
		if giveaway.PrizeDescription != "" {
			out["prize_description"] = giveaway.PrizeDescription
		}
		if len(giveaway.CountriesISO2) > 0 {
			out["country_codes"] = giveaway.CountriesISO2
		}
		if giveaway.Stars > 0 {
			out["prize_star_count"] = giveaway.Stars
		}
		return map[string]any{"giveaway": out}
	case domain.MessageMediaKindInvoice:
		invoice := media.ProductInvoice
		if invoice == nil {
			return nil
		}
		return map[string]any{"invoice": map[string]any{
			"title": invoice.Title, "description": invoice.Description, "start_parameter": invoice.StartParam,
			"currency": "XTR", "total_amount": invoice.AmountStars,
		}}
	case domain.MessageMediaKindTodo:
		todo := media.Todo
		if todo == nil {
			return nil
		}
		out := map[string]any{"title": todo.Title, "tasks": apiChecklistTasks(todo.Items, todo.Completions, users)}
		if entities := apiMessageEntities(todo.TitleEntities, users); len(entities) > 0 {
			out["title_entities"] = entities
		}
		if todo.OthersCanAppend {
			out["others_can_add_tasks"] = true
		}
		if todo.OthersCanComplete {
			out["others_can_mark_tasks_as_done"] = true
		}
		return map[string]any{"checklist": out}
	case domain.MessageMediaKindPaidMedia: // wave3-paidmedia
		return apiPaidMediaInfo(media.PaidMedia)
	case domain.MessageMediaKindWidget: // wave4-content
		return apiWidgetMedia(media)
	}
	return nil
}

func apiChecklistTasks(items []domain.MessageTodoItem, completions []domain.MessageTodoCompletion, users map[int64]domain.User) []map[string]any {
	done := make(map[int]domain.MessageTodoCompletion, len(completions))
	for _, completion := range completions {
		done[completion.ID] = completion
	}
	tasks := make([]map[string]any, 0, len(items))
	for _, item := range items {
		task := map[string]any{"id": item.ID, "text": item.Title}
		if entities := apiMessageEntities(item.Entities, users); len(entities) > 0 {
			task["text_entities"] = entities
		}
		if completion, ok := done[item.ID]; ok && completion.Date > 0 {
			if completion.CompletedBy != 0 {
				task["completed_by_user"] = apiUser(apiKnownUser(users, completion.CompletedBy))
			}
			task["completion_date"] = completion.Date
		}
		tasks = append(tasks, task)
	}
	return tasks
}

// apiAttachPinnedMessage sets pinned_message of a pin service message: the
// whole pinned message when it is still there, otherwise Telegram's
// InaccessibleMessage (chat, message_id and date 0).
func apiAttachPinnedMessage(out map[string]any, msg domain.Message, pinned *domain.Message, users []domain.User, channels []domain.Channel) {
	if msg.ReplyTo == nil || msg.ReplyTo.MessageID <= 0 {
		return
	}
	if pinned != nil && pinned.ID == msg.ReplyTo.MessageID {
		message := apiMessage(*pinned, users, channels)
		delete(message, "reply_to_message")
		out["pinned_message"] = message
		return
	}
	out["pinned_message"] = map[string]any{
		"chat":       out["chat"],
		"message_id": msg.ReplyTo.MessageID,
		"date":       0,
	}
}
