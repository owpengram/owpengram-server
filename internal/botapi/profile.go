package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"telesrv/internal/domain"
)

// Bot API wave 2 "profile": setMyName / getMyName, setMyDescription /
// getMyDescription, setMyShortDescription / getMyShortDescription (each with
// language_code), setMyDefaultAdministratorRights /
// getMyDefaultAdministratorRights, setMyProfilePhoto / removeMyProfilePhoto,
// logOut and close.

// ProfileGatewayService carries the bot's own profile methods. Optional
// surface, reached by type assertion; a gateway without it answers 404.
type ProfileGatewayService interface {
	BotAPISetMyInfo(ctx context.Context, botID int64, langCode string, upd domain.BotInfoUpdate) error
	BotAPIGetMyInfo(ctx context.Context, botID int64, langCode string) (domain.BotDisplayInfo, error)
	BotAPISetMyDefaultAdminRights(ctx context.Context, botID int64, forChannels bool, rights domain.ChannelAdminRights) error
	BotAPIGetMyDefaultAdminRights(ctx context.Context, botID int64, forChannels bool) (domain.ChannelAdminRights, error)
	BotAPISetMyProfilePhoto(ctx context.Context, botID int64, animated bool, data []byte, mainFrameTimestamp float64) error
	BotAPIRemoveMyProfilePhoto(ctx context.Context, botID int64) error
}

// Bot API limits (setMyName 0-64, setMyDescription 0-512,
// setMyShortDescription 0-120 characters).
const (
	botAPIMaxNameLength             = domain.MaxBotNameLength
	botAPIMaxDescriptionLength      = domain.MaxBotDescriptionLen
	botAPIMaxShortDescriptionLength = domain.MaxBotAboutLen
)

type botInfoField int

const (
	botInfoName botInfoField = iota
	botInfoDescription
	botInfoShortDescription
)

func (h *handler) profileGateway(w http.ResponseWriter) (ProfileGatewayService, bool) {
	gateway, ok := h.gateway.(ProfileGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
	}
	return gateway, ok
}

// profileLangCode reads language_code: empty, or a two-letter ISO 639-1 code.
func profileLangCode(values map[string]string) (string, error) {
	lang, ok := domain.NormalizeBotCommandLangCode(values["language_code"])
	if !ok {
		return "", errors.New("LANG_CODE_INVALID")
	}
	return lang, nil
}

