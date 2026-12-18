package botapi

import (
	"net/http"
	"strings"

	"telesrv/internal/domain"
)

// sendChatAction implements the Bot API sendChatAction: a transient typing-style
// status in a private chat or a channel/supergroup the bot belongs to.
func (h *handler) sendChatAction(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(MessageActionGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	if strings.TrimSpace(values["business_connection_id"]) != "" {
		writeAPIError(w, http.StatusBadRequest, "BUSINESS_CONNECTION_INVALID")
		return
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return
	}
	action := domain.BotAPIChatAction(strings.TrimSpace(values["action"]))
	if !action.Valid() {
		writeAPIError(w, http.StatusBadRequest, "ACTION_INVALID")
		return
	}
	threadID := apiInt(values["message_thread_id"], 0)
	if threadID < 0 || threadID > domain.MaxMessageBoxID {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_THREAD_ID_INVALID")
		return
	}
	sent, err := gateway.BotAPISendChatAction(r.Context(), botID, chatID, action, threadID)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, sent)
}

// editMessageCaption implements the Bot API editMessageCaption for a message
// identified by chat_id + message_id or by inline_message_id. An omitted
// caption removes it, as in the official Bot API.
func (h *handler) editMessageCaption(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(MessageActionGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	target, ok := h.messageActionTarget(w, r, botID, values)
	if !ok {
		return
	}
	caption, entities, err := botAPIFormattedTextRaw(values["caption"], values["parse_mode"], values["caption_entities"], domain.BotCaptionLengthLimit(), false)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	markup, setMarkup, err := optionalInlineReplyMarkup(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if target.inline != nil {
		inlineGateway, ok := h.gateway.(InlineMessageActionGatewayService)
		if !ok {
			writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
			return
		}
		edited, err := inlineGateway.BotAPIEditInlineMessageCaption(r.Context(), botID, *target.inline, caption, entities, setMarkup, markup)
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		writeAPIOK(w, edited)
		return
	}
	msg, err := gateway.BotAPIEditMessageCaption(r.Context(), botID, target.chatID, target.messageID, caption, entities, setMarkup, markup)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeEditedMessage(w, r, botID, msg)
}

// editMessageReplyMarkup implements the Bot API editMessageReplyMarkup for a
// message identified by chat_id + message_id or by inline_message_id. An
// omitted reply_markup removes the inline keyboard, as in the official Bot API.
func (h *handler) editMessageReplyMarkup(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(MessageActionGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	target, ok := h.messageActionTarget(w, r, botID, values)
	if !ok {
		return
	}
	markup, _, err := optionalInlineReplyMarkup(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if target.inline != nil {
		inlineGateway, ok := h.gateway.(InlineMessageActionGatewayService)
		if !ok {
			writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
			return
		}
		edited, err := inlineGateway.BotAPIEditInlineMessageReplyMarkup(r.Context(), botID, *target.inline, markup)
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		writeAPIOK(w, edited)
		return
	}
	msg, err := gateway.BotAPIEditMessageReplyMarkup(r.Context(), botID, target.chatID, target.messageID, markup)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeEditedMessage(w, r, botID, msg)
}

// messageActionTarget is the message an edit method acts on: chat_id +
// message_id, or inline_message_id (then neither of the other two may be set,
// as in editMessageText).
type messageActionTarget struct {
	chatID    int64
	messageID int
	inline    *domain.BotInlineMessageID
}

func (h *handler) messageActionTarget(w http.ResponseWriter, r *http.Request, botID int64, values map[string]string) (messageActionTarget, bool) {
	if strings.TrimSpace(values["business_connection_id"]) != "" {
		writeAPIError(w, http.StatusBadRequest, "BUSINESS_CONNECTION_INVALID")
		return messageActionTarget{}, false
	}
	if rawInlineID := strings.TrimSpace(values["inline_message_id"]); rawInlineID != "" {
		if strings.TrimSpace(values["chat_id"]) != "" || strings.TrimSpace(values["message_id"]) != "" {
			writeAPIError(w, http.StatusBadRequest, "MESSAGE_IDENTIFIER_INVALID")
			return messageActionTarget{}, false
		}
		inlineID, err := decodeBotAPIInlineMessageID(rawInlineID)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return messageActionTarget{}, false
		}
		return messageActionTarget{inline: &inlineID}, true
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return messageActionTarget{}, false
	}
	messageID := apiInt(values["message_id"], 0)
	if messageID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
		return messageActionTarget{}, false
	}
	return messageActionTarget{chatID: chatID, messageID: messageID}, true
}

func (h *handler) writeEditedMessage(w http.ResponseWriter, r *http.Request, botID int64, msg domain.Message) {
	users := []domain.User(nil)
	if self, err := h.gateway.BotAPISelf(r.Context(), botID); err == nil && self.ID != 0 {
		users = append(users, self)
	}
	h.writeAPIMessage(w, r, botID, msg, users)
}
