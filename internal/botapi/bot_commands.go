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

const maxBotAPICommands = 100

// ScopedBotSettingsService keeps commands per BotCommandScope and language
// and menu buttons per private chat (app/bots.Service implements it).
type ScopedBotSettingsService interface {
	SetScopedBotCommands(ctx context.Context, botUserID int64, scope domain.BotCommandScope, langCode string, commands []domain.BotCommand) error
	GetScopedBotCommands(ctx context.Context, botUserID int64, scope domain.BotCommandScope, langCode string) ([]domain.BotCommand, error)
	SetBotUserMenuButton(ctx context.Context, botUserID, userID int64, button domain.BotMenuButton) error
	GetBotUserMenuButton(ctx context.Context, botUserID, userID int64) (domain.BotMenuButton, bool, error)
}

// botCommandScopeFromAPI mirrors Client.cpp get_bot_command_scope: no scope
// is the default scope; chat scopes need chat_id, chat_member also user_id.
func botCommandScopeFromAPI(raw string) (domain.BotCommandScope, error) {
	return botCommandScopeFromAPIResolving(raw, nil)
}

// botCommandScopeFromAPIResolving is botCommandScopeFromAPI with a resolver
// for "@username" chat ids (wave2-profile).
func botCommandScopeFromAPIResolving(raw string, resolve scopeChatResolver) (domain.BotCommandScope, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return domain.BotCommandScope{Type: domain.BotCommandScopeDefault}, nil
	}
	obj, ok := markupObjectFrom([]byte(raw))
	if !ok {
		return domain.BotCommandScope{}, errors.New("BOT_COMMAND_SCOPE_INVALID")
	}
	scopeType, err := obj.requiredString("type")
	if err != nil {
		return domain.BotCommandScope{}, errors.New("BOT_COMMAND_SCOPE_INVALID")
	}
	scope := domain.BotCommandScope{Type: domain.BotCommandScopeType(scopeType)}
	switch scope.Type {
	case domain.BotCommandScopeDefault, domain.BotCommandScopeAllPrivateChats, domain.BotCommandScopeAllGroupChats, domain.BotCommandScopeAllChatAdministrators:
		return scope, nil
	case domain.BotCommandScopeChat, domain.BotCommandScopeChatAdministrators, domain.BotCommandScopeChatMember:
	default:
		return domain.BotCommandScope{}, errors.New("BOT_COMMAND_SCOPE_INVALID")
	}
	rawChatID, err := obj.requiredString("chat_id")
	if err != nil || strings.TrimSpace(rawChatID) == "" {
		return domain.BotCommandScope{}, errors.New("BOT_COMMAND_SCOPE_INVALID")
	}
	chatID, err := scopeChatID(rawChatID, resolve)
	if err != nil {
		return domain.BotCommandScope{}, err
	}
	peer, ok := botAPIChatPeer(chatID)
	if !ok {
		return domain.BotCommandScope{}, errors.New("CHAT_ID_INVALID")
	}
	scope.Peer = peer
	if scope.Type == domain.BotCommandScopeChatMember {
		rawUserID, err := obj.requiredString("user_id")
		if err != nil {
			return domain.BotCommandScope{}, errors.New("BOT_COMMAND_SCOPE_INVALID")
		}
		userID, err := strconv.ParseInt(strings.TrimSpace(rawUserID), 10, 64)
		if err != nil || userID <= 0 {
			return domain.BotCommandScope{}, errors.New("USER_ID_INVALID")
		}
		scope.UserID = userID
	}
	if !scope.Valid() {
		// chat_administrators and chat_member exist only in groups.
		return domain.BotCommandScope{}, errors.New("CHAT_ID_INVALID")
	}
	return scope, nil
}

// botAPIChatPeer turns a Bot API chat id into a peer: a positive id is a
// user's private chat, -100… is a supergroup or channel. Basic groups do not
// exist on this server.
func botAPIChatPeer(chatID int64) (domain.Peer, bool) {
	const channelBase = 1000000000000
	switch {
	case chatID > 0:
		return domain.Peer{Type: domain.PeerTypeUser, ID: chatID}, true
	case chatID < -channelBase:
		return domain.Peer{Type: domain.PeerTypeChannel, ID: -chatID - channelBase}, true
	default:
		return domain.Peer{}, false
	}
}

type botCommandTarget struct {
	scope domain.BotCommandScope
	lang  string
}

func botCommandTargetFromAPI(values map[string]string, resolve scopeChatResolver) (botCommandTarget, error) {
	scope, err := botCommandScopeFromAPIResolving(values["scope"], resolve)
	if err != nil {
		return botCommandTarget{}, err
	}
	lang, ok := domain.NormalizeBotCommandLangCode(values["language_code"])
	if !ok {
		return botCommandTarget{}, errors.New("LANG_CODE_INVALID")
	}
	return botCommandTarget{scope: scope, lang: lang}, nil
}

func (t botCommandTarget) isDefault() bool {
	return t.scope.IsDefault() && t.lang == ""
}

// scopedBots returns the per-scope service, or the error to report when the
// request needs one and it is missing.
func (h *handler) scopedBots() (ScopedBotSettingsService, bool) {
	scoped, ok := h.bots.(ScopedBotSettingsService)
	return scoped, ok
}

