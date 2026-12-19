package botapi

import (
	"encoding/json"
	"net/http"
	"strings"
)

// wave4-misc: methods for features this server does not offer yet. They check
// their parameters like Telegram and then answer exactly what Telegram
// answers when there is nothing to act on:
//
//   - wave5-joinq and wave5-guest: join request queries and guest queries are
//     real now (join_request_queries.go, guest_query.go); nothing is left on
//     unofferedQuery.
//
// wave5-managed: the managed bot methods live in managed_bots.go.

func (h *handler) unofferedQuery(w http.ResponseWriter, r *http.Request, method string) {
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	idKey := "chat_join_request_query_id"
	if method == "answerguestquery" {
		idKey = "guest_query_id"
	}
	if strings.TrimSpace(values[idKey]) == "" {
		writeAPIError(w, http.StatusBadRequest, "QUERY_ID_INVALID")
		return
	}
	switch method {
	case "answerchatjoinrequestquery":
		switch values["result"] {
		case "approve", "decline", "queue":
		default:
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_JOIN_REQUEST_RESULT_INVALID")
			return
		}
	case "sendchatjoinrequestwebapp":
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(values["web_app_url"])), "https://") {
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_WEB_APP_URL_INVALID")
			return
		}
	case "answerguestquery":
		var result map[string]any
		if json.Unmarshal([]byte(values["result"]), &result) != nil || result["type"] == nil {
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_GUEST_RESULT_INVALID")
			return
		}
	}
	writeAPIError(w, http.StatusBadRequest, "QUERY_ID_INVALID")
}
