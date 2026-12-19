package botapi

import (
	"strconv"

	"telesrv/internal/domain"
)

// apiEventUpdate projects a non-message update (domain.BotAPIEvent) into its
// Update field, as telegram-bot-api's JsonUpdate does: my_chat_member,
// chat_member, chat_join_request, poll, poll_answer, message_reaction,
// message_reaction_count, inline_query and chosen_inline_result.
func apiEventUpdate(event domain.UpdateEvent, updateID int64) (map[string]any, string, bool) {
	payload := event.BotAPIEvent
	kind := event.BotAPIEventKind
	if payload == nil || !payload.Validate(kind) {
		return nil, "", false
	}
	users := make(map[int64]domain.User, len(event.Users))
	for _, u := range event.Users {
		users[u.ID] = u
	}
	channels := make(map[int64]domain.Channel, len(event.Channels))
	for _, c := range event.Channels {
		channels[c.ID] = c
	}
	var body map[string]any
	switch kind {
	case domain.BotAPIUpdateMyChatMember, domain.BotAPIUpdateChatMember:
		body = apiChatMemberUpdated(*payload, users, channels)
	case domain.BotAPIUpdateChatJoinRequest:
		body = apiChatJoinRequest(*payload, users, channels)
	case domain.BotAPIUpdatePoll:
		poll := *payload.Poll
		payload.PollState.Apply(&poll)
		body = apiPoll(poll, users)
	case domain.BotAPIUpdatePollAnswer:
		body = apiPollAnswer(*payload, users, channels)
	case domain.BotAPIUpdateMessageReaction:
		body = apiMessageReactionUpdated(*payload, users, channels)
	case domain.BotAPIUpdateMessageReactionCount:
		body = apiMessageReactionCountUpdated(*payload, users, channels)
	case domain.BotAPIUpdateInlineQuery:
		body = apiInlineQuery(*payload, users)
	case domain.BotAPIUpdateChosenInlineResult:
		body = apiChosenInlineResult(*payload, users)
	case domain.BotAPIUpdatePurchasedPaidMedia: // wave3-paidmedia
		body = apiPaidMediaPurchased(*payload, users)
	case domain.BotAPIUpdateManagedBot: // wave5-managed
		body = apiManagedBotUpdated(*payload, users)
	case domain.BotAPIUpdateWidgetQuery: // wave4-content
		body = apiWidgetQuery(*payload, false, users, channels)
	case domain.BotAPIUpdateSharedWidgetQuery: // wave4-content
		body = apiWidgetQuery(*payload, true, users, channels)
	case domain.BotAPIUpdateBusinessConnection, domain.BotAPIUpdateBusinessMessage, // wave4-business
		domain.BotAPIUpdateEditedBusinessMessage, domain.BotAPIUpdateDeletedBusinessMessages:
		body = apiBusinessEventUpdate(event, users, channels)
	case domain.BotAPIUpdateGuestMessage: // wave5-guest
		body = apiGuestMessage(event)
	}
	if body == nil {
		return nil, "", false
	}
	key := string(kind)
	return map[string]any{"update_id": updateID, key: body}, key, true
}

func apiChatMemberUpdated(event domain.BotAPIEvent, users map[int64]domain.User, channels map[int64]domain.Channel) map[string]any {
	change := event.ChatMember
	broadcast := event.Chat.Type == domain.PeerTypeChannel && apiChannelIsBroadcast(channels[event.Chat.ID])
	out := map[string]any{
		"chat":            apiChat(event.Chat, users, channels),
		"from":            apiUser(apiKnownUser(users, event.ActorUserID)),
		"date":            event.Date,
		"old_chat_member": apiChatMemberState(change.Old, users, broadcast),
		"new_chat_member": apiChatMemberState(change.New, users, broadcast),
	}
	if change.ViaJoinRequest {
		out["via_join_request"] = true
	}
	return out
}