// setMyInfo implements setMyName, setMyDescription and setMyShortDescription.
// An empty (or absent) value removes the dedicated text of that language; for
// the default language it clears the description / short description, and
// leaves the name alone (a bot always has a name).
func (h *handler) setMyInfo(w http.ResponseWriter, r *http.Request, botID int64, field botInfoField) {
	gateway, ok := h.profileGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	lang, err := profileLangCode(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	var upd domain.BotInfoUpdate
	switch field {
	case botInfoName:
		name := strings.TrimSpace(values["name"])
		if utf8.RuneCountInString(name) > botAPIMaxNameLength {
			writeAPIError(w, http.StatusBadRequest, "BOT_NAME_TOO_LONG")
			return
		}
		if name == "" && lang == "" {
			writeAPIOK(w, true)
			return
		}
		upd.SetName, upd.Name = true, name
	case botInfoDescription:
		description := values["description"]
		if utf8.RuneCountInString(description) > botAPIMaxDescriptionLength {
			writeAPIError(w, http.StatusBadRequest, "BOT_DESCRIPTION_TOO_LONG")
			return
		}
		upd.SetDescription, upd.Description = true, description
	case botInfoShortDescription:
		about := values["short_description"]
		if utf8.RuneCountInString(about) > botAPIMaxShortDescriptionLength {
			writeAPIError(w, http.StatusBadRequest, "BOT_SHORT_DESCRIPTION_TOO_LONG")
			return
		}
		upd.SetAbout, upd.About = true, about
	}
	if err := gateway.BotAPISetMyInfo(r.Context(), botID, lang, upd); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

// getMyInfo implements getMyName ({"name"}), getMyDescription
// ({"description"}) and getMyShortDescription ({"short_description"}): the
// language's own text, or the default one when it has none.
func (h *handler) getMyInfo(w http.ResponseWriter, r *http.Request, botID int64, field botInfoField) {
	gateway, ok := h.profileGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	lang, err := profileLangCode(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	info, err := gateway.BotAPIGetMyInfo(r.Context(), botID, lang)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	switch field {
	case botInfoName:
		writeAPIOK(w, map[string]any{"name": info.Name})
	case botInfoDescription:
		writeAPIOK(w, map[string]any{"description": info.Description})
	default:
		writeAPIOK(w, map[string]any{"short_description": info.About})
	}
}

// botAPIAdminRightFields maps ChatAdministratorRights fields to the domain
// rights (Client.cpp get_chat_administrator_rights).
var botAPIAdminRightFields = []struct {
	name        string
	channelOnly bool
	field       func(*domain.ChannelAdminRights) *bool
}{
	{"is_anonymous", false, func(r *domain.ChannelAdminRights) *bool { return &r.Anonymous }},
	{"can_manage_chat", false, func(r *domain.ChannelAdminRights) *bool { return &r.ManageChat }},
	{"can_delete_messages", false, func(r *domain.ChannelAdminRights) *bool { return &r.DeleteMessages }},
	{"can_manage_video_chats", false, func(r *domain.ChannelAdminRights) *bool { return &r.ManageCall }},
	{"can_restrict_members", false, func(r *domain.ChannelAdminRights) *bool { return &r.BanUsers }},
	{"can_promote_members", false, func(r *domain.ChannelAdminRights) *bool { return &r.AddAdmins }},
	{"can_change_info", false, func(r *domain.ChannelAdminRights) *bool { return &r.ChangeInfo }},
	{"can_invite_users", false, func(r *domain.ChannelAdminRights) *bool { return &r.InviteUsers }},
	{"can_post_stories", false, func(r *domain.ChannelAdminRights) *bool { return &r.PostStories }},
	{"can_edit_stories", false, func(r *domain.ChannelAdminRights) *bool { return &r.EditStories }},
	{"can_delete_stories", false, func(r *domain.ChannelAdminRights) *bool { return &r.DeleteStories }},
	{"can_post_messages", true, func(r *domain.ChannelAdminRights) *bool { return &r.PostMessages }},
	{"can_edit_messages", true, func(r *domain.ChannelAdminRights) *bool { return &r.EditMessages }},
	{"can_pin_messages", false, func(r *domain.ChannelAdminRights) *bool { return &r.PinMessages }},
	{"can_manage_topics", false, func(r *domain.ChannelAdminRights) *bool { return &r.ManageTopics }},
	{"can_manage_direct_messages", true, func(r *domain.ChannelAdminRights) *bool { return &r.ManageDirectMessages }},
	{"can_manage_tags", false, func(r *domain.ChannelAdminRights) *bool { return &r.ManageRanks }},
}

// profileAdminRightsFromAPI parses a ChatAdministratorRights object. Unknown
// fields are ignored; any right other than is_anonymous implies
// can_manage_chat, as in Telegram.
func profileAdminRightsFromAPI(raw string) (domain.ChannelAdminRights, error) {
	var rights domain.ChannelAdminRights
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return rights, nil
	}
	obj, ok := markupObjectFrom([]byte(raw))
	if !ok {
		return rights, errors.New("Can't parse ChatAdministratorRights")
	}
	implied := false
	for _, item := range botAPIAdminRightFields {
		value, err := obj.optBool(item.name)
		if err != nil {
			return domain.ChannelAdminRights{}, errors.New("Can't parse ChatAdministratorRights")
		}
		*item.field(&rights) = value
		if value && item.name != "is_anonymous" {
			implied = true
		}
	}
	if implied {
		rights.ManageChat = true
	}
	return rights, nil
}

// apiProfileAdministratorRights writes ChatAdministratorRights with every
// field present (channel-only fields for channels only), as TDLib does.
func apiProfileAdministratorRights(rights domain.ChannelAdminRights, forChannels bool) map[string]any {
	out := make(map[string]any, len(botAPIAdminRightFields)+1)
	for _, item := range botAPIAdminRightFields {
		if item.channelOnly && !forChannels {
			continue
		}
		out[item.name] = *item.field(&rights)
	}
	// Deprecated alias Telegram still sends.
	out["can_manage_voice_chats"] = rights.ManageCall
	return out
}

func (h *handler) setMyDefaultAdministratorRights(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.profileGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	rights, err := profileAdminRightsFromAPI(values["rights"])
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := gateway.BotAPISetMyDefaultAdminRights(r.Context(), botID, apiBool(values["for_channels"]), rights); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) getMyDefaultAdministratorRights(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.profileGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	forChannels := apiBool(values["for_channels"])
	rights, err := gateway.BotAPIGetMyDefaultAdminRights(r.Context(), botID, forChannels)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, apiProfileAdministratorRights(rights, forChannels))
}

// setMyProfilePhoto implements setMyProfilePhoto. photo is an
// InputProfilePhoto: {"type":"static","photo":"attach://f"} or
// {"type":"animated","animation":"attach://f","main_frame_timestamp":1.5}.
// The file must be uploaded with the request (Client.cpp get_input_chat_photo).
func (h *handler) setMyProfilePhoto(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.profileGateway(w)
	if !ok {
		return
	}
	values, files, err := requestValuesWithFiles(r)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	animated, data, timestamp, err := profilePhotoFromAPI(values["photo"], files)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := gateway.BotAPISetMyProfilePhoto(r.Context(), botID, animated, data, timestamp); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func profilePhotoFromAPI(raw string, files map[string]uploadedFile) (animated bool, data []byte, timestamp float64, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false, nil, 0, errors.New("Photo isn't specified")
	}
	obj, ok := markupObjectFrom([]byte(raw))
	if !ok {
		return false, nil, 0, errors.New("Can't parse InputProfilePhoto JSON object")
	}
	kind, _ := obj.optString("type")
	field := ""
	switch kind {
	case "static":
		field = "photo"
	case "animated":
		field = "animation"
		animated = true
		if obj.has("main_frame_timestamp") {
			var value float64
			if json.Unmarshal(obj["main_frame_timestamp"], &value) != nil {
				text, _ := obj.optString("main_frame_timestamp")
				parsed, parseErr := strconv.ParseFloat(strings.TrimSpace(text), 64)
				if parseErr != nil {
					return false, nil, 0, errors.New("Field \"main_frame_timestamp\" must be of type Number")
				}
				value = parsed
			}
			timestamp = value
		}
	default:
		return false, nil, 0, errors.New("Invalid profile photo type specified")
	}
	ref, err := obj.optString(field)
	if err != nil || strings.TrimSpace(ref) == "" {
		if animated {
			return false, nil, 0, errors.New("Animation isn't specified")
		}
		return false, nil, 0, errors.New("Photo isn't specified")
	}
	name, isAttach := strings.CutPrefix(strings.TrimSpace(ref), "attach://")
	file, uploaded := files[name]
	if !isAttach || !uploaded || len(file.Bytes) == 0 {
		if animated {
			return false, nil, 0, errors.New("Animation must be uploaded as an InputFile")
		}
		return false, nil, 0, errors.New("Photo must be uploaded as an InputFile")
	}
	return animated, file.Bytes, timestamp, nil
}

func (h *handler) removeMyProfilePhoto(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.profileGateway(w)
	if !ok {
		return
	}
	if err := gateway.BotAPIRemoveMyProfilePhoto(r.Context(), botID); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

// logOut and close answer true. Telegram's logOut moves a bot off the cloud
// Bot API server (and close stops a local server instance, refusing with 429
// in the first 10 minutes after a launch); this server is the only Bot API
// server for its bots and keeps no per-bot instance, so there is nothing to
// log out of or close, and the bot keeps working afterwards.
func (h *handler) logOutOrClose(w http.ResponseWriter) {
	writeAPIOK(w, true)
}
