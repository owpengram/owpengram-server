package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

func TestTelegramAPIErrorMapping(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		marker   string
		method   string
		wantCode int
		wantDesc string
	}{
		{"not modified", 400, "MESSAGE_NOT_MODIFIED", "editmessagetext", 400,
			"Bad Request: message is not modified: specified new message content and reply markup are exactly the same as a current content and reply markup of the message"},
		{"query too old", 400, "QUERY_ID_INVALID", "answercallbackquery", 400,
			"Bad Request: query is too old and response timeout expired or query ID is invalid"},
		{"chat not found", 400, "CHAT_ID_INVALID", "sendmessage", 400, "Bad Request: chat not found"},
		{"empty text", 400, "MESSAGE_EMPTY", "sendmessage", 400, "Bad Request: message text is empty"},
		{"edit not found", 400, "MESSAGE_ID_INVALID", "editmessagetext", 400, "Bad Request: message to edit not found"},
		{"caption edit not found", 400, "MESSAGE_ID_INVALID", "editmessagecaption", 400, "Bad Request: message to edit not found"},
		{"delete not found", 400, "MESSAGE_ID_INVALID", "deletemessage", 400, "Bad Request: message to delete not found"},
		{"reply not found", 400, "REPLY_MESSAGE_ID_INVALID", "sendmessage", 400, "Bad Request: message to be replied not found"},
		{"wrong file", 400, "FILE_ID_INVALID", "sendphoto", 400, "Bad Request: wrong file identifier/HTTP URL specified"},
		{"getFile wrong file", 400, "FILE_ID_INVALID", "getfile", 400, "Bad Request: wrong file_id or the file is temporarily unavailable"},
		{"blocked", 400, "USER_IS_BLOCKED", "sendmessage", 403, "Forbidden: bot was blocked by the user"},
		{"cannot initiate", 400, "BOT_CANT_INITIATE", "sendmessage", 403, "Forbidden: bot can't initiate conversation with a user"},
		{"deactivated", 400, "INPUT_USER_DEACTIVATED", "sendmessage", 403, "Forbidden: user is deactivated"},
		{"kicked", 400, "BOT_KICKED_FROM_SUPERGROUP", "sendmessage", 403, "Forbidden: bot was kicked from the supergroup chat"},
		{"not member", 400, "BOT_NOT_MEMBER_OF_CHANNEL", "sendmessage", 403, "Forbidden: bot is not a member of the channel chat"},
		{"bad token", 401, "ACCESS_TOKEN_INVALID", "", 401, "Unauthorized"},
		{"unknown method", 404, "METHOD_NOT_FOUND", "", 404, "Not Found: method not found"},
		{"missing surface is never 501", 501, "METHOD_NOT_FOUND", "getavailablegifts", 404, "Not Found: method not found"},
		{"501 becomes 400", 501, "WEBHOOK_UNSUPPORTED", "setwebhook", 400, "Bad Request: WEBHOOK_UNSUPPORTED"},
		{"raw code passes through", 400, "BUTTON_DATA_INVALID", "sendmessage", 400, "Bad Request: BUTTON_DATA_INVALID"},
		{"raw 403 code is 400", 403, "USER_PERMISSION_DENIED", "setuseremojistatus", 400, "Bad Request: USER_PERMISSION_DENIED"},
		{"human text lower-cased", 400, "Can't parse entities: unsupported tag", "sendmessage", 400, "Bad Request: can't parse entities: unsupported tag"},
		{"human text keeps code case", 400, "Unsupported parse_mode", "sendmessage", 400, "Bad Request: unsupported parse_mode"},
		{"conflict verbatim", 409, apiConflictOtherGetUpdates, "getupdates", 409, apiConflictOtherGetUpdates},
		{"internal", 500, "INTERNAL_SERVER_ERROR", "getupdates", 500, "Internal Server Error: internal error"},
		{"upload too big", 400, "FILE_TOO_BIG", "senddocument", 413, "Request Entity Too Large"},
		{"getFile too big", 400, "FILE_TOO_BIG", "getfile", 400, "Bad Request: file is too big"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := telegramAPIError(tt.status, tt.marker, tt.method)
			if got.Code != tt.wantCode || got.Description != tt.wantDesc {
				t.Fatalf("telegramAPIError(%d, %q, %q) = %d %q, want %d %q",
					tt.status, tt.marker, tt.method, got.Code, got.Description, tt.wantCode, tt.wantDesc)
			}
		})
	}
}

