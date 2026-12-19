package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/rpc"
)

// wave3-games handler tests.

var _ GamesGatewayService = (*rpc.Router)(nil)

type gamesFakeGateway struct {
	*fakeBotAPIGateway

	method     string
	chatID     int64
	messageID  int
	userID     int64
	shortName  string
	score      int
	force      bool
	noEdit     bool
	inlineID   *domain.BotInlineMessageID
	markup     *domain.MessageReplyMarkup
	opts       domain.BotAPISendOptions
	scores     []domain.GameHighScore
	scoreUsers []domain.User
	err        error
}

func gameTestMessage() domain.Message {
	return domain.Message{
		ID: 9, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}, From: domain.Peer{Type: domain.PeerTypeUser, ID: 1001}, Out: true,
		Body:        "1. Ann — 5",
		Entities:    []domain.MessageEntity{{Type: domain.MessageEntityBold, Offset: 0, Length: 2}},
		Media:       &domain.MessageMedia{Kind: domain.MessageMediaKindGame, Game: &domain.MessageGame{ID: 3, ShortName: "lumber", Title: "Lumberjack", Description: "Chop", Photo: &domain.Photo{ID: 8600, AccessHash: 1, DCID: 2, Sizes: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "x", W: 640, H: 360, Size: 3}}}}},
		ReplyMarkup: domain.GameReplyMarkup("Lumberjack"),
	}
}

func (f *gamesFakeGateway) BotAPISendGame(_ context.Context, _ int64, chatID int64, shortName string, markup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	f.method, f.chatID, f.shortName, f.markup, f.opts = "sendgame", chatID, shortName, markup, opts
	return gameTestMessage(), f.err
}

func (f *gamesFakeGateway) BotAPISetGameScore(_ context.Context, _ int64, userID int64, score int, force, noEdit bool, chatID int64, messageID int, inline *domain.BotInlineMessageID) (domain.Message, error) {
	f.method, f.userID, f.score, f.force, f.noEdit, f.chatID, f.messageID, f.inlineID = "setscore", userID, score, force, noEdit, chatID, messageID, inline
	if inline != nil {
		return domain.Message{}, f.err
	}
	return gameTestMessage(), f.err
}

func (f *gamesFakeGateway) BotAPIGetGameHighScores(_ context.Context, _ int64, userID, chatID int64, messageID int, inline *domain.BotInlineMessageID) ([]domain.GameHighScore, []domain.User, error) {
	f.method, f.userID, f.chatID, f.messageID, f.inlineID = "highscores", userID, chatID, messageID, inline
	return f.scores, f.scoreUsers, f.err
}

func newGamesTestHandler() (*fakeBotAPIBots, *gamesFakeGateway, http.Handler) {
	bots, base, _ := newSendOptionsTestHandler()
	gateway := &gamesFakeGateway{fakeBotAPIGateway: base}
	return bots, gateway, (&handler{bots: bots, gateway: gateway}).routes()
}

func TestSendGameProjectsGame(t *testing.T) {
	bots, gateway, h := newGamesTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "sendGame", `{"chat_id":2001,"game_short_name":"lumber","disable_notification":true}`)
	resp := decodeMsgsResponse(t, rec)
	var msg map[string]any
	_ = json.Unmarshal(resp.Result, &msg)
	game, _ := msg["game"].(map[string]any)
	if !resp.OK || gateway.method != "sendgame" || gateway.shortName != "lumber" || gateway.markup != nil || !gateway.opts.Silent {
		t.Fatalf("resp=%s gateway=%+v", rec.Body.String(), gateway)
	}
	if game["title"] != "Lumberjack" || game["description"] != "Chop" || game["text"] != "1. Ann — 5" || game["text_entities"] == nil {
		t.Fatalf("game = %v", game)
	}
	if photos, _ := game["photo"].([]any); len(photos) == 0 {
		t.Fatalf("game photo = %v", game["photo"])
	}
	if _, ok := msg["text"]; ok {
		t.Fatalf("game text leaked into Message.text: %v", msg)
	}
	markup, _ := msg["reply_markup"].(map[string]any)
	rows, _ := markup["inline_keyboard"].([]any)
	first, _ := rows[0].([]any)[0].(map[string]any)
	if _, ok := first["callback_game"]; !ok || first["text"] != "Play Lumberjack" {
		t.Fatalf("game button = %v", first)
	}

	rec = performBotAPIRequest(t, h, bots.profile, "sendGame",
		`{"chat_id":2001,"game_short_name":"lumber","reply_markup":{"inline_keyboard":[[{"text":"Go","callback_game":{}}],[{"text":"Site","url":"https://example.com"}]]}}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK || gateway.markup == nil || gateway.markup.Inline[0][0].Type != domain.MarkupButtonGame {
		t.Fatalf("custom markup: resp=%s markup=%+v", rec.Body.String(), gateway.markup)
	}

	rec = performBotAPIRequest(t, h, bots.profile, "sendGame", `{"chat_id":2001}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "GAME_SHORT_NAME_INVALID")
	rec = performBotAPIRequest(t, h, bots.profile, "sendGame", `{"chat_id":2001,"game_short_name":"lumber","reply_markup":{"keyboard":[[{"text":"a"}]]}}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "REPLY_MARKUP_GAME_EMPTY")

	gateway.err = errors.New("CHAT_SEND_GAME_FORBIDDEN")
	rec = performBotAPIRequest(t, h, bots.profile, "sendGame", `{"chat_id":-1001234,"game_short_name":"lumber"}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "CHAT_SEND_GAME_FORBIDDEN")
	if wantAPIDesc(http.StatusBadRequest, "CHAT_SEND_GAME_FORBIDDEN") != "Bad Request: games can't be sent to channel chats" {
		t.Fatalf("channel text = %q", wantAPIDesc(http.StatusBadRequest, "CHAT_SEND_GAME_FORBIDDEN"))
	}
}

