package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

type fakeTargetGateway struct {
	*fakeMessageActionGateway
	usernames map[string]int64
	resolved  []string
	sendErr   error

	deleteManyCalled bool
	deleteManyChatID int64
	deleteManyIDs    []int

	inlineCaptionCalled bool
	inlineCaptionID     domain.BotInlineMessageID
	inlineCaption       string
	inlineMarkupCalled  bool
	inlineMarkupID      domain.BotInlineMessageID
	inlineMarkup        *domain.MessageReplyMarkup
}

func (f *fakeTargetGateway) BotAPIResolveChatUsername(_ context.Context, _ int64, username string) (int64, error) {
	f.resolved = append(f.resolved, username)
	if id, ok := f.usernames[strings.ToLower(username)]; ok {
		return id, nil
	}
	return 0, errors.New("CHAT_ID_INVALID")
}

func (f *fakeTargetGateway) BotAPISendMessage(ctx context.Context, botID, chatID int64, text string, entities []domain.MessageEntity, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if f.sendErr != nil {
		return domain.Message{}, f.sendErr
	}
	return f.fakeBotAPIGateway.BotAPISendMessage(ctx, botID, chatID, text, entities, replyMarkup, opts)
}

func (f *fakeTargetGateway) BotAPIDeleteMessages(_ context.Context, _ int64, chatID int64, ids []int) (bool, error) {
	f.deleteManyCalled, f.deleteManyChatID, f.deleteManyIDs = true, chatID, append([]int(nil), ids...)
	return true, nil
}

func (f *fakeTargetGateway) BotAPIEditInlineMessageCaption(_ context.Context, _ int64, id domain.BotInlineMessageID, caption string, _ []domain.MessageEntity, _ bool, _ *domain.MessageReplyMarkup) (bool, error) {
	f.inlineCaptionCalled, f.inlineCaptionID, f.inlineCaption = true, id, caption
	return true, nil
}

func (f *fakeTargetGateway) BotAPIEditInlineMessageReplyMarkup(_ context.Context, _ int64, id domain.BotInlineMessageID, markup *domain.MessageReplyMarkup) (bool, error) {
	f.inlineMarkupCalled, f.inlineMarkupID, f.inlineMarkup = true, id, markup
	return true, nil
}

func newFakeTargetGateway() (*fakeBotAPIBots, *fakeTargetGateway) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeTargetGateway{
		fakeMessageActionGateway: &fakeMessageActionGateway{fakeBotAPIGateway: &fakeBotAPIGateway{
			self:        domain.User{ID: 1001, FirstName: "Echo", Username: "echo_bot", Bot: true},
			sendMessage: domain.Message{ID: 1, OwnerUserID: 1001, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, Date: 1, Body: "x", Out: true},
			editMessage: domain.Message{ID: 9, OwnerUserID: 1001, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, Date: 1, Body: "x", Out: true},
		}},
		usernames: map[string]int64{"news_channel": -1000000000077, "helper_bot": 3003},
	}
	return bots, gateway
}

func decodeAPIError(t *testing.T, body []byte) (int, string) {
	t.Helper()
	var resp struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.OK {
		t.Fatalf("error body = %s err=%v", body, err)
	}
	return resp.ErrorCode, resp.Description
}

