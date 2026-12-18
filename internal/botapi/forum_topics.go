package botapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// Bot API wave 2 "profile": forum topics. createForumTopic, editForumTopic,
// closeForumTopic, reopenForumTopic, deleteForumTopic,
// unpinAllForumTopicMessages and unpinAllGeneralForumTopicMessages.
//
// editGeneralForumTopic and close/reopen/hide/unhideGeneralForumTopic stay
// unrouted (404): the General topic is virtual in the channel store (fixed
// title, always open and visible), so there is no state to change.

// ForumTopicGatewayService carries the forum topic methods. Optional surface.
type ForumTopicGatewayService interface {
	BotAPICreateForumTopic(ctx context.Context, botID, chatID int64, name string, iconColor int, iconEmojiID int64) (domain.ChannelForumTopic, error)
	BotAPIEditForumTopic(ctx context.Context, botID, chatID int64, topicID int, edit domain.EditChannelForumTopicRequest) (bool, error)
	BotAPIDeleteForumTopic(ctx context.Context, botID, chatID int64, topicID int) (bool, error)
	BotAPIUnpinAllForumTopicMessages(ctx context.Context, botID, chatID int64, topicID int) (bool, error)
}

const botAPIGeneralForumTopicID = domain.ForumGeneralTopicID

type forumTopicAction int

const (
	forumTopicEdit forumTopicAction = iota
	forumTopicClose
	forumTopicReopen
	forumTopicDelete
	forumTopicUnpinAll
	forumGeneralUnpinAll
)

// forumTopicRequest reads the gateway, the values and chat_id shared by every
// forum method.
func (h *handler) forumTopicRequest(w http.ResponseWriter, r *http.Request, botID int64) (ForumTopicGatewayService, map[string]string, int64, bool) {
	gateway, ok := h.gateway.(ForumTopicGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return nil, nil, 0, false
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return nil, nil, 0, false
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return nil, nil, 0, false
	}
	return gateway, values, chatID, true
}

func forumCustomEmojiID(raw string) (int64, bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false, nil
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 0 {
		return 0, true, profileErrText("Invalid custom emoji identifier specified")
	}
	return id, true, nil
}

// profileErrText is an error carrying a human Bot API text.
type profileErrText string

func (e profileErrText) Error() string { return string(e) }

// createForumTopic answers a ForumTopic.
func (h *handler) createForumTopic(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, chatID, ok := h.forumTopicRequest(w, r, botID)
	if !ok {
		return
	}
	iconColor := int(tdInteger(values["icon_color"], 0, 0, 1<<31-1))
	emojiID, _, err := forumCustomEmojiID(values["icon_custom_emoji_id"])
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	topic, err := gateway.BotAPICreateForumTopic(r.Context(), botID, chatID, values["name"], iconColor, emojiID)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, apiForumTopic(topic))
}

func apiForumTopic(topic domain.ChannelForumTopic) map[string]any {
	out := map[string]any{
		"message_thread_id": topic.TopicID,
		"name":              topic.Title,
		"icon_color":        topic.IconColor,
	}
	if topic.IconEmojiID != 0 {
		out["icon_custom_emoji_id"] = strconv.FormatInt(topic.IconEmojiID, 10)
	}
	if topic.TitleMissing {
		out["is_name_implicit"] = true
	}
	return out
}

// forumTopicAction runs every forum method that answers true.
func (h *handler) forumTopicAction(w http.ResponseWriter, r *http.Request, botID int64, action forumTopicAction) {
	gateway, values, chatID, ok := h.forumTopicRequest(w, r, botID)
	if !ok {
		return
	}
	topicID := botAPIGeneralForumTopicID
	switch action {
	case forumTopicEdit, forumTopicClose, forumTopicReopen, forumTopicDelete, forumTopicUnpinAll:
		topicID = apiInt(values["message_thread_id"], 0)
		if topicID <= 0 {
			writeAPIError(w, http.StatusBadRequest, "message thread not found")
			return
		}
	}
	yes, no := true, false
	var (
		result bool
		err    error
		edit   domain.EditChannelForumTopicRequest
	)
	switch action {
	case forumTopicDelete:
		result, err = gateway.BotAPIDeleteForumTopic(r.Context(), botID, chatID, topicID)
	case forumTopicUnpinAll, forumGeneralUnpinAll:
		result, err = gateway.BotAPIUnpinAllForumTopicMessages(r.Context(), botID, chatID, topicID)
	default:
		switch action {
		case forumTopicEdit:
			// Only the fields that are present change (Client.cpp
			// process_edit_forum_topic_query: name and icon are optional).
			if name, present := values["name"]; present && name != "" {
				edit.Title = &name
			}
			if raw, present := values["icon_custom_emoji_id"]; present {
				id, _, parseErr := forumCustomEmojiID(raw)
				if parseErr != nil {
					writeAPIError(w, http.StatusBadRequest, parseErr.Error())
					return
				}
				edit.IconEmojiID = &id
			}
			if edit.Title == nil && edit.IconEmojiID == nil {
				writeAPIOK(w, true)
				return
			}
		case forumTopicClose:
			edit.Closed = &yes
		case forumTopicReopen:
			edit.Closed = &no
		}
		result, err = gateway.BotAPIEditForumTopic(r.Context(), botID, chatID, topicID, edit)
	}
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, result)
}