func TestSetGameScoreForms(t *testing.T) {
	bots, gateway, h := newGamesTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "setGameScore", `{"user_id":3001,"score":120,"force":true,"chat_id":2001,"message_id":9}`)
	resp := decodeMsgsResponse(t, rec)
	var msg map[string]any
	_ = json.Unmarshal(resp.Result, &msg)
	if !resp.OK || gateway.userID != 3001 || gateway.score != 120 || !gateway.force || gateway.noEdit ||
		gateway.chatID != 2001 || gateway.messageID != 9 || msg["message_id"] != float64(9) {
		t.Fatalf("resp=%s gateway=%+v", rec.Body.String(), gateway)
	}

	inlineID, _ := encodeBotAPIInlineMessageID(domain.BotInlineMessageID{DCID: 2, OwnerID: 2001, ID: 9, AccessHash: 5})
	rec = performBotAPIRequest(t, h, bots.profile, "setGameScore", `{"user_id":3001,"score":"7","disable_edit_message":true,"inline_message_id":"`+inlineID+`"}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK || string(resp.Result) != "true" || gateway.inlineID == nil || !gateway.noEdit || gateway.score != 7 {
		t.Fatalf("inline: resp=%s gateway=%+v", rec.Body.String(), gateway)
	}

	rec = performBotAPIRequest(t, h, bots.profile, "setGameScore", `{"user_id":3001,"score":-1,"chat_id":2001,"message_id":9}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "SCORE_INVALID")
	rec = performBotAPIRequest(t, h, bots.profile, "setGameScore", `{"score":1,"chat_id":2001,"message_id":9}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "USER_ID_INVALID")
	rec = performBotAPIRequest(t, h, bots.profile, "setGameScore", `{"user_id":3001,"score":1,"chat_id":2001,"message_id":9,"inline_message_id":"`+inlineID+`"}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "MESSAGE_IDENTIFIER_INVALID")

	gateway.err = errors.New("BOT_SCORE_NOT_MODIFIED")
	rec = performBotAPIRequest(t, h, bots.profile, "setGameScore", `{"user_id":3001,"score":1,"chat_id":2001,"message_id":9}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "BOT_SCORE_NOT_MODIFIED")
	if wantAPIDesc(http.StatusBadRequest, "BOT_SCORE_NOT_MODIFIED") != "Bad Request: BOT_SCORE_NOT_MODIFIED" {
		t.Fatalf("not modified text = %q", wantAPIDesc(http.StatusBadRequest, "BOT_SCORE_NOT_MODIFIED"))
	}
}

func TestGetGameHighScoresProjection(t *testing.T) {
	bots, gateway, h := newGamesTestHandler()
	gateway.scores = []domain.GameHighScore{{Position: 1, UserID: 3001, Score: 99}, {Position: 4, UserID: 3002, Score: 5}}
	gateway.scoreUsers = []domain.User{{ID: 3001, FirstName: "Ann"}}
	rec := performBotAPIRequest(t, h, bots.profile, "getGameHighScores", `{"user_id":3002,"chat_id":2001,"message_id":9}`)
	resp := decodeMsgsResponse(t, rec)
	var rows []map[string]any
	_ = json.Unmarshal(resp.Result, &rows)
	if !resp.OK || len(rows) != 2 || gateway.userID != 3002 || gateway.messageID != 9 {
		t.Fatalf("resp=%s", rec.Body.String())
	}
	user, _ := rows[0]["user"].(map[string]any)
	if rows[0]["position"] != float64(1) || rows[0]["score"] != float64(99) || user["first_name"] != "Ann" || rows[1]["position"] != float64(4) {
		t.Fatalf("rows = %v", rows)
	}
}

func TestCallbackGameButtonParsesAndInlineGameResult(t *testing.T) {
	markup, err := replyMarkupFromAPI(json.RawMessage(`{"inline_keyboard":[[{"text":"Play","callback_game":{}}]]}`))
	if err != nil || markup.Inline[0][0].Type != domain.MarkupButtonGame {
		t.Fatalf("callback_game = %+v, %v", markup, err)
	}
	result, err := inlineQueryResultFromAPI(json.RawMessage(`{"type":"game","id":"g","game_short_name":"lumber"}`))
	if err != nil || result.Result.Type != "game" || !result.Result.Media.IsGame() || result.Result.Media.Game.ShortName != "lumber" {
		t.Fatalf("inline game = %+v, %v", result, err)
	}
	if _, err := inlineQueryResultFromAPI(json.RawMessage(`{"type":"game","id":"g","game_short_name":"1"}`)); err == nil || err.Error() != "GAME_SHORT_NAME_INVALID" {
		t.Fatalf("bad short name err = %v", err)
	}
}

func TestCallbackQueryProjectsGameShortName(t *testing.T) {
	update, key, ok := apiUpdate(domain.UpdateEvent{
		BotAPIUpdateID:   5,
		Type:             domain.UpdateEventBotCallbackQuery,
		BotCallbackQuery: &domain.BotCallbackQuery{ID: 77, UserID: 3001, ChatInstance: 9, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 3001}, MessageID: 9, GameShortName: "lumber"},
		Message:          gameTestMessage(),
	})
	query, _ := update["callback_query"].(map[string]any)
	if !ok || key != "callback_query" || query["game_short_name"] != "lumber" {
		t.Fatalf("update = %v ok=%v", update, ok)
	}
	if _, hasData := query["data"]; hasData {
		t.Fatalf("game callback has data: %v", query)
	}
}
