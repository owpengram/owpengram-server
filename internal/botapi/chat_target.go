package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// ChatUsernameResolver resolves a "@username" chat_id. Optional surface: a
// gateway without it accepts numeric chat ids only.
type ChatUsernameResolver interface {
	BotAPIResolveChatUsername(ctx context.Context, botID int64, username string) (int64, error)
}

// DeleteMessagesGatewayService carries Bot API deleteMessages.
type DeleteMessagesGatewayService interface {
	BotAPIDeleteMessages(ctx context.Context, botID, chatID int64, messageIDs []int) (bool, error)
}

// InlineMessageActionGatewayService carries editMessageCaption and
// editMessageReplyMarkup for messages identified by inline_message_id.
type InlineMessageActionGatewayService interface {
	BotAPIEditInlineMessageCaption(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, caption string, entities []domain.MessageEntity, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (bool, error)
	BotAPIEditInlineMessageReplyMarkup(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, replyMarkup *domain.MessageReplyMarkup) (bool, error)
}

// resolveChatID reads a Bot API chat_id ("Integer or String"): a numeric id
// (user id, or -100… for a supergroup/channel) or "@username" of a public
// supergroup, channel or bot (Client.cpp check_chat: searchPublicChat). Any
// failure is CHAT_ID_INVALID ("chat not found").
func (h *handler) resolveChatID(ctx context.Context, botID int64, raw string) (int64, bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "@") {
		resolver, ok := h.gateway.(ChatUsernameResolver)
		if !ok || len(raw) < 2 {
			return 0, false
		}
		chatID, err := resolver.BotAPIResolveChatUsername(ctx, botID, raw[1:])
		return chatID, err == nil && chatID != 0
	}
	return parsePositiveOrNegativeID(raw)
}

// resolveOptionalChatID is resolveChatID for an optional chat_id: absent is 0.
func (h *handler) resolveOptionalChatID(ctx context.Context, botID int64, raw string) (int64, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, nil
	}
	chatID, ok := h.resolveChatID(ctx, botID, raw)
	if !ok {
		return 0, errors.New("CHAT_ID_INVALID")
	}
	return chatID, nil
}

// botAPIForbiddenCodes are the gateway error codes Telegram answers with
// HTTP 403 "Forbidden: ..." instead of 400 (Client.cpp check_chat_access and
// fail_query_with_error).
var botAPIForbiddenCodes = map[string]struct{}{
	"USER_IS_BLOCKED":        {}, // bot was blocked by the user
	"BOT_CANT_INITIATE":      {}, // bot can't initiate conversation with a user
	"USER_IS_BOT":            {}, // bot can't send messages to bots
	"INPUT_USER_DEACTIVATED": {}, // user is deactivated
	"BOT_KICKED":             {}, // bot was kicked from the supergroup/channel chat
	"BOT_NOT_MEMBER":         {}, // bot is not a member of the supergroup/channel chat
}

// apiErrorStatus is the HTTP status for a gateway error code.
func apiErrorStatus(code string) int {
	if _, forbidden := botAPIForbiddenCodes[code]; forbidden {
		return http.StatusForbidden
	}
	return http.StatusBadRequest
}

// writeGatewayError answers a gateway error with its code and the status
// Telegram uses for it (403 for the Forbidden family, 400 otherwise).
func writeGatewayError(w http.ResponseWriter, err error) {
	code := apiErrorDescription(err)
	writeAPIError(w, apiErrorStatus(code), code)
}

// deleteMessages implements Bot API deleteMessages: 1-100 message ids in one
// chat; ids that are not found are skipped.
func (h *handler) deleteMessages(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(DeleteMessagesGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return
	}
	ids, err := botAPIMessageIDs(values["message_ids"], 100)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	deleted, err := gateway.BotAPIDeleteMessages(r.Context(), botID, chatID, ids)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, deleted)
}

// botAPIMessageIDs parses a JSON array of message ids the way Client.cpp
// get_message_ids does: numbers or numeric strings, all positive, at most max.
// An empty array is valid and deletes nothing.
func botAPIMessageIDs(raw string, max int) ([]int, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("MESSAGE_IDS_INVALID")
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &items); err != nil || len(items) > max {
		return nil, errors.New("MESSAGE_IDS_INVALID")
	}
	ids := make([]int, 0, len(items))
	for _, item := range items {
		text := strings.TrimSpace(string(item))
		if unquoted, err := strconv.Unquote(text); err == nil {
			text = strings.TrimSpace(unquoted)
		}
		id, err := strconv.ParseInt(text, 10, 32)
		if err != nil || id <= 0 {
			return nil, errors.New("MESSAGE_IDS_INVALID")
		}
		ids = append(ids, int(id))
	}
	return ids, nil
}
