package botapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// wave4-misc: Bot API 10.x methods of the "misc" area. Each gateway surface
// is optional: a gateway without it answers 404 "method not found".

// MiscChatGatewayService covers the chat moderation methods of the area.
type MiscChatGatewayService interface {
	BotAPIDeleteMessageReaction(ctx context.Context, botID, chatID int64, messageID int, userID, actorChatID int64) (bool, error)
	BotAPIDeleteAllMessageReactions(ctx context.Context, botID, chatID, userID, actorChatID int64) (bool, error)
	BotAPISetChatMemberTag(ctx context.Context, botID, chatID, userID int64, tag string) (bool, error)
}

// VerificationGatewayService covers verifyUser/verifyChat and their removal.
type VerificationGatewayService interface {
	BotAPISetVerification(ctx context.Context, botID, chatID int64, verify bool, description string) (bool, error)
}

func (h *handler) dispatchMisc(w http.ResponseWriter, r *http.Request, botID int64, method string) bool {
	switch method {
	case "deletemessagereaction", "deleteallmessagereactions", "setchatmembertag":
		h.miscChat(w, r, botID, method)
	case "verifyuser", "verifychat", "removeuserverification", "removechatverification":
		h.verification(w, r, botID, method)
	default:
		return h.dispatchMiscMore(w, r, botID, method)
	}
	return true
}

// miscValues parses the request; it answers the error itself and reports
// false.
func (h *handler) miscValues(w http.ResponseWriter, r *http.Request) (map[string]string, bool) {
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return nil, false
	}
	return values, true
}

func (h *handler) miscChatID(w http.ResponseWriter, r *http.Request, botID int64, raw string) (int64, bool) {
	if strings.TrimSpace(raw) == "" {
		writeAPIError(w, http.StatusBadRequest, "BOTAPI_CHAT_ID_EMPTY")
		return 0, false
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, raw)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return 0, false
	}
	return chatID, true
}

// miscUserID parses a required positive user_id (Client.cpp get_user_id).
func miscUserID(w http.ResponseWriter, raw string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id <= 0 {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return 0, false
	}
	return id, true
}

// miscOptionalID parses an optional integer id: absent or empty is 0.
func miscOptionalID(raw string) (int64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, true
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	return id, err == nil
}

func (h *handler) miscChat(w http.ResponseWriter, r *http.Request, botID int64, method string) {
	gateway, ok := h.gateway.(MiscChatGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	chatID, ok := h.miscChatID(w, r, botID, values["chat_id"])
	if !ok {
		return
	}
	reply := func(result bool, err error) {
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		writeAPIOK(w, result)
	}
	switch method {
	case "setchatmembertag":
		userID, ok := miscUserID(w, values["user_id"])
		if !ok {
			return
		}
		reply(gateway.BotAPISetChatMemberTag(r.Context(), botID, chatID, userID, values["tag"]))
	default:
		userID, okUser := miscOptionalID(values["user_id"])
		actorChatID, okChat := miscOptionalID(values["actor_chat_id"])
		if !okUser || userID < 0 {
			writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
			return
		}
		if !okChat {
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_ACTOR_CHAT_ID_INVALID")
			return
		}
		if userID == 0 && actorChatID == 0 {
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_REACTION_ACTOR_EMPTY")
			return
		}
		if method == "deleteallmessagereactions" {
			reply(gateway.BotAPIDeleteAllMessageReactions(r.Context(), botID, chatID, userID, actorChatID))
			return
		}
		messageID := apiInt(values["message_id"], 0)
		if messageID <= 0 {
			writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
			return
		}
		reply(gateway.BotAPIDeleteMessageReaction(r.Context(), botID, chatID, messageID, userID, actorChatID))
	}
}

// verification implements verifyUser, verifyChat, removeUserVerification and
// removeChatVerification. Only text_link entities are allowed in the
// description; the mark stores plain text, so a link keeps its text only.
func (h *handler) verification(w http.ResponseWriter, r *http.Request, botID int64, method string) {
	gateway, ok := h.gateway.(VerificationGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	var chatID int64
	switch method {
	case "verifyuser", "removeuserverification":
		if chatID, ok = miscUserID(w, values["user_id"]); !ok {
			return
		}
	default:
		if chatID, ok = h.miscChatID(w, r, botID, values["chat_id"]); !ok {
			return
		}
	}
	verify := method == "verifyuser" || method == "verifychat"
	description := ""
	if verify {
		text, entities, err := botAPIFormattedTextRaw(
			values["custom_description"], values["custom_description_parse_mode"], values["custom_description_entities"],
			domain.MaxCustomVerificationDescriptionLength, false,
		)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		_ = entities // the mark is plain text: links keep their text only
		description = text
	}
	result, err := gateway.BotAPISetVerification(r.Context(), botID, chatID, verify, description)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (h *handler) dispatchMiscMore(w http.ResponseWriter, r *http.Request, botID int64, method string) bool {
	switch method {
	case "getuserprofileaudios", "getchatsharethemebackdrops", "getuserpersonalchatmessages":
		h.miscProfile(w, r, botID, method)
	case "getusergifts", "getchatgifts", "getuniquegift":
		h.ownedGifts(w, r, botID, method)
	case "setchatstickerset", "deletechatstickerset":
		h.chatStickerSet(w, r, botID, method)
	case "setmysettings":
		h.setMySettings(w, r, botID)
	case "setpassportdataerrors":
		h.setPassportDataErrors(w, r, botID)
	case "answerchatjoinrequestquery", "sendchatjoinrequestwebapp": // wave5-joinq
		h.joinRequestQuery(w, r, botID, method)
	case "answerguestquery": // wave5-guest
		h.answerGuestQuery(w, r, botID)
		h.unofferedQuery(w, r, method)
	case "getmanagedbottoken", "replacemanagedbottoken", "getmanagedbotaccesssettings", "setmanagedbotaccesssettings":
		h.managedBot(w, r, botID, method) // wave5-managed
	default:
		return false
	}
	return true
}

// ChatStickerSetGatewayService covers setChatStickerSet and
// deleteChatStickerSet (an empty name).
type ChatStickerSetGatewayService interface {
	BotAPISetChatStickerSet(ctx context.Context, botID, chatID int64, name string) (bool, error)
}

func (h *handler) chatStickerSet(w http.ResponseWriter, r *http.Request, botID int64, method string) {
	gateway, ok := h.gateway.(ChatStickerSetGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	chatID, ok := h.miscChatID(w, r, botID, values["chat_id"])
	if !ok {
		return
	}
	name := ""
	if method == "setchatstickerset" {
		if name = strings.TrimSpace(values["sticker_set_name"]); name == "" {
			writeAPIError(w, http.StatusBadRequest, "STICKERSET_INVALID")
			return
		}
	}
	result, err := gateway.BotAPISetChatStickerSet(r.Context(), botID, chatID, name)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, result)
}
