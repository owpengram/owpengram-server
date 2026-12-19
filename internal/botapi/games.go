package botapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// wave3-games: sendGame, setGameScore, getGameHighScores and the Game
// object of Message.game.

// GamesGatewayService is the gateway part of bot games.
type GamesGatewayService interface {
	BotAPISendGame(ctx context.Context, botID, chatID int64, shortName string, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error)
	// BotAPISetGameScore returns the bot's copy of a direct game message;
	// for an inline message it returns a zero message.
	BotAPISetGameScore(ctx context.Context, botID, userID int64, score int, force, disableEditMessage bool, chatID int64, messageID int, inlineMessageID *domain.BotInlineMessageID) (domain.Message, error)
	BotAPIGetGameHighScores(ctx context.Context, botID, userID, chatID int64, messageID int, inlineMessageID *domain.BotInlineMessageID) ([]domain.GameHighScore, []domain.User, error)
}

func (h *handler) gamesGateway(w http.ResponseWriter) (GamesGatewayService, bool) {
	gateway, ok := h.gateway.(GamesGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
	}
	return gateway, ok
}

// sendGame sends a game of the bot (BotFather /newgame) to a private chat or
// a group. Without reply_markup the message gets one "Play" button.
func (h *handler) sendGame(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gamesGateway(w)
	if !ok {
		return
	}
	values, _, chatID, ok := h.msgsSendPrelude(w, r, botID, false)
	if !ok {
		return
	}
	shortName := strings.TrimSpace(values["game_short_name"])
	if shortName == "" {
		writeAPIError(w, http.StatusBadRequest, "GAME_SHORT_NAME_INVALID")
		return
	}
	markup, err := optionalReplyMarkup(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if markup != nil && markup.Kind() != domain.MessageReplyMarkupInline {
		writeAPIError(w, http.StatusBadRequest, "REPLY_MARKUP_GAME_EMPTY")
		return
	}
	opts, err := parseSendOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts.InvertMedia, opts.Spoiler, opts.LinkPreview = false, false, domain.BotAPILinkPreviewOptions{}
	msg, err := gateway.BotAPISendGame(r.Context(), botID, chatID, shortName, markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

// setGameScore sets a user's score. The edited Message comes back for a
// direct message, True for an inline one.
func (h *handler) setGameScore(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gamesGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	userID, ok := gameUserID(w, values)
	if !ok {
		return
	}
	score, err := strconv.ParseInt(strings.TrimSpace(values["score"]), 10, 64)
	if err != nil || score < 0 || score > domain.MaxGameScore {
		writeAPIError(w, http.StatusBadRequest, "SCORE_INVALID")
		return
	}
	target, ok := h.messageActionTarget(w, r, botID, values)
	if !ok {
		return
	}
	msg, err := gateway.BotAPISetGameScore(r.Context(), botID, userID, int(score),
		apiBool(values["force"]), apiBool(values["disable_edit_message"]), target.chatID, target.messageID, target.inline)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	if target.inline != nil {
		writeAPIOK(w, true)
		return
	}
	h.writeEditedMessage(w, r, botID, msg)
}

// getGameHighScores returns the user and neighbours plus the top scores.
func (h *handler) getGameHighScores(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gamesGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	userID, ok := gameUserID(w, values)
	if !ok {
		return
	}
	target, ok := h.messageActionTarget(w, r, botID, values)
	if !ok {
		return
	}
	rows, users, err := gateway.BotAPIGetGameHighScores(r.Context(), botID, userID, target.chatID, target.messageID, target.inline)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, apiGameHighScores(rows, users))
}

func gameUserID(w http.ResponseWriter, values map[string]string) (int64, bool) {
	userID, err := strconv.ParseInt(strings.TrimSpace(values["user_id"]), 10, 64)
	if err != nil || userID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return 0, false
	}
	return userID, true
}

// apiGameHighScores projects GameHighScore objects.
func apiGameHighScores(rows []domain.GameHighScore, users []domain.User) []map[string]any {
	byID := make(map[int64]domain.User, len(users))
	for _, u := range users {
		byID[u.ID] = u
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		user := byID[row.UserID]
		if user.ID == 0 {
			user = domain.User{ID: row.UserID}
		}
		out = append(out, map[string]any{"position": row.Position, "user": apiUser(user), "score": row.Score})
	}
	return out
}

// apiGameMedia projects Message.game. The message text, if any, becomes
// Game.text in apiMessage.
func apiGameMedia(media *domain.MessageMedia) map[string]any {
	if !media.IsGame() {
		return nil
	}
	game := media.Game
	out := map[string]any{"title": game.Title, "description": game.Description}
	if game.Photo != nil {
		out["photo"] = apiPhotoSizes(*game.Photo)
	} else {
		out["photo"] = []map[string]any{}
	}
	if game.Document != nil {
		out["animation"] = apiGameAnimation(*game.Document)
	}
	return map[string]any{"game": out}
}

// apiGameAnimation is the Animation object of a game's demo GIF or MP4.
func apiGameAnimation(doc domain.Document) map[string]any {
	if projected, ok := apiDocumentMedia(doc)["animation"].(map[string]any); ok {
		return projected
	}
	out := apiDocument(doc)
	width, height, duration := 0, 0, 0
	for _, attribute := range doc.Attributes {
		switch attribute.Kind {
		case domain.DocAttrVideo:
			width, height, duration = attribute.W, attribute.H, int(attribute.Duration)
		case domain.DocAttrImageSize:
			if width == 0 && height == 0 {
				width, height = attribute.W, attribute.H
			}
		}
	}
	out["width"], out["height"], out["duration"] = width, height, duration
	return out
}