func botCommandErrorDescription(err error) string {
	switch {
	case errors.Is(err, domain.ErrBotCommandInvalid):
		return "BOT_COMMAND_INVALID"
	case errors.Is(err, domain.ErrBotCommandScopeInvalid):
		return "BOT_COMMAND_SCOPE_INVALID"
	case errors.Is(err, domain.ErrBotCommandLangCodeInvalid):
		return "LANG_CODE_INVALID"
	case errors.Is(err, domain.ErrBotScopedSettingsUnsupported):
		return "BOT_COMMAND_SCOPE_UNSUPPORTED"
	default:
		return apiErrorDescription(err)
	}
}

func (h *handler) setMyCommands(w http.ResponseWriter, r *http.Request, botID int64) {
	values, err := requestValues(r)
	if err != nil || h.bots == nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	target, err := botCommandTargetFromAPI(values, h.scopeChatResolver(r.Context(), botID))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	var input []struct {
		Command     string `json:"command"`
		Description string `json:"description"`
		IsEphemeral bool   `json:"is_ephemeral"`
	}
	if json.Unmarshal([]byte(values["commands"]), &input) != nil || len(input) > maxBotAPICommands {
		writeAPIError(w, http.StatusBadRequest, "BOT_COMMAND_INVALID")
		return
	}
	commands := make([]domain.BotCommand, 0, len(input))
	for _, command := range input {
		commands = append(commands, domain.BotCommand{
			Command: command.Command, Description: command.Description, Ephemeral: command.IsEphemeral,
		})
	}
	if target.isDefault() {
		if _, err := h.bots.SetBotCommands(r.Context(), botID, commands); err != nil {
			writeAPIError(w, http.StatusBadRequest, botCommandErrorDescription(err))
			return
		}
		writeAPIOK(w, true)
		return
	}
	scoped, ok := h.scopedBots()
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "BOT_COMMAND_SCOPE_UNSUPPORTED")
		return
	}
	if err := scoped.SetScopedBotCommands(r.Context(), botID, target.scope, target.lang, commands); err != nil {
		writeAPIError(w, http.StatusBadRequest, botCommandErrorDescription(err))
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) deleteMyCommands(w http.ResponseWriter, r *http.Request, botID int64) {
	values, err := requestValues(r)
	if err != nil || h.bots == nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	target, err := botCommandTargetFromAPI(values, h.scopeChatResolver(r.Context(), botID))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if target.isDefault() {
		if _, err := h.bots.SetBotCommands(r.Context(), botID, nil); err != nil {
			writeAPIError(w, http.StatusBadRequest, botCommandErrorDescription(err))
			return
		}
		writeAPIOK(w, true)
		return
	}
	scoped, ok := h.scopedBots()
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "BOT_COMMAND_SCOPE_UNSUPPORTED")
		return
	}
	if err := scoped.SetScopedBotCommands(r.Context(), botID, target.scope, target.lang, nil); err != nil {
		writeAPIError(w, http.StatusBadRequest, botCommandErrorDescription(err))
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) getMyCommands(w http.ResponseWriter, r *http.Request, botID int64) {
	values, err := requestValues(r)
	if err != nil || h.bots == nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	target, err := botCommandTargetFromAPI(values, h.scopeChatResolver(r.Context(), botID))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	var commands []domain.BotCommand
	if target.isDefault() {
		commands, err = h.bots.GetBotCommands(r.Context(), botID)
	} else if scoped, ok := h.scopedBots(); ok {
		commands, err = scoped.GetScopedBotCommands(r.Context(), botID, target.scope, target.lang)
	} else {
		err = domain.ErrBotScopedSettingsUnsupported
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, botCommandErrorDescription(err))
		return
	}
	out := make([]map[string]any, 0, len(commands))
	for _, command := range commands {
		item := map[string]any{"command": command.Command, "description": command.Description}
		if command.Ephemeral {
			item["is_ephemeral"] = true
		}
		out = append(out, item)
	}
	writeAPIOK(w, out)
}

// menuButtonChatFromAPI reads the optional chat_id of setChatMenuButton /
// getChatMenuButton: it must be a user's private chat (Client.cpp get_user_id).
func menuButtonChatFromAPI(values map[string]string) (int64, bool, error) {
	raw := strings.TrimSpace(values["chat_id"])
	if raw == "" {
		return 0, false, nil
	}
	userID, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || userID <= 0 {
		return 0, true, errors.New("CHAT_ID_INVALID")
	}
	return userID, true, nil
}

func (h *handler) setChatMenuButton(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.bots == nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	button, err := menuButtonFromAPI(values["menu_button"])
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BUTTON_INVALID")
		return
	}
	userID, perChat, err := menuButtonChatFromAPI(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if perChat {
		scoped, ok := h.scopedBots()
		if !ok {
			writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
			return
		}
		if err := scoped.SetBotUserMenuButton(r.Context(), botID, userID, button); err != nil {
			writeAPIError(w, http.StatusBadRequest, "BUTTON_INVALID")
			return
		}
		writeAPIOK(w, true)
		return
	}
	if _, err := h.bots.SetBotMenuButton(r.Context(), botID, button); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BUTTON_INVALID")
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) getChatMenuButton(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.bots == nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	userID, perChat, err := menuButtonChatFromAPI(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if perChat {
		button := domain.BotMenuButton{Type: domain.BotMenuButtonDefault}
		if scoped, ok := h.scopedBots(); ok {
			stored, found, err := scoped.GetBotUserMenuButton(r.Context(), botID, userID)
			if err != nil {
				writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
				return
			}
			if found {
				button = stored
			}
		}
		// No button for this chat: "default", i.e. the bot-wide one applies.
		writeAPIOK(w, apiMenuButton(button))
		return
	}
	button, err := h.bots.GetBotMenuButton(r.Context(), botID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	writeAPIOK(w, apiMenuButton(button))
}
