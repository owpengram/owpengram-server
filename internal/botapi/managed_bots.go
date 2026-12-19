package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"telesrv/internal/domain"
)

// wave5-managed: managed bots (Bot API 9.6). A bot with can_manage_bots shows
// a request_managed_bot button (or a t.me/newbot link); the user creates a
// bot of their own that this bot manages. The manager then gets
// Update.managed_bot and a Message.managed_bot_created, and may read and
// replace the bot's token and choose who may use it.

// ManagedBotGatewayService covers getManagedBotToken, replaceManagedBotToken,
// getManagedBotAccessSettings and setManagedBotAccessSettings.
type ManagedBotGatewayService interface {
	BotAPIManagedBotToken(ctx context.Context, botID, userID int64, replace bool) (string, error)
	BotAPIManagedBotAccessSettings(ctx context.Context, botID, userID int64) (domain.BotAPIManagedBotAccessSettings, error)
	BotAPISetManagedBotAccessSettings(ctx context.Context, botID, userID int64, restricted bool, addedUserIDs []int64) (bool, error)
}

func (h *handler) managedBot(w http.ResponseWriter, r *http.Request, botID int64, method string) {
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	userID, ok := miscUserID(w, values["user_id"])
	if !ok {
		return
	}
	// Like Client.cpp: is_access_restricted is a plain flag (absent means
	// false) and added_user_ids is read only when access is restricted.
	restricted := apiBool(values["is_access_restricted"])
	var added []int64
	if method == "setmanagedbotaccesssettings" && restricted {
		if raw := strings.TrimSpace(values["added_user_ids"]); raw != "" {
			if json.Unmarshal([]byte(raw), &added) != nil || len(added) > domain.MaxManagedBotAccessUsers {
				writeAPIError(w, http.StatusBadRequest, "BOTAPI_ADDED_USER_IDS_INVALID")
				return
			}
			for _, id := range added {
				if id <= 0 {
					writeAPIError(w, http.StatusBadRequest, "BOTAPI_ADDED_USER_IDS_INVALID")
					return
				}
			}
		}
	}
	gateway, ok := h.gateway.(ManagedBotGatewayService)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "BOTAPI_NOT_MANAGED_BOT")
		return
	}
	ctx := r.Context()
	switch method {
	case "getmanagedbottoken", "replacemanagedbottoken":
		token, err := gateway.BotAPIManagedBotToken(ctx, botID, userID, method == "replacemanagedbottoken")
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		writeAPIOK(w, token)
	case "getmanagedbotaccesssettings":
		settings, err := gateway.BotAPIManagedBotAccessSettings(ctx, botID, userID)
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		writeAPIOK(w, apiBotAccessSettings(settings))
	case "setmanagedbotaccesssettings":
		result, err := gateway.BotAPISetManagedBotAccessSettings(ctx, botID, userID, restricted, added)
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		writeAPIOK(w, result)
	}
}

// apiBotAccessSettings is BotAccessSettings (Client.cpp JsonBotAccessSettings).
func apiBotAccessSettings(settings domain.BotAPIManagedBotAccessSettings) map[string]any {
	out := map[string]any{"is_access_restricted": settings.Restricted}
	if len(settings.Users) > 0 {
		users := make([]map[string]any, 0, len(settings.Users))
		for _, u := range settings.Users {
			users = append(users, apiUser(u))
		}
		out["added_users"] = users
	}
	return out
}

// apiManagedBotUpdated is Update.managed_bot (ManagedBotUpdated): user is the
// owner, bot the managed bot.
func apiManagedBotUpdated(event domain.BotAPIEvent, users map[int64]domain.User) map[string]any {
	if event.ManagedBot == nil {
		return nil
	}
	return map[string]any{
		"user": apiUser(apiKnownUser(users, event.ActorUserID)),
		"bot":  apiUser(apiManagedBotUser(users, event.ManagedBot.BotUserID)),
	}
}

// apiManagedBotCreated is Message.managed_bot_created (ManagedBotCreated).
func apiManagedBotCreated(botUserID int64, users map[int64]domain.User) map[string]any {
	if botUserID == 0 {
		return nil
	}
	return map[string]any{"managed_bot_created": map[string]any{"bot": apiUser(apiManagedBotUser(users, botUserID))}}
}

// apiManagedBotUser keeps is_bot on a bot the projection has no row for.
func apiManagedBotUser(users map[int64]domain.User, id int64) domain.User {
	u := apiKnownUser(users, id)
	u.Bot = true
	return u
}

// requestManagedBotButtonFromAPI parses KeyboardButtonRequestManagedBot
// (Client.cpp keyboardButtonTypeRequestManagedBot) into a
// requestPeerTypeCreateBot button.
func requestManagedBotButtonFromAPI(obj markupObject, item domain.MarkupButton) (domain.MarkupButton, error) {
	request, err := obj.requiredObject("request_managed_bot")
	if err != nil {
		return domain.MarkupButton{}, err
	}
	requestID, err := request.requiredInt("request_id")
	if err != nil {
		return domain.MarkupButton{}, err
	}
	name, err := request.optString("suggested_name")
	if err != nil {
		return domain.MarkupButton{}, err
	}
	username, err := request.optString("suggested_username")
	if err != nil {
		return domain.MarkupButton{}, err
	}
	item.Type, item.ButtonID, item.RequestPeerType = domain.MarkupButtonRequestPeer, int(requestID), domain.RequestPeerTypeCreateBot
	item.MaxQuantity = 1
	item.RequestPeerFilter = &domain.BotRequestPeerFilter{
		BotManaged:        true,
		SuggestedName:     strings.TrimSpace(name),
		SuggestedUsername: strings.TrimPrefix(strings.TrimSpace(username), "@"),
	}
	return item, nil
}