// apiChatMemberState is the Bot API ChatMember for one side of a change
// (Client.cpp JsonChatMember).
func apiChatMemberState(state domain.BotAPIChatMemberState, users map[int64]domain.User, broadcast bool) map[string]any {
	out := map[string]any{
		"user":   apiUser(apiKnownUser(users, state.UserID)),
		"status": string(state.Status),
	}
	admin := state.AdminRights
	switch state.Status {
	case domain.BotAPIChatMemberCreator:
		out["is_anonymous"] = admin.Anonymous
		if state.Rank != "" {
			out["custom_title"] = state.Rank
		}
	case domain.BotAPIChatMemberAdministrator:
		out["can_be_edited"] = state.CanBeEdited
		out["is_anonymous"] = admin.Anonymous
		out["can_manage_chat"] = admin.ManageChat
		out["can_delete_messages"] = admin.DeleteMessages
		out["can_manage_video_chats"] = admin.ManageCall
		out["can_restrict_members"] = admin.BanUsers
		out["can_promote_members"] = admin.AddAdmins
		out["can_change_info"] = admin.ChangeInfo
		out["can_invite_users"] = admin.InviteUsers
		out["can_post_stories"] = admin.PostStories
		out["can_edit_stories"] = admin.EditStories
		out["can_delete_stories"] = admin.DeleteStories
		if broadcast {
			out["can_post_messages"] = admin.PostMessages
			out["can_edit_messages"] = admin.EditMessages
			out["can_manage_direct_messages"] = admin.ManageDirectMessages
		} else {
			out["can_pin_messages"] = admin.PinMessages
			out["can_manage_topics"] = admin.ManageTopics
		}
		if state.Rank != "" {
			out["custom_title"] = state.Rank
		}
	case domain.BotAPIChatMemberRestricted:
		banned := state.BannedRights
		out["is_member"] = state.IsMember
		out["can_send_messages"] = !banned.SendMessages && !banned.SendPlain
		out["can_send_audios"] = !banned.SendMessages && !banned.SendMedia && !banned.SendAudios
		out["can_send_documents"] = !banned.SendMessages && !banned.SendMedia && !banned.SendDocs
		out["can_send_photos"] = !banned.SendMessages && !banned.SendMedia && !banned.SendPhotos
		out["can_send_videos"] = !banned.SendMessages && !banned.SendMedia && !banned.SendVideos
		out["can_send_video_notes"] = !banned.SendMessages && !banned.SendMedia && !banned.SendRoundvideos
		out["can_send_voice_notes"] = !banned.SendMessages && !banned.SendMedia && !banned.SendVoices
		out["can_send_polls"] = !banned.SendMessages && !banned.SendPolls
		out["can_send_other_messages"] = !banned.SendMessages && !banned.SendStickers && !banned.SendGifs &&
			!banned.SendGames && !banned.SendInline
		out["can_add_web_page_previews"] = !banned.SendMessages && !banned.EmbedLinks
		out["can_change_info"] = !banned.ChangeInfo
		out["can_invite_users"] = !banned.InviteUsers
		out["can_pin_messages"] = !banned.PinMessages
		out["can_manage_topics"] = !banned.ManageTopics
		out["until_date"] = state.UntilDate
	case domain.BotAPIChatMemberKicked:
		out["until_date"] = state.UntilDate
	case domain.BotAPIChatMemberMember:
		if state.UntilDate > 0 {
			out["until_date"] = state.UntilDate
		}
	}
	return out
}

func apiChatJoinRequest(event domain.BotAPIEvent, users map[int64]domain.User, channels map[int64]domain.Channel) map[string]any {
	request := event.JoinRequest
	out := map[string]any{
		"chat": apiChat(event.Chat, users, channels),
		"from": apiUser(apiKnownUser(users, request.UserID)),
		// The bot may write to the requester in this private chat for 5 minutes.
		"user_chat_id": request.UserID,
		"date":         event.Date,
	}
	if request.Bio != "" {
		out["bio"] = request.Bio
	}
	if request.QueryID != 0 { // wave5-joinq
		out["query_id"] = strconv.FormatInt(request.QueryID, 10)
	}
	if request.InviteLink != "" {
		link := map[string]any{
			"invite_link":          request.InviteLink,
			"creates_join_request": true,
			"is_primary":           false,
			"is_revoked":           false,
		}
		if request.InviteLinkCreator != 0 {
			link["creator"] = apiUser(apiKnownUser(users, request.InviteLinkCreator))
		}
		if request.InviteLinkTitle != "" {
			link["name"] = request.InviteLinkTitle
		}
		out["invite_link"] = link
	}
	return out
}

