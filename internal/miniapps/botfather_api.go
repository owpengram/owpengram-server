package miniapps

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// @BotFather mini app API, under /miniapps/api/botfather/:
//
//	GET  bots                    the caller's bots
//	POST bots                    create {name, username}
//	GET  username?username=...   is a bot username free
//	GET  bots/{id}               one bot: token, info, commands, settings
//	POST bots/{id}/revoke        new token
//	POST bots/{id}/info          {name?, about?, description?}
//	POST bots/{id}/commands      {commands: [{command, description}]}
//	POST bots/{id}/settings      {inline_placeholder?, inline_geo?, join_groups?, privacy?}
//	POST bots/{id}/menu-button   {type: default|commands|web_app, text, url}
//	POST bots/{id}/delete        {confirm: "<bot username>"}
//
// Every bots/{id} route first checks OwnsBot for the authenticated user, the
// same check the chat flow makes before it touches a bot.

type apiBot struct {
	ID       int64  `json:"id,string"`
	Name     string `json:"name"`
	Username string `json:"username"`
}

type apiCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

type apiMenuButton struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	URL  string `json:"url,omitempty"`
}

type apiMainApp struct {
	Title  string `json:"title"`
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

type apiBotDetails struct {
	apiBot
	About             string        `json:"about"`
	Description       string        `json:"description"`
	Token             string        `json:"token"`
	Link              string        `json:"link,omitempty"`
	BotAPIURL         string        `json:"bot_api_url,omitempty"`
	Commands          []apiCommand  `json:"commands"`
	InlinePlaceholder string        `json:"inline_placeholder"`
	InlineGeo         bool          `json:"inline_geo"`
	JoinGroups        bool          `json:"join_groups"`
	Privacy           bool          `json:"privacy"`
	MenuButton        apiMenuButton `json:"menu_button"`
	MainApp           *apiMainApp   `json:"main_app,omitempty"`
}

type apiLimits struct {
	Bots               int `json:"bots"`
	Name               int `json:"name"`
	About              int `json:"about"`
	Description        int `json:"description"`
	Commands           int `json:"commands"`
	CommandDescription int `json:"command_description"`
	InlinePlaceholder  int `json:"inline_placeholder"`
	MenuButtonText     int `json:"menu_button_text"`
	MenuButtonURL      int `json:"menu_button_url"`
}

func botLimits() apiLimits {
	return apiLimits{
		Bots:               domain.MaxBotsPerOwner,
		Name:               domain.MaxBotNameLength,
		About:              domain.MaxBotAboutLen,
		Description:        domain.MaxBotDescriptionLen,
		Commands:           domain.MaxBotCommands,
		CommandDescription: domain.MaxBotCommandDescriptionLen,
		InlinePlaceholder:  domain.MaxBotInlinePlaceholderLen,
		MenuButtonText:     domain.MaxBotMenuButtonTextLen,
		MenuButtonURL:      domain.MaxBotMenuButtonURLLen,
	}
}

func (h *Handler) serveBotFatherAPI(w http.ResponseWriter, r *http.Request, rest string) {
	user, ok := h.authenticate(w, r, domain.BotFatherUserID)
	if !ok {
		return
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	switch {
	case len(parts) == 1 && parts[0] == "bots":
		switch r.Method {
		case http.MethodGet:
			h.listBots(w, r, user)
		case http.MethodPost:
			h.createBot(w, r, user)
		default:
			methodNotAllowed(w, "GET, POST")
		}
	case len(parts) == 1 && parts[0] == "username":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		h.checkUsername(w, r, user)
	case len(parts) >= 2 && len(parts) <= 3 && parts[0] == "bots":
		botID, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || botID <= 0 {
			writeError(w, http.StatusNotFound, "BOT_NOT_FOUND", "That bot is no longer available.")
			return
		}
		h.serveBot(w, r, user, botID, strings.Join(parts[2:], "/"))
	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Not found.")
	}
}

func (h *Handler) listBots(w http.ResponseWriter, r *http.Request, user domain.User) {
	bots, err := h.cfg.BotFather.ListOwnedBots(r.Context(), user.ID)
	if err != nil {
		h.internalError(w, "list bots", err)
		return
	}
	out := make([]apiBot, 0, len(bots))
	for _, b := range bots {
		out = append(out, apiBot{ID: b.ID, Name: b.FirstName, Username: b.Username})
	}
	writeJSON(w, http.StatusOK, map[string]any{"bots": out, "limits": botLimits()})
}

func (h *Handler) checkUsername(w http.ResponseWriter, r *http.Request, user domain.User) {
	username := strings.TrimSpace(r.URL.Query().Get("username"))
	free, err := h.cfg.BotFather.CheckUsername(r.Context(), user.ID, username)
	switch {
	case errors.Is(err, domain.ErrBotUsernameInvalid):
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "USERNAME_INVALID", "message": usernameInvalidText})
	case err != nil:
		h.internalError(w, "check bot username", err)
	case !free:
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "USERNAME_OCCUPIED", "message": usernameOccupiedText})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