// P0-4: chat_id is "Integer or String"; "@username" is resolved, everywhere.
func TestChatIDAcceptsUsername(t *testing.T) {
	bots, gateway := newFakeTargetGateway()
	h := (&handler{bots: bots, gateway: gateway}).routes()

	rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":"@news_channel","text":"hi"}`)
	if rec.Code != http.StatusOK || gateway.sendChatID != -1000000000077 || len(gateway.resolved) != 1 || gateway.resolved[0] != "news_channel" {
		t.Fatalf("sendMessage @username status=%d body=%s chat=%d resolved=%v", rec.Code, rec.Body.String(), gateway.sendChatID, gateway.resolved)
	}
	gateway.sendCalled = false
	rec = performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":"@nobody","text":"hi"}`)
	if code, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || code != 400 || desc != wantAPIDesc(400, "CHAT_ID_INVALID") || gateway.sendCalled {
		t.Fatalf("unknown username status=%d desc=%s sent=%v", rec.Code, desc, gateway.sendCalled)
	}
	for _, raw := range []string{`"@"`, `""`, `"abc"`, `0`} {
		rec = performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":`+raw+`,"text":"hi"}`)
		if rec.Code != http.StatusBadRequest || gateway.sendCalled {
			t.Fatalf("chat_id %s status=%d sent=%v", raw, rec.Code, gateway.sendCalled)
		}
	}
	rec = performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":-1000000000077,"text":"hi"}`)
	if rec.Code != http.StatusOK || gateway.sendChatID != -1000000000077 {
		t.Fatalf("numeric -100 chat id status=%d chat=%d", rec.Code, gateway.sendChatID)
	}

	rec = performBotAPIRequest(t, h, bots.profile, "editMessageText", `{"chat_id":"@news_channel","message_id":9,"text":"v2"}`)
	if rec.Code != http.StatusOK || !gateway.editCalled {
		t.Fatalf("editMessageText @username status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "deleteMessage", `{"chat_id":"@news_channel","message_id":9}`)
	if rec.Code != http.StatusOK || !gateway.deleteCalled {
		t.Fatalf("deleteMessage @username status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "sendChatAction", `{"chat_id":"@news_channel","action":"typing"}`)
	if rec.Code != http.StatusOK || gateway.actionChatID != -1000000000077 {
		t.Fatalf("sendChatAction @username status=%d chat=%d", rec.Code, gateway.actionChatID)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "editMessageReplyMarkup", `{"chat_id":"@news_channel","message_id":9}`)
	if rec.Code != http.StatusOK || !gateway.markupCalled {
		t.Fatalf("editMessageReplyMarkup @username status=%d body=%s", rec.Code, rec.Body.String())
	}

	// A gateway that cannot resolve usernames keeps the numeric-only contract.
	plain := (&handler{bots: bots, gateway: gateway.fakeBotAPIGateway}).routes()
	if rec := performBotAPIRequest(t, plain, bots.profile, "sendMessage", `{"chat_id":"@news_channel","text":"hi"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("plain gateway @username status=%d, want 400", rec.Code)
	}
}

// P0-8: the Forbidden family is answered with HTTP 403, the rest stays 400.
func TestGatewayForbiddenErrorsAre403(t *testing.T) {
	bots, gateway := newFakeTargetGateway()
	h := (&handler{bots: bots, gateway: gateway}).routes()
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{errors.New("USER_IS_BLOCKED"), http.StatusForbidden, "USER_IS_BLOCKED"},
		{errors.New("BOT_CANT_INITIATE"), http.StatusForbidden, "BOT_CANT_INITIATE"},
		{errors.New("USER_IS_BOT"), http.StatusForbidden, "USER_IS_BOT"},
		{errors.New("INPUT_USER_DEACTIVATED"), http.StatusForbidden, "INPUT_USER_DEACTIVATED"},
		{errors.New("BOT_KICKED_FROM_SUPERGROUP"), http.StatusForbidden, "BOT_KICKED_FROM_SUPERGROUP"},
		{errors.New("BOT_NOT_MEMBER_OF_CHANNEL"), http.StatusForbidden, "BOT_NOT_MEMBER_OF_CHANNEL"},
		{errors.New("CHAT_WRITE_FORBIDDEN"), http.StatusBadRequest, "CHAT_WRITE_FORBIDDEN"},
		{errors.New("CHAT_ID_INVALID"), http.StatusBadRequest, "CHAT_ID_INVALID"},
	}
	for _, tc := range cases {
		gateway.sendErr = tc.err
		rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":2001,"text":"hi"}`)
		code, desc := decodeAPIError(t, rec.Body.Bytes())
		if rec.Code != tc.status || code != tc.status || desc != wantAPIDesc(tc.status, tc.code) {
			t.Fatalf("%v: status=%d error_code=%d desc=%s, want %d %s", tc.err, rec.Code, code, desc, tc.status, tc.code)
		}
	}
}

func TestDeleteMessagesEndpoint(t *testing.T) {
	bots, gateway := newFakeTargetGateway()
	h := (&handler{bots: bots, gateway: gateway}).routes()

	rec := performBotAPIRequest(t, h, bots.profile, "deleteMessages", `{"chat_id":"@news_channel","message_ids":[3,"4",5]}`)
	if rec.Code != http.StatusOK || !gateway.deleteManyCalled || gateway.deleteManyChatID != -1000000000077 ||
		len(gateway.deleteManyIDs) != 3 || gateway.deleteManyIDs[1] != 4 {
		t.Fatalf("deleteMessages status=%d body=%s ids=%v chat=%d", rec.Code, rec.Body.String(), gateway.deleteManyIDs, gateway.deleteManyChatID)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "deleteMessages", `{"chat_id":2001,"message_ids":[]}`)
	if rec.Code != http.StatusOK || len(gateway.deleteManyIDs) != 0 {
		t.Fatalf("empty deleteMessages status=%d ids=%v", rec.Code, gateway.deleteManyIDs)
	}
	many := make([]string, 101)
	for i := range many {
		many[i] = "1"
	}
	for _, body := range []string{
		`{"chat_id":2001}`,
		`{"chat_id":2001,"message_ids":"7"}`,
		`{"chat_id":2001,"message_ids":[0]}`,
		`{"chat_id":2001,"message_ids":[-3]}`,
		`{"chat_id":2001,"message_ids":["x"]}`,
		`{"chat_id":2001,"message_ids":[` + strings.Join(many, ",") + `]}`,
	} {
		gateway.deleteManyCalled = false
		rec = performBotAPIRequest(t, h, bots.profile, "deleteMessages", body)
		if code, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || code != 400 || desc != wantAPIDesc(400, "MESSAGE_IDS_INVALID") || gateway.deleteManyCalled {
			t.Fatalf("%s: status=%d desc=%s called=%v", body, rec.Code, desc, gateway.deleteManyCalled)
		}
	}
	// Form encoding carries the array as a JSON string, as in Telegram.
	rec = performBotAPIFormRequest(t, h, bots.profile, "deleteMessages", "chat_id=2001&message_ids=%5B8%2C9%5D")
	if rec.Code != http.StatusOK || len(gateway.deleteManyIDs) != 2 || gateway.deleteManyIDs[0] != 8 {
		t.Fatalf("form deleteMessages status=%d body=%s ids=%v", rec.Code, rec.Body.String(), gateway.deleteManyIDs)
	}

	plain := (&handler{bots: bots, gateway: gateway.fakeBotAPIGateway}).routes()
	if rec := performBotAPIRequest(t, plain, bots.profile, "deleteMessages", `{"chat_id":2001,"message_ids":[1]}`); rec.Code != http.StatusNotFound {
		t.Fatalf("plain gateway deleteMessages status=%d, want 404", rec.Code)
	}
}

// P2-14: editMessageCaption / editMessageReplyMarkup accept inline_message_id.
func TestInlineMessageCaptionAndReplyMarkupEdits(t *testing.T) {
	bots, gateway := newFakeTargetGateway()
	h := (&handler{bots: bots, gateway: gateway}).routes()
	want := domain.BotInlineMessageID{DCID: 2, OwnerID: 2001, ID: 17, AccessHash: 9988}
	raw, ok := encodeBotAPIInlineMessageID(want)
	if !ok {
		t.Fatal("encode inline id")
	}

	rec := performBotAPIRequest(t, h, bots.profile, "editMessageCaption", `{"inline_message_id":"`+raw+`","caption":"<b>new</b>","parse_mode":"HTML"}`)
	if rec.Code != http.StatusOK || !gateway.inlineCaptionCalled || gateway.inlineCaptionID != want || gateway.inlineCaption != "new" {
		t.Fatalf("inline caption status=%d body=%s gateway=%+v", rec.Code, rec.Body.String(), gateway.inlineCaptionID)
	}
	if strings.TrimSpace(rec.Body.String()) != `{"ok":true,"result":true}` {
		t.Fatalf("inline caption result = %s, want true", rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "editMessageReplyMarkup", `{"inline_message_id":"`+raw+`","reply_markup":{"inline_keyboard":[[{"text":"Go","callback_data":"go"}]]}}`)
	if rec.Code != http.StatusOK || !gateway.inlineMarkupCalled || gateway.inlineMarkupID != want || gateway.inlineMarkup == nil {
		t.Fatalf("inline markup status=%d body=%s", rec.Code, rec.Body.String())
	}
	gateway.inlineMarkupCalled = false
	rec = performBotAPIRequest(t, h, bots.profile, "editMessageReplyMarkup", `{"inline_message_id":"`+raw+`"}`)
	if rec.Code != http.StatusOK || !gateway.inlineMarkupCalled || gateway.inlineMarkup != nil {
		t.Fatalf("inline markup removal status=%d markup=%+v", rec.Code, gateway.inlineMarkup)
	}
	gateway.inlineMarkupCalled = false
	rec = performBotAPIRequest(t, h, bots.profile, "editMessageReplyMarkup", `{"inline_message_id":"`+raw+`","chat_id":2001,"message_id":9}`)
	if _, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || desc != wantAPIDesc(400, "MESSAGE_IDENTIFIER_INVALID") || gateway.inlineMarkupCalled {
		t.Fatalf("inline+chat_id status=%d desc=%s", rec.Code, desc)
	}
}

func performBotAPIFormRequest(t *testing.T, h http.Handler, profile domain.BotProfile, method, form string) *httptest.ResponseRecorder {
	t.Helper()
	token := domain.FormatBotToken(profile.BotUserID, profile.TokenSecret)
	req := httptest.NewRequest(http.MethodPost, "/bot"+token+"/"+method, strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