func TestTelegramAPIErrorParameters(t *testing.T) {
	flood := telegramAPIError(400, apiErrorDescription(errors.New("rpc error code 420: FLOOD_WAIT_7")), "sendmessage")
	if flood.Code != 429 || flood.Description != "Too Many Requests: retry after 7" || flood.RetryAfter != 7 {
		t.Fatalf("flood = %#v", flood)
	}
	slow := telegramAPIError(400, apiErrorDescription(errors.New("SLOWMODE_WAIT_12")), "sendmessage")
	if slow.Code != 429 || slow.RetryAfter != 12 {
		t.Fatalf("slow mode = %#v", slow)
	}
	migrate := telegramAPIError(400, "MIGRATE_TO_CHAT_ID_-1001234567890", "sendmessage")
	if migrate.Code != 400 || migrate.MigrateToChatID != -1001234567890 ||
		migrate.Description != "Bad Request: group chat was upgraded to a supergroup chat" {
		t.Fatalf("migrate = %#v", migrate)
	}
	body, _ := json.Marshal(migrate.body())
	if !strings.Contains(string(body), `"parameters":{"migrate_to_chat_id":-1001234567890}`) {
		t.Fatalf("migrate body = %s", body)
	}

	rec := httptest.NewRecorder()
	writeAPIRetryAfter(withAPIMethod(rec, "sendmessage"), 3)
	var resp struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 429 || resp.OK || resp.ErrorCode != 429 || resp.Description != "Too Many Requests: retry after 3" || resp.Parameters.RetryAfter != 3 {
		t.Fatalf("retry after response = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAPIErrorDescriptionMarkers(t *testing.T) {
	tests := map[string]string{
		"CHAT_ID_INVALID":                         "CHAT_ID_INVALID",
		"SOME_NEW_CODE_ADDED_LATER":               "SOME_NEW_CODE_ADDED_LATER",
		"rpc error: REPLY_MESSAGE_ID_INVALID":     "REPLY_MESSAGE_ID_INVALID",
		"send failed: MESSAGE_ID_INVALID":         "MESSAGE_ID_INVALID",
		"pq: connection refused at 10.0.0.1:5432": "BAD_REQUEST",
		"wrapped: USER_IS_BLOCKED":                "USER_IS_BLOCKED",
	}
	for raw, want := range tests {
		if got := apiErrorDescription(errors.New(raw)); got != want {
			t.Fatalf("apiErrorDescription(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := apiErrorDescription(fmt.Errorf("outer: %w", markerError("BOT_CANT_INITIATE"))); got != "BOT_CANT_INITIATE" {
		t.Fatalf("typed marker = %q", got)
	}
}

type markerError string

func (e markerError) Error() string             { return "lower level text" }
func (e markerError) BotAPIErrorMarker() string { return string(e) }

func TestHTTPErrorsUseTelegramFormat(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &failingSendGateway{fakeBotAPIGateway: &fakeBotAPIGateway{}, err: errors.New("USER_IS_BLOCKED")}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	unknown := performBotAPIRequest(t, h, bots.profile, "noSuchMethod", `{}`)
	if unknown.Code != 404 || !strings.Contains(unknown.Body.String(), `"description":"Not Found: method not found"`) {
		t.Fatalf("unknown method = %d %s", unknown.Code, unknown.Body.String())
	}
	badToken := performBotAPIRequest(t, h, domain.BotProfile{BotUserID: 1001, TokenSecret: "wrong"}, "getMe", `{}`)
	if badToken.Code != 401 || !strings.Contains(badToken.Body.String(), `"description":"Unauthorized"`) {
		t.Fatalf("bad token = %d %s", badToken.Code, badToken.Body.String())
	}
	blocked := performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":2001,"text":"hi"}`)
	if blocked.Code != 403 || !strings.Contains(blocked.Body.String(), `"description":"Forbidden: bot was blocked by the user"`) ||
		!strings.Contains(blocked.Body.String(), `"error_code":403`) {
		t.Fatalf("blocked = %d %s", blocked.Code, blocked.Body.String())
	}
	empty := performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":2001,"text":""}`)
	if empty.Code != 400 || !strings.Contains(empty.Body.String(), `"description":"Bad Request: message text is empty"`) {
		t.Fatalf("empty text = %d %s", empty.Code, empty.Body.String())
	}
	shipping := performBotAPIRequest(t, h, bots.profile, "answerShippingQuery", `{"shipping_query_id":"1","ok":true}`)
	if shipping.Code != http.StatusBadRequest || !strings.Contains(shipping.Body.String(), "query is too old") {
		t.Fatalf("answerShippingQuery = %d %s", shipping.Code, shipping.Body.String())
	}
}

type failingSendGateway struct {
	*fakeBotAPIGateway
	err error
}

func (g *failingSendGateway) BotAPISendMessage(context.Context, int64, int64, string, []domain.MessageEntity, *domain.MessageReplyMarkup, domain.BotAPISendOptions) (domain.Message, error) {
	return domain.Message{}, g.err
}