const (
	usernameInvalidText  = "Sorry, this username is invalid. A bot username must be 5-32 characters long, start with a letter, contain only Latin letters, digits and underscores, and end in 'bot' (e.g. tetris_bot)."
	usernameOccupiedText = "Sorry, this username is already taken. Please try something different."
)

func (h *Handler) createBot(w http.ResponseWriter, r *http.Request, user domain.User) {
	var req struct {
		Name     string `json:"name"`
		Username string `json:"username"`
	}
	if !decodeBody(w, r, &req) || !h.allowWrite(w, user.ID) {
		return
	}
	bot, token, err := h.cfg.BotFather.CreateBot(r.Context(), user.ID, req.Name, req.Username)
	switch {
	case errors.Is(err, domain.ErrBotNameInvalid):
		writeError(w, http.StatusBadRequest, "NAME_INVALID", "Sorry, the bot name must be 1-"+strconv.Itoa(domain.MaxBotNameLength)+" characters long. Please choose a different name.")
	case errors.Is(err, domain.ErrBotUsernameInvalid):
		writeError(w, http.StatusBadRequest, "USERNAME_INVALID", usernameInvalidText)
	case errors.Is(err, domain.ErrUsernameOccupied):
		writeError(w, http.StatusConflict, "USERNAME_OCCUPIED", usernameOccupiedText)
	case errors.Is(err, domain.ErrBotsTooMany):
		writeError(w, http.StatusConflict, "BOTS_TOO_MUCH", "That I cannot do. You have reached the limit of "+strconv.Itoa(domain.MaxBotsPerOwner)+" bots per account.")
	case err != nil:
		h.internalError(w, "create bot", err)
	default:
		h.cfg.Logger.Info("mini app: bot created", zap.Int64("owner_user_id", user.ID), zap.Int64("bot_user_id", bot.ID))
		writeJSON(w, http.StatusOK, map[string]any{
			"bot":   apiBot{ID: bot.ID, Name: bot.FirstName, Username: bot.Username},
			"token": token,
		})
	}
}