func apiPollAnswer(event domain.BotAPIEvent, users map[int64]domain.User, channels map[int64]domain.Channel) map[string]any {
	answer := event.PollAnswer
	options := answer.OptionIDs
	if options == nil {
		options = []int{}
	}
	out := map[string]any{
		"poll_id":    strconv.FormatInt(answer.PollID, 10),
		"option_ids": options,
	}
	if event.ActorChat.ID != 0 {
		out["voter_chat"] = apiChat(event.ActorChat, users, channels)
	} else {
		out["user"] = apiUser(apiKnownUser(users, event.ActorUserID))
	}
	return out
}

func apiReactionTypes(in []domain.BotAPIReactionType) []map[string]any {
	out := make([]map[string]any, 0, len(in))
	for _, reaction := range in {
		if item := apiReactionType(reaction); item != nil {
			out = append(out, item)
		}
	}
	return out
}

func apiReactionType(reaction domain.BotAPIReactionType) map[string]any {
	switch {
	case reaction.Paid:
		return map[string]any{"type": "paid"}
	case reaction.CustomEmojiID != 0:
		return map[string]any{"type": "custom_emoji", "custom_emoji_id": strconv.FormatInt(reaction.CustomEmojiID, 10)}
	case reaction.Emoji != "":
		return map[string]any{"type": "emoji", "emoji": reaction.Emoji}
	default:
		return nil
	}
}

func apiMessageReactionUpdated(event domain.BotAPIEvent, users map[int64]domain.User, channels map[int64]domain.Channel) map[string]any {
	out := map[string]any{
		"chat":         apiChat(event.Chat, users, channels),
		"message_id":   event.Reaction.MessageID,
		"date":         event.Date,
		"old_reaction": apiReactionTypes(event.Reaction.Old),
		"new_reaction": apiReactionTypes(event.Reaction.New),
	}
	if event.ActorChat.ID != 0 {
		out["actor_chat"] = apiChat(event.ActorChat, users, channels)
	} else {
		out["user"] = apiUser(apiKnownUser(users, event.ActorUserID))
	}
	return out
}

func apiMessageReactionCountUpdated(event domain.BotAPIEvent, users map[int64]domain.User, channels map[int64]domain.Channel) map[string]any {
	reactions := make([]map[string]any, 0, len(event.ReactionCount.Reactions))
	for _, item := range event.ReactionCount.Reactions {
		reaction := apiReactionType(item.Type)
		if reaction == nil || item.Count <= 0 {
			continue
		}
		reactions = append(reactions, map[string]any{"type": reaction, "total_count": item.Count})
	}
	return map[string]any{
		"chat":       apiChat(event.Chat, users, channels),
		"message_id": event.ReactionCount.MessageID,
		"date":       event.Date,
		"reactions":  reactions,
	}
}

func apiInlineQuery(event domain.BotAPIEvent, users map[int64]domain.User) map[string]any {
	query := event.InlineQuery
	out := map[string]any{
		"id":     strconv.FormatInt(query.QueryID, 10),
		"from":   apiUser(apiKnownUser(users, event.ActorUserID)),
		"query":  query.Query,
		"offset": query.Offset,
	}
	if query.ChatType != "" {
		out["chat_type"] = query.ChatType
	}
	if query.Location != nil {
		out["location"] = apiLocation(*query.Location, nil)
	}
	return out
}

func apiChosenInlineResult(event domain.BotAPIEvent, users map[int64]domain.User) map[string]any {
	chosen := event.ChosenInline
	out := map[string]any{
		"result_id": chosen.ResultID,
		"from":      apiUser(apiKnownUser(users, event.ActorUserID)),
		"query":     chosen.Query,
	}
	if chosen.Location != nil {
		out["location"] = apiLocation(*chosen.Location, nil)
	}
	if chosen.InlineMessageID != nil {
		if id, ok := encodeBotAPIInlineMessageID(*chosen.InlineMessageID); ok {
			out["inline_message_id"] = id
		}
	}
	return out
}
