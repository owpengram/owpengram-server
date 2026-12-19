package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// wave4-misc: setMySettings and setPassportDataErrors.

// MySettingsGatewayService covers setMySettings.
type MySettingsGatewayService interface {
	BotAPISetMySettings(ctx context.Context, botID int64, settings domain.BotAPIMySettings) (bool, error)
}

// botAPIUnsupportedSettings are setMySettings switches for features this
// server does not have. Turning one off is accepted (it is off); turning it
// on is refused rather than silently ignored.
var botAPIUnsupportedSettings = map[string]string{
	"can_connect_to_business":       "BOTAPI_SETTING_BUSINESS_UNSUPPORTED",
	"has_topics_enabled":            "BOTAPI_SETTING_TOPICS_UNSUPPORTED",
	"allows_users_to_create_topics": "BOTAPI_SETTING_TOPICS_UNSUPPORTED",
	"has_topic_sidebar":             "BOTAPI_SETTING_TOPICS_UNSUPPORTED",
	"can_communicate_with_bots":     "BOTAPI_SETTING_BOT_TO_BOT_UNSUPPORTED",
}

func miscOptionalBool(values map[string]string, key string) *bool {
	raw, ok := values[key]
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	v := apiBool(raw)
	return &v
}

func (h *handler) setMySettings(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(MySettingsGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	for _, key := range []string{
		"can_connect_to_business", // wave5-joinq, wave5-guest, wave5-managed: join request queries, guest queries and can_manage_bots are supported
		"has_topics_enabled", "allows_users_to_create_topics", "has_topic_sidebar", "can_communicate_with_bots",
	} {
		if v := miscOptionalBool(values, key); v != nil && *v {
			writeAPIError(w, http.StatusBadRequest, botAPIUnsupportedSettings[key])
			return
		}
	}
	switch mode := strings.TrimSpace(values["callback_query_mode"]); mode {
	case "", "default":
	case "auto", "inline":
		writeAPIError(w, http.StatusBadRequest, "BOTAPI_CALLBACK_QUERY_MODE_UNSUPPORTED")
		return
	default:
		writeAPIError(w, http.StatusBadRequest, "BOTAPI_CALLBACK_QUERY_MODE_INVALID")
		return
	}
	settings := domain.BotAPIMySettings{
		SupportsInlineQueries:    miscOptionalBool(values, "supports_inline_queries"),
		NeedsInlineQueryLocation: miscOptionalBool(values, "needs_inline_query_location"),
		CanJoinGroups:            miscOptionalBool(values, "can_join_groups"),
		CanReadAllGroupMessages:  miscOptionalBool(values, "can_read_all_group_messages"),
		// wave5-joinq
		SupportsJoinRequestQueries: miscOptionalBool(values, "supports_join_request_queries"),
		SupportsGuestQueries:       miscOptionalBool(values, "supports_guest_queries"), // wave5-guest
		CanManageBots:              miscOptionalBool(values, "can_manage_bots"),        // wave5-managed
	}
	if raw, ok := values["inline_query_placeholder"]; ok {
		settings.InlineQueryPlaceholder = &raw
	}
	if raw := strings.TrimSpace(values["inline_feedback_share_denominator"]); raw != "" {
		d, err := strconv.Atoi(raw)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_INLINE_FEEDBACK_DENOMINATOR_INVALID")
			return
		}
		settings.InlineFeedbackShareDenominator = &d
	}
	result, err := gateway.BotAPISetMySettings(r.Context(), botID, settings)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, result)
}

// setPassportDataErrors: this server has no Telegram Passport, so no user
// ever shared passport data with a bot. The parameters are checked like
// Telegram does and the call is refused the way Telegram refuses it for a
// user that never sent passport data to the bot.
func (h *handler) setPassportDataErrors(w http.ResponseWriter, r *http.Request, botID int64) {
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	if _, ok := miscUserID(w, values["user_id"]); !ok {
		return
	}
	raw := strings.TrimSpace(values["errors"])
	var list []map[string]any
	if raw == "" || json.Unmarshal([]byte(raw), &list) != nil {
		writeAPIError(w, http.StatusBadRequest, "BOTAPI_PASSPORT_ERRORS_INVALID")
		return
	}
	writeAPIError(w, http.StatusBadRequest, "BOTAPI_PASSPORT_DATA_MISSING")
}