func (h *Handler) serveBot(w http.ResponseWriter, r *http.Request, user domain.User, botID int64, action string) {
	ctx := r.Context()
	owns, err := h.cfg.BotFather.OwnsBot(ctx, user.ID, botID)
	if err != nil {
		h.internalError(w, "owns bot", err)
		return
	}
	if !owns {
		writeError(w, http.StatusNotFound, "BOT_NOT_FOUND", "That bot is no longer available.")
		return
	}
	if action == "" {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		h.botDetails(w, r, user, botID)
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	switch action {
	case "revoke":
		if h.allowWrite(w, user.ID) {
			h.revokeToken(w, r, user, botID)
		}
	case "info":
		h.updateInfo(w, r, user, botID)
	case "commands":
		h.updateCommands(w, r, user, botID)
	case "settings":
		h.updateSettings(w, r, user, botID)
	case "menu-button":
		h.updateMenuButton(w, r, user, botID)
	case "delete":
		h.deleteBot(w, r, user, botID)
	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Not found.")
	}
}

func (h *Handler) botDetails(w http.ResponseWriter, r *http.Request, user domain.User, botID int64) {
	ctx := r.Context()
	var bot domain.User
	bots, err := h.cfg.BotFather.ListOwnedBots(ctx, user.ID)
	if err != nil {
		h.internalError(w, "list bots", err)
		return
	}
	for _, b := range bots {
		if b.ID == botID {
			bot = b
		}
	}
	profile, found, err := h.cfg.BotFather.BotInfo(ctx, botID)
	if err != nil {
		h.internalError(w, "bot info", err)
		return
	}
	if bot.ID == 0 || !found {
		writeError(w, http.StatusNotFound, "BOT_NOT_FOUND", "That bot is no longer available.")
		return
	}
	name, about, description, err := h.cfg.BotFather.GetBotInfo(ctx, botID)
	if err != nil {
		h.internalError(w, "get bot info", err)
		return
	}
	token, err := h.cfg.BotFather.ExportBotToken(ctx, user.ID, botID, false)
	if err != nil && !errors.Is(err, domain.ErrBotNotFound) {
		h.internalError(w, "export bot token", err)
		return
	}
	out := apiBotDetails{
		apiBot:            apiBot{ID: bot.ID, Name: name, Username: bot.Username},
		About:             about,
		Description:       description,
		Token:             token,
		BotAPIURL:         h.cfg.BotAPIURL,
		Commands:          make([]apiCommand, 0, len(profile.Commands)),
		InlinePlaceholder: profile.InlinePlaceholder,
		InlineGeo:         profile.InlineGeo,
		JoinGroups:        !profile.Nochats,
		Privacy:           !profile.ChatHistory,
		MenuButton:        menuButtonOut(profile.MenuButton),
	}
	if h.cfg.PublicBaseURL != "" && bot.Username != "" {
		out.Link = h.cfg.PublicBaseURL + "/" + bot.Username
	}
	for _, c := range profile.Commands {
		out.Commands = append(out.Commands, apiCommand{Command: c.Command, Description: c.Description})
	}
	if app, found, err := h.cfg.BotFather.GetMainBotApp(ctx, botID); err == nil && found {
		out.MainApp = &apiMainApp{Title: app.Title, URL: app.URL, Active: !app.Inactive}
	}
	writeJSON(w, http.StatusOK, map[string]any{"bot": out, "limits": botLimits()})
}

func menuButtonOut(b domain.BotMenuButton) apiMenuButton {
	switch b.Type {
	case domain.BotMenuButtonWebView:
		return apiMenuButton{Type: "web_app", Text: b.Text, URL: b.URL}
	case domain.BotMenuButtonCommands:
		return apiMenuButton{Type: "commands"}
	default:
		return apiMenuButton{Type: "default"}
	}
}

func (h *Handler) revokeToken(w http.ResponseWriter, r *http.Request, user domain.User, botID int64) {
	token, err := h.cfg.BotFather.RevokeBotToken(r.Context(), user.ID, botID)
	switch {
	case errors.Is(err, domain.ErrBotSessionsNotRevoked):
		// The secret is already rotated: hand out the new token, but say
		// honestly that old sessions may still be alive.
		writeJSON(w, http.StatusOK, map[string]any{
			"token":   token,
			"warning": "The old token can no longer log in, but sessions that are already logged in could not be terminated. Revoke again to make sure they are cut off.",
		})
	case errors.Is(err, domain.ErrBotNotFound):
		writeError(w, http.StatusNotFound, "BOT_NOT_FOUND", "That bot is no longer available.")
	case err != nil:
		h.internalError(w, "revoke bot token", err)
	default:
		h.cfg.Logger.Info("mini app: bot token revoked", zap.Int64("owner_user_id", user.ID), zap.Int64("bot_user_id", botID))
		writeJSON(w, http.StatusOK, map[string]any{"token": token})
	}
}

func (h *Handler) updateInfo(w http.ResponseWriter, r *http.Request, user domain.User, botID int64) {
	var req struct {
		Name        *string `json:"name"`
		About       *string `json:"about"`
		Description *string `json:"description"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	upd := domain.BotInfoUpdate{}
	if req.Name != nil {
		upd.SetName, upd.Name = true, *req.Name
	}
	if req.About != nil {
		upd.SetAbout, upd.About = true, strings.TrimSpace(*req.About)
	}
	if req.Description != nil {
		upd.SetDescription, upd.Description = true, strings.TrimSpace(*req.Description)
	}
	if !upd.SetName && !upd.SetAbout && !upd.SetDescription {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if !h.allowWrite(w, user.ID) {
		return
	}
	if _, err := h.cfg.BotFather.SetBotInfo(r.Context(), botID, upd); err != nil {
		if errors.Is(err, domain.ErrBotInfoInvalid) {
			writeError(w, http.StatusBadRequest, "INFO_INVALID", "Sorry, that is too long or empty. The name must be 1-"+
				strconv.Itoa(domain.MaxBotNameLength)+" characters, the about text up to "+strconv.Itoa(domain.MaxBotAboutLen)+
				" and the description up to "+strconv.Itoa(domain.MaxBotDescriptionLen)+".")
			return
		}
		h.internalError(w, "set bot info", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) updateCommands(w http.ResponseWriter, r *http.Request, user domain.User, botID int64) {
	var req struct {
		Commands []apiCommand `json:"commands"`
	}
	if !decodeBody(w, r, &req) || !h.allowWrite(w, user.ID) {
		return
	}
	ctx := r.Context()
	// Keep the ephemeral flag of commands the app does not show.
	ephemeral := map[string]bool{}
	if profile, found, err := h.cfg.BotFather.BotInfo(ctx, botID); err == nil && found {
		for _, c := range profile.Commands {
			ephemeral[c.Command] = c.Ephemeral
		}
	}
	commands := make([]domain.BotCommand, 0, len(req.Commands))
	for _, c := range req.Commands {
		name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c.Command), "/")))
		commands = append(commands, domain.BotCommand{Command: name, Description: c.Description, Ephemeral: ephemeral[name]})
	}
	if _, err := h.cfg.BotFather.SetBotCommands(ctx, botID, commands); err != nil {
		if errors.Is(err, domain.ErrBotCommandInvalid) {
			writeError(w, http.StatusBadRequest, "COMMANDS_INVALID", "Sorry, a command is invalid. Commands use 1-32 Latin letters, digits and underscores; each needs a description of up to "+
				strconv.Itoa(domain.MaxBotCommandDescriptionLen)+" characters; at most "+strconv.Itoa(domain.MaxBotCommands)+" commands.")
			return
		}
		h.internalError(w, "set bot commands", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) updateSettings(w http.ResponseWriter, r *http.Request, user domain.User, botID int64) {
	var req struct {
		InlinePlaceholder *string `json:"inline_placeholder"`
		InlineGeo         *bool   `json:"inline_geo"`
		JoinGroups        *bool   `json:"join_groups"`
		Privacy           *bool   `json:"privacy"`
	}
	if !decodeBody(w, r, &req) || !h.allowWrite(w, user.ID) {
		return
	}
	ctx := r.Context()
	if req.InlinePlaceholder != nil {
		if _, err := h.cfg.BotFather.SetInlinePlaceholder(ctx, botID, *req.InlinePlaceholder); err != nil {
			if errors.Is(err, domain.ErrBotInlinePlaceholderInvalid) {
				writeError(w, http.StatusBadRequest, "PLACEHOLDER_INVALID", "Sorry, inline placeholder must be at most "+strconv.Itoa(domain.MaxBotInlinePlaceholderLen)+" characters.")
				return
			}
			h.internalError(w, "set inline placeholder", err)
			return
		}
	}
	if req.InlineGeo != nil {
		if _, err := h.cfg.BotFather.SetInlineGeo(ctx, botID, *req.InlineGeo); err != nil {
			h.internalError(w, "set inline geo", err)
			return
		}
	}
	if req.JoinGroups != nil {
		if _, err := h.cfg.BotFather.SetJoinGroups(ctx, botID, *req.JoinGroups); err != nil {
			h.internalError(w, "set join groups", err)
			return
		}
	}
	if req.Privacy != nil {
		if _, err := h.cfg.BotFather.SetPrivacy(ctx, botID, *req.Privacy); err != nil {
			h.internalError(w, "set privacy", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) updateMenuButton(w http.ResponseWriter, r *http.Request, user domain.User, botID int64) {
	var req apiMenuButton
	if !decodeBody(w, r, &req) || !h.allowWrite(w, user.ID) {
		return
	}
	button := domain.BotMenuButton{}
	switch req.Type {
	case "default", "":
		button.Type = domain.BotMenuButtonDefault
	case "commands":
		button.Type = domain.BotMenuButtonCommands
	case "web_app":
		button = domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: req.Text, URL: req.URL}
	default:
		writeError(w, http.StatusBadRequest, "MENU_BUTTON_INVALID", "Unknown menu button type.")
		return
	}
	if _, err := h.cfg.BotFather.SetBotMenuButton(r.Context(), botID, button); err != nil {
		if errors.Is(err, domain.ErrBotMenuButtonInvalid) || errors.Is(err, domain.ErrBotAppInvalid) || errors.Is(err, domain.ErrBotAppShortNameInvalid) || errors.Is(err, domain.ErrBotAttachMenuInvalid) {
			writeError(w, http.StatusBadRequest, "MENU_BUTTON_INVALID", "The button needs a text of up to "+strconv.Itoa(domain.MaxBotMenuButtonTextLen)+
				" characters and an https:// URL.")
			return
		}
		h.internalError(w, "set menu button", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) deleteBot(w http.ResponseWriter, r *http.Request, user domain.User, botID int64) {
	var req struct {
		Confirm string `json:"confirm"`
	}
	if !decodeBody(w, r, &req) || !h.allowWrite(w, user.ID) {
		return
	}
	ctx := r.Context()
	// The app must echo the bot's username: a stray or replayed request can
	// never delete a bot by id alone.
	var username string
	if bots, err := h.cfg.BotFather.ListOwnedBots(ctx, user.ID); err == nil {
		for _, b := range bots {
			if b.ID == botID {
				username = b.Username
			}
		}
	}
	if username == "" || !strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(req.Confirm), "@"), username) {
		writeError(w, http.StatusBadRequest, "CONFIRM_REQUIRED", "Confirm the deletion with the bot's username.")
		return
	}
	_, err := h.cfg.BotFather.DeleteBot(ctx, botID)
	switch {
	case errors.Is(err, domain.ErrBotSessionsNotRevoked):
		writeError(w, http.StatusConflict, "SESSIONS_NOT_REVOKED", "I couldn't delete @"+username+" because I couldn't terminate the sessions it is already logged into. Nothing was deleted, please try again in a moment.")
	case errors.Is(err, domain.ErrBotDeletionUnsupported):
		writeError(w, http.StatusNotImplemented, "DELETE_UNSUPPORTED", "Sorry, deleting bots is not supported on this server.")
	case errors.Is(err, domain.ErrBotNotFound):
		writeError(w, http.StatusNotFound, "BOT_NOT_FOUND", "That bot is no longer available.")
	case err != nil:
		h.internalError(w, "delete bot", err)
	default:
		h.cfg.Logger.Info("mini app: bot deleted", zap.Int64("owner_user_id", user.ID), zap.Int64("bot_user_id", botID))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}
