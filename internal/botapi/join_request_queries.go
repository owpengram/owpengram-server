package botapi

import (
	"context"
	"net/http"
	"strings"
)

// wave5-joinq: answerChatJoinRequestQuery and sendChatJoinRequestWebApp.
// A guard bot gets chat_join_request with query_id and must answer within
// 10 seconds: a result, or a mini app to show the user first and a result
// once the user is done with it.

// JoinRequestQueryGatewayService covers the join request query methods.
type JoinRequestQueryGatewayService interface {
	BotAPIAnswerChatJoinRequestQuery(ctx context.Context, botID int64, queryID, result string) (bool, error)
	BotAPISendChatJoinRequestWebApp(ctx context.Context, botID int64, queryID, webAppURL string) (bool, error)
}

func (h *handler) joinRequestQuery(w http.ResponseWriter, r *http.Request, botID int64, method string) {
	gateway, ok := h.gateway.(JoinRequestQueryGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	queryID := strings.TrimSpace(values["chat_join_request_query_id"])
	if queryID == "" {
		writeAPIError(w, http.StatusBadRequest, "QUERY_ID_INVALID")
		return
	}
	var (
		result bool
		err    error
	)
	switch method {
	case "answerchatjoinrequestquery":
		answer := values["result"]
		switch answer {
		case "approve", "decline", "queue":
		default:
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_JOIN_REQUEST_RESULT_INVALID")
			return
		}
		result, err = gateway.BotAPIAnswerChatJoinRequestQuery(r.Context(), botID, queryID, answer)
	case "sendchatjoinrequestwebapp":
		webAppURL := strings.TrimSpace(values["web_app_url"])
		if !strings.HasPrefix(strings.ToLower(webAppURL), "https://") {
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_WEB_APP_URL_INVALID")
			return
		}
		result, err = gateway.BotAPISendChatJoinRequestWebApp(r.Context(), botID, queryID, webAppURL)
	}
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, result)
}
