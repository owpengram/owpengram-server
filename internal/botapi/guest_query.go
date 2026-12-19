package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// wave5-guest: answerGuestQuery (Bot API 10.0) and the guest_message update.

// GuestQueryGatewayService answers guest queries.
type GuestQueryGatewayService interface {
	BotAPIAnswerGuestQuery(ctx context.Context, botID, queryID int64, result domain.BotInlineResult) (domain.BotInlineMessageID, error)
}

// answerGuestQuery posts the bot's answer to a guest_message and returns
// SentGuestMessage. Parameters are checked in Telegram's order: the query id
// must be present, the result must parse, then the query must be open.
func (h *handler) answerGuestQuery(w http.ResponseWriter, r *http.Request, botID int64) {
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	rawID := strings.TrimSpace(values["guest_query_id"])
	if rawID == "" {
		writeAPIError(w, http.StatusBadRequest, "QUERY_ID_INVALID")
		return
	}
	var object map[string]any
	if json.Unmarshal([]byte(values["result"]), &object) != nil || object["type"] == nil {
		writeAPIError(w, http.StatusBadRequest, "BOTAPI_GUEST_RESULT_INVALID")
		return
	}
	queryID, err := strconv.ParseInt(rawID, 10, 64)
	gateway, hasGateway := h.gateway.(GuestQueryGatewayService)
	if err != nil || queryID == 0 || !hasGateway {
		writeAPIError(w, http.StatusBadRequest, "QUERY_ID_INVALID")
		return
	}
	result, err := h.inlineResultForWebApp(r, botID, values["result"])
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, err := gateway.BotAPIAnswerGuestQuery(r.Context(), botID, queryID, result)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	encoded, ok := encodeBotAPIInlineMessageID(id)
	if !ok {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	writeAPIOK(w, map[string]any{"inline_message_id": encoded})
}

// apiGuestMessage is the guest_message update body: the calling message with
// guest_query_id.
func apiGuestMessage(event domain.UpdateEvent) map[string]any {
	q := event.BotAPIEvent.GuestQuery
	if q == nil || event.Message.ID <= 0 {
		return nil
	}
	out := apiMessageWithReply(event.Message, event.BotAPIReplyTo, event.Users, event.Channels)
	out["guest_query_id"] = strconv.FormatInt(q.QueryID, 10)
	return out
}
