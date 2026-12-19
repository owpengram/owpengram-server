package botapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/rpc"
)

var _ MessagesWave2GatewayService = (*rpc.Router)(nil)

// msgsFakeGateway records the wave 2 msgs calls on top of the shared fake.
type msgsFakeGateway struct {
	*fakeBotAPIGateway

	method      string
	chatID      int64
	fromChatID  int64
	messageIDs  []int
	skip        bool
	start       int
	opts        domain.BotAPISendOptions
	copyOpts    domain.BotAPICopyOptions
	markup      *domain.MessageReplyMarkup
	setMarkup   bool
	items       []domain.BotAPIMediaGroupItem
	poll        domain.BotAPIPollInput
	emoji       string
	editMedia   domain.BotAPIEditMediaInput
	inlineID    *domain.BotInlineMessageID
	live        domain.BotAPILiveLocationEdit
	reactions   []domain.MessageReaction
	big         bool
	result      []domain.Message
	err         error
	inlineValue bool
}

func (f *msgsFakeGateway) out() []domain.Message {
	if f.result != nil {
		return f.result
	}
	return []domain.Message{{ID: 41, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}, From: domain.Peer{Type: domain.PeerTypeUser, ID: 1001}, Out: true, Body: "x"}}
}

func (f *msgsFakeGateway) BotAPIForwardMessages(_ context.Context, _ int64, chatID, fromChatID int64, ids []int, skip bool, start int, opts domain.BotAPISendOptions) ([]domain.Message, error) {
	f.method, f.chatID, f.fromChatID, f.messageIDs, f.skip, f.start, f.opts = "forward", chatID, fromChatID, ids, skip, start, opts
	return f.out(), f.err
}

func (f *msgsFakeGateway) BotAPICopyMessages(_ context.Context, _ int64, chatID, fromChatID int64, ids []int, skip bool, copyOpts domain.BotAPICopyOptions, markup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) ([]domain.Message, error) {
	f.method, f.chatID, f.fromChatID, f.messageIDs, f.skip, f.copyOpts, f.markup, f.opts = "copy", chatID, fromChatID, ids, skip, copyOpts, markup, opts
	return f.out(), f.err
}

func (f *msgsFakeGateway) BotAPISendMediaGroup(_ context.Context, _ int64, chatID int64, items []domain.BotAPIMediaGroupItem, opts domain.BotAPISendOptions) ([]domain.Message, error) {
	f.method, f.chatID, f.items, f.opts = "group", chatID, items, opts
	return f.out(), f.err
}

func (f *msgsFakeGateway) BotAPISendPoll(_ context.Context, _ int64, chatID int64, input domain.BotAPIPollInput, markup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	f.method, f.chatID, f.poll, f.markup, f.opts = "poll", chatID, input, markup, opts
	return f.out()[0], f.err
}

func (f *msgsFakeGateway) BotAPIStopPoll(_ context.Context, _ int64, chatID int64, messageID int, setMarkup bool, markup *domain.MessageReplyMarkup) (domain.Message, error) {
	f.method, f.chatID, f.messageIDs, f.setMarkup, f.markup = "stoppoll", chatID, []int{messageID}, setMarkup, markup
	return f.out()[0], f.err
}

func (f *msgsFakeGateway) BotAPISendDice(_ context.Context, _ int64, chatID int64, emoji string, markup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	f.method, f.chatID, f.emoji, f.markup, f.opts = "dice", chatID, emoji, markup, opts
	return f.out()[0], f.err
}

func (f *msgsFakeGateway) BotAPIEditMessageMedia(_ context.Context, _ int64, chatID int64, messageID int, input domain.BotAPIEditMediaInput, setMarkup bool, markup *domain.MessageReplyMarkup) (domain.Message, error) {
	f.method, f.chatID, f.messageIDs, f.editMedia, f.setMarkup, f.markup = "editmedia", chatID, []int{messageID}, input, setMarkup, markup
	return f.out()[0], f.err
}

func (f *msgsFakeGateway) BotAPIEditInlineMessageMedia(_ context.Context, _ int64, id domain.BotInlineMessageID, input domain.BotAPIEditMediaInput, setMarkup bool, markup *domain.MessageReplyMarkup) (bool, error) {
	f.method, f.inlineID, f.editMedia, f.setMarkup, f.markup = "inlinemedia", &id, input, setMarkup, markup
	return f.inlineValue, f.err
}

func (f *msgsFakeGateway) BotAPIEditMessageLiveLocation(_ context.Context, _ int64, chatID int64, messageID int, input domain.BotAPILiveLocationEdit, setMarkup bool, markup *domain.MessageReplyMarkup) (domain.Message, error) {
	f.method, f.chatID, f.messageIDs, f.live, f.setMarkup, f.markup = "live", chatID, []int{messageID}, input, setMarkup, markup
	return f.out()[0], f.err
}

func (f *msgsFakeGateway) BotAPIEditInlineMessageLiveLocation(_ context.Context, _ int64, id domain.BotInlineMessageID, input domain.BotAPILiveLocationEdit, setMarkup bool, markup *domain.MessageReplyMarkup) (bool, error) {
	f.method, f.inlineID, f.live = "inlinelive", &id, input
	return f.inlineValue, f.err
}

func (f *msgsFakeGateway) BotAPISetMessageReaction(_ context.Context, _ int64, chatID int64, messageID int, reactions []domain.MessageReaction, big bool) (bool, error) {
	f.method, f.chatID, f.messageIDs, f.reactions, f.big = "reaction", chatID, []int{messageID}, reactions, big
	return true, f.err
}

func newMsgsTestHandler() (*fakeBotAPIBots, *msgsFakeGateway, http.Handler) {
	bots, base, _ := newSendOptionsTestHandler()
	gateway := &msgsFakeGateway{fakeBotAPIGateway: base}
	return bots, gateway, (&handler{bots: bots, gateway: gateway}).routes()
}

func decodeMsgsResponse(t *testing.T, rec *httptest.ResponseRecorder) apiResponse {
	t.Helper()
	var resp apiResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return resp
}

func wantMsgsError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	resp := decodeMsgsResponse(t, rec)
	if rec.Code != status || resp.OK || resp.Description != wantAPIDesc(status, code) {
		t.Fatalf("status=%d body=%s, want %d %q", rec.Code, rec.Body.String(), status, wantAPIDesc(status, code))
	}
}

func TestForwardMessageParsesOptionsAndReturnsMessage(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "forwardMessage",
		`{"chat_id":2001,"from_chat_id":-1001234,"message_id":7,"disable_notification":true,"protect_content":true,"message_thread_id":5,"video_start_timestamp":12}`)
	resp := decodeMsgsResponse(t, rec)
	if !resp.OK || gateway.method != "forward" || gateway.chatID != 2001 || gateway.fromChatID != -1001234 ||
		len(gateway.messageIDs) != 1 || gateway.messageIDs[0] != 7 || gateway.skip || gateway.start != 12 ||
		!gateway.opts.Silent || !gateway.opts.NoForwards {
		t.Fatalf("resp=%s gateway=%+v", rec.Body.String(), gateway)
	}
	var msg map[string]any
	_ = json.Unmarshal(resp.Result, &msg)
	if msg["message_id"] != float64(41) || msg["chat"] == nil {
		t.Fatalf("result = %s, want the whole Message", resp.Result)
	}
}

func TestForwardMessagesReturnsMessageIDs(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	gateway.result = []domain.Message{{ID: 50}, {ID: 51}}
	rec := performBotAPIRequest(t, h, bots.profile, "forwardMessages", `{"chat_id":2001,"from_chat_id":2001,"message_ids":[3,"2"]}`)
	resp := decodeMsgsResponse(t, rec)
	if !resp.OK || !gateway.skip || len(gateway.messageIDs) != 2 {
		t.Fatalf("resp=%s gateway=%+v", rec.Body.String(), gateway)
	}
	if string(resp.Result) != `[{"message_id":50},{"message_id":51}]` {
		t.Fatalf("result = %s", resp.Result)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "forwardMessages", `{"chat_id":2001,"from_chat_id":2001,"message_ids":[]}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "MESSAGE_IDS_INVALID")
}

func TestForwardAndCopyRefuseProtectedContentWithTelegramTexts(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	gateway.err = errors.New("CHAT_FORWARDS_RESTRICTED")
	rec := performBotAPIRequest(t, h, bots.profile, "forwardMessage", `{"chat_id":2001,"from_chat_id":2001,"message_id":3}`)
	resp := decodeMsgsResponse(t, rec)
	if rec.Code != http.StatusBadRequest || resp.Description != "Bad Request: message can't be forwarded" {
		t.Fatalf("forward: %d %s", rec.Code, rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "copyMessage", `{"chat_id":2001,"from_chat_id":2001,"message_id":3}`)
	resp = decodeMsgsResponse(t, rec)
	if rec.Code != http.StatusBadRequest || resp.Description != "Bad Request: message can't be copied" {
		t.Fatalf("copy: %d %s", rec.Code, rec.Body.String())
	}
	gateway.err = errors.New("MESSAGE_ID_INVALID")
	rec = performBotAPIRequest(t, h, bots.profile, "copyMessage", `{"chat_id":2001,"from_chat_id":2001,"message_id":3}`)
	if resp = decodeMsgsResponse(t, rec); resp.Description != "Bad Request: message to copy not found" {
		t.Fatalf("copy missing: %s", rec.Body.String())
	}
}

func TestCopyMessageCaptionOverrideAndMarkup(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "copyMessage",
		`{"chat_id":2001,"from_chat_id":-1001234,"message_id":4,"caption":"<b>new</b>","parse_mode":"HTML","show_caption_above_media":true,
		"reply_markup":{"inline_keyboard":[[{"text":"a","callback_data":"b"}]]},"reply_parameters":{"message_id":2}}`)
	resp := decodeMsgsResponse(t, rec)
	if !resp.OK || string(resp.Result) != `{"message_id":41}` {
		t.Fatalf("resp=%s", rec.Body.String())
	}
	if !gateway.copyOpts.SetCaption || gateway.copyOpts.Caption != "new" || len(gateway.copyOpts.Entities) != 1 ||
		!gateway.copyOpts.SetInvertMedia || !gateway.copyOpts.InvertMedia || gateway.markup == nil || gateway.opts.Reply.MessageID != 2 {
		t.Fatalf("gateway = %+v", gateway)
	}
	// No caption parameter keeps the original caption.
	rec = performBotAPIRequest(t, h, bots.profile, "copyMessage", `{"chat_id":2001,"from_chat_id":2001,"message_id":4}`)
	if resp = decodeMsgsResponse(t, rec); !resp.OK || gateway.copyOpts.SetCaption || gateway.copyOpts.SetInvertMedia {
		t.Fatalf("resp=%s copyOpts=%+v", rec.Body.String(), gateway.copyOpts)
	}
	// An empty caption removes it.
	rec = performBotAPIRequest(t, h, bots.profile, "copyMessage", `{"chat_id":2001,"from_chat_id":2001,"message_id":4,"caption":""}`)
	if resp = decodeMsgsResponse(t, rec); !resp.OK || !gateway.copyOpts.SetCaption || gateway.copyOpts.Caption != "" {
		t.Fatalf("resp=%s copyOpts=%+v", rec.Body.String(), gateway.copyOpts)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "copyMessages", `{"chat_id":2001,"from_chat_id":2001,"message_ids":[1,2],"remove_caption":true}`)
	if resp = decodeMsgsResponse(t, rec); !resp.OK || !gateway.copyOpts.RemoveCaption || !gateway.skip {
		t.Fatalf("resp=%s copyOpts=%+v", rec.Body.String(), gateway.copyOpts)
	}
}

func TestMsgsSendMethodsRefuseEphemeralTargets(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "sendDice", `{"chat_id":-1001234,"receiver_user_id":2001,"callback_query_id":"1"}`)
	if rec.Code != http.StatusBadRequest || gateway.method != "" {
		t.Fatalf("status=%d body=%s method=%q", rec.Code, rec.Body.String(), gateway.method)
	}
}

func postMultipart(t *testing.T, h http.Handler, profile domain.BotProfile, method string, fields map[string]string, files map[string][]byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range fields {
		_ = writer.WriteField(key, value)
	}
	for name, data := range files {
		part, err := writer.CreateFormFile(name, name+".bin")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(data)
	}
	_ = writer.Close()
	token := domain.FormatBotToken(profile.BotUserID, profile.TokenSecret)
	req := httptest.NewRequest(http.MethodPost, "/bot"+token+"/"+method, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSendMediaGroupParsesInputMediaAndReturnsMessages(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	gateway.result = []domain.Message{
		{ID: 60, GroupedID: 77, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}, Out: true},
		{ID: 61, GroupedID: 77, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}, Out: true},
	}
	fileID := encodeBotAPIFileID("photo:8300:x")
	media := `[{"type":"photo","media":"attach://one","caption":"<i>hi</i>","parse_mode":"HTML","has_spoiler":true,"show_caption_above_media":true},` +
		`{"type":"video","media":"` + fileID + `","thumbnail":"attach://thumb","cover":"attach://cover","start_timestamp":7,"supports_streaming":false}]`
	rec := postMultipart(t, h, bots.profile, "sendMediaGroup", map[string]string{"chat_id": "2001", "media": media, "protect_content": "true"},
		map[string][]byte{"one": []byte("photo-bytes"), "thumb": []byte("thumb-bytes"), "cover": []byte("cover-bytes")})
	resp := decodeMsgsResponse(t, rec)
	if !resp.OK || len(gateway.items) != 2 || !gateway.opts.NoForwards {
		t.Fatalf("resp=%s items=%+v", rec.Body.String(), gateway.items)
	}
	first, second := gateway.items[0], gateway.items[1]
	if first.Kind != "photo" || string(first.File.Bytes) != "photo-bytes" || first.Caption != "hi" || len(first.Entities) != 1 || !first.Spoiler || !first.InvertMedia {
		t.Fatalf("first item = %+v", first)
	}
	if second.Kind != "video" || second.File.LocationKey == "" || string(second.File.Thumbnail) != "thumb-bytes" ||
		second.File.Cover == nil || string(second.File.Cover.Bytes) != "cover-bytes" || second.File.StartTimestamp != 7 ||
		!second.File.SupportsStreamingSet || second.File.SupportsStreaming {
		t.Fatalf("second item = %+v", second)
	}
	var messages []map[string]any
	if err := json.Unmarshal(resp.Result, &messages); err != nil || len(messages) != 2 || messages[0]["media_group_id"] != "77" {
		t.Fatalf("result = %s", resp.Result)
	}

	for name, test := range map[string]struct{ media, code string }{
		"no items":       {`[]`, "BOTAPI_MEDIA_GROUP_EMPTY"},
		"eleven items":   {`[` + strings.Repeat(`{"type":"photo","media":"`+fileID+`"},`, 10) + `{"type":"photo","media":"` + fileID + `"}]`, "BOTAPI_MEDIA_GROUP_TOO_MANY"},
		"not an array":   {`{"type":"photo"}`, "BOTAPI_MEDIA_NOT_ARRAY"},
		"animation":      {`[{"type":"animation","media":"` + fileID + `"},{"type":"photo","media":"` + fileID + `"}]`, "MEDIA_GROUPED_INVALID"},
		"bad json":       {`[{"type":`, "MEDIA_GROUP_INVALID"},
		"missing upload": {`[{"type":"photo","media":"attach://nope"},{"type":"photo","media":"` + fileID + `"}]`, "FILE_ID_INVALID"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := performBotAPIRequest(t, h, bots.profile, "sendMediaGroup", `{"chat_id":2001,"media":`+jsonString(test.media)+`}`)
			wantMsgsError(t, rec, http.StatusBadRequest, test.code)
		})
	}
}

func jsonString(value string) string {
	out, _ := json.Marshal(value)
	return string(out)
}

func TestSendPollParsesQuiz(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "sendPoll", `{"chat_id":2001,"question":"Q?","options":["a",{"text":"<b>b</b>","text_parse_mode":"HTML"},"c"],
		"type":"quiz","correct_option_id":1,"explanation":"because","is_anonymous":false,"open_period":30,"is_closed":true}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK {
		t.Fatalf("resp=%s", rec.Body.String())
	}
	poll := gateway.poll
	if poll.Question != "Q?" || len(poll.Options) != 3 || poll.Options[1].Text != "b" || len(poll.Options[1].Entities) != 1 ||
		!poll.Quiz || poll.Anonymous || len(poll.CorrectOptionIDs) != 1 || poll.CorrectOptionIDs[0] != 1 ||
		poll.Explanation != "because" || poll.OpenPeriod != 30 || !poll.Closed {
		t.Fatalf("poll = %+v", poll)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "sendPoll", `{"chat_id":2001,"question":"Q?","options":["a","b"]}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK || !gateway.poll.Anonymous || gateway.poll.Quiz {
		t.Fatalf("defaults: resp=%s poll=%+v", rec.Body.String(), gateway.poll)
	}
	for name, test := range map[string]struct{ body, code string }{
		"one option":    {`{"chat_id":2001,"question":"Q","options":["a"]}`, "POLL_ANSWERS_INVALID"},
		"no question":   {`{"chat_id":2001,"question":" ","options":["a","b"]}`, "POLL_QUESTION_INVALID"},
		"quiz no right": {`{"chat_id":2001,"question":"Q","options":["a","b"],"type":"quiz"}`, "BOTAPI_POLL_CORRECT_OPTIONS_EMPTY"},
		"no options":    {`{"chat_id":2001,"question":"Q","options":[]}`, "BOTAPI_POLL_NO_OPTIONS"},
		"13 options":    {`{"chat_id":2001,"question":"Q","options":["1","2","3","4","5","6","7","8","9","10","11","12","13"]}`, "BOTAPI_POLL_TOO_MANY_OPTIONS"},
		"quiz out":      {`{"chat_id":2001,"question":"Q","options":["a","b"],"type":"quiz","correct_option_id":2}`, "POLL_CORRECT_OPTION_INVALID"},
		"bad type":      {`{"chat_id":2001,"question":"Q","options":["a","b"],"type":"vote"}`, "POLL_TYPE_INVALID"},
		"bad period":    {`{"chat_id":2001,"question":"Q","options":["a","b"],"open_period":2}`, "POLL_OPEN_PERIOD_INVALID"},
	} {
		t.Run(name, func(t *testing.T) {
			wantMsgsError(t, performBotAPIRequest(t, h, bots.profile, "sendPoll", test.body), http.StatusBadRequest, test.code)
		})
	}
}

func TestStopPollReturnsPoll(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	gateway.result = []domain.Message{{ID: 5, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}, Media: &domain.MessageMedia{
		Kind: domain.MessageMediaKindPoll, Poll: &domain.MessagePoll{ID: 9, Question: "Q", Closed: true,
			Answers: []domain.MessagePollAnswer{{Text: "a", Option: []byte{0}}, {Text: "b", Option: []byte{1}}}},
	}}}
	rec := performBotAPIRequest(t, h, bots.profile, "stopPoll", `{"chat_id":2001,"message_id":5,"reply_markup":{"inline_keyboard":[]}}`)
	resp := decodeMsgsResponse(t, rec)
	var poll map[string]any
	_ = json.Unmarshal(resp.Result, &poll)
	if !resp.OK || poll["question"] != "Q" || poll["is_closed"] != true || !gateway.setMarkup {
		t.Fatalf("resp=%s", rec.Body.String())
	}
	gateway.err = errors.New("MESSAGE_AUTHOR_REQUIRED")
	rec = performBotAPIRequest(t, h, bots.profile, "stopPoll", `{"chat_id":2001,"message_id":5}`)
	if resp = decodeMsgsResponse(t, rec); resp.Description != "Bad Request: poll can't be stopped" {
		t.Fatalf("resp=%s", rec.Body.String())
	}
}

func TestSendDiceProjectsDice(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	gateway.result = []domain.Message{{ID: 8, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}, Out: true,
		Media: &domain.MessageMedia{Kind: domain.MessageMediaKindDice, Dice: &domain.MessageDice{Emoticon: "🎯", Value: 4}}}}
	rec := performBotAPIRequest(t, h, bots.profile, "sendDice", `{"chat_id":2001,"emoji":"🎯"}`)
	resp := decodeMsgsResponse(t, rec)
	var msg map[string]any
	_ = json.Unmarshal(resp.Result, &msg)
	dice, _ := msg["dice"].(map[string]any)
	if !resp.OK || gateway.emoji != "🎯" || dice["emoji"] != "🎯" || dice["value"] != float64(4) {
		t.Fatalf("resp=%s", rec.Body.String())
	}
}

func TestEditMessageMediaTargets(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	fileID := encodeBotAPIFileID("doc:8400")
	rec := performBotAPIRequest(t, h, bots.profile, "editMessageMedia",
		`{"chat_id":2001,"message_id":3,"media":{"type":"document","media":"`+fileID+`","caption":"c"},"reply_markup":{"inline_keyboard":[]}}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK || gateway.method != "editmedia" || gateway.editMedia.Kind != "document" ||
		gateway.editMedia.Caption != "c" || !gateway.setMarkup {
		t.Fatalf("resp=%s gateway=%+v", rec.Body.String(), gateway)
	}
	gateway.inlineValue = true
	inlineID, _ := encodeBotAPIInlineMessageID(domain.BotInlineMessageID{DCID: 2, OwnerID: 2001, ID: 9, AccessHash: 5})
	rec = performBotAPIRequest(t, h, bots.profile, "editMessageMedia", `{"inline_message_id":"`+inlineID+`","media":{"type":"photo","media":"https://example.com/a.jpg"}}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK || string(resp.Result) != "true" || gateway.method != "inlinemedia" || gateway.inlineID == nil {
		t.Fatalf("inline: resp=%s", rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "editMessageMedia", `{"chat_id":2001,"message_id":3,"media":{"type":"sticker","media":"`+fileID+`"}}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "MEDIA_INVALID")
}

func TestLiveLocationEditAndStop(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "editMessageLiveLocation",
		`{"chat_id":2001,"message_id":3,"latitude":50.4,"longitude":30.5,"heading":90,"proximity_alert_radius":100,"live_period":3600}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK || gateway.live.Stop || gateway.live.Latitude != 50.4 || gateway.live.Heading != 90 ||
		gateway.live.ProximityAlertRadius != 100 || gateway.live.LivePeriod != 3600 {
		t.Fatalf("resp=%s live=%+v", rec.Body.String(), gateway.live)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "stopMessageLiveLocation", `{"chat_id":2001,"message_id":3}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK || !gateway.live.Stop {
		t.Fatalf("stop: resp=%s live=%+v", rec.Body.String(), gateway.live)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "editMessageLiveLocation", `{"chat_id":2001,"message_id":3,"latitude":91,"longitude":0}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "MEDIA_INVALID")
	gateway.err = errors.New("MESSAGE_ID_INVALID")
	rec = performBotAPIRequest(t, h, bots.profile, "stopMessageLiveLocation", `{"chat_id":2001,"message_id":3}`)
	if resp := decodeMsgsResponse(t, rec); resp.Description != "Bad Request: message to edit not found" {
		t.Fatalf("resp=%s", rec.Body.String())
	}
}

func TestSetMessageReactionParsesReactionTypes(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "setMessageReaction",
		`{"chat_id":2001,"message_id":3,"reaction":[{"type":"emoji","emoji":"👍"}],"is_big":true}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK || len(gateway.reactions) != 1 || gateway.reactions[0].Emoticon != "👍" || !gateway.big {
		t.Fatalf("resp=%s gateway=%+v", rec.Body.String(), gateway)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "setMessageReaction", `{"chat_id":2001,"message_id":3,"reaction":[{"type":"custom_emoji","custom_emoji_id":"5368324170671202286"}]}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK || gateway.reactions[0].DocumentID != 5368324170671202286 {
		t.Fatalf("custom: resp=%s", rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "setMessageReaction", `{"chat_id":2001,"message_id":3}`)
	if resp := decodeMsgsResponse(t, rec); !resp.OK || len(gateway.reactions) != 0 {
		t.Fatalf("clear: resp=%s", rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "setMessageReaction", `{"chat_id":2001,"message_id":3,"reaction":[{"type":"paid"}]}`)
	wantMsgsError(t, rec, http.StatusBadRequest, "REACTION_INVALID")
}

func TestReplyParametersAcceptUsernameChat(t *testing.T) {
	opts, err := parseSendOptions(map[string]string{"reply_parameters": `{"message_id":4,"chat_id":"@somechannel"}`})
	if err != nil || opts.Reply.ChatUsername != "somechannel" || opts.Reply.ChatID != 0 || opts.Reply.MessageID != 4 {
		t.Fatalf("opts=%+v err=%v", opts.Reply, err)
	}
}

func TestSendVideoCarriesThumbnailCoverAndStreaming(t *testing.T) {
	bots, gateway, h := newMsgsTestHandler()
	rec := postMultipart(t, h, bots.profile, "sendVideo",
		map[string]string{"chat_id": "2001", "start_timestamp": "15", "supports_streaming": "false", "cover": "attach://cov"},
		map[string][]byte{"video": []byte("video-bytes"), "thumbnail": []byte("thumb"), "cov": []byte("cover")})
	if resp := decodeMsgsResponse(t, rec); !resp.OK {
		t.Fatalf("resp=%s", rec.Body.String())
	}
	file := gateway.sendMediaInput.File
	if string(file.Thumbnail) != "thumb" || file.Cover == nil || string(file.Cover.Bytes) != "cover" || file.StartTimestamp != 15 ||
		!file.SupportsStreamingSet || file.SupportsStreaming {
		t.Fatalf("file = %+v", file)
	}
}

func TestMessageProjectsExternalReplyAndVideoCover(t *testing.T) {
	msg := domain.Message{
		ID: 3, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}, Date: 1_900_000_000,
		ReplyTo: &domain.MessageReply{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 1234}, MessageID: 77},
		Media: &domain.MessageMedia{
			Kind:           domain.MessageMediaKindDocument,
			Video:          true,
			Document:       &domain.Document{ID: 8400, MimeType: "video/mp4", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrVideo, W: 10, H: 10, Duration: 3}}},
			VideoCover:     &domain.Photo{ID: 8300, Sizes: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "x", W: 10, H: 10, Size: 5}}},
			VideoTimestamp: 2,
		},
	}
	out := apiMessage(msg, nil)
	if _, ok := out["reply_to_message"]; ok {
		t.Fatalf("reply_to_message set for a reply to another chat: %v", out)
	}
	external, _ := out["external_reply"].(map[string]any)
	origin, _ := external["origin"].(map[string]any)
	if external["message_id"] != 77 || external["chat"] == nil || origin["type"] != "channel" {
		t.Fatalf("external_reply = %#v", external)
	}
	video, _ := out["video"].(map[string]any)
	if video["start_timestamp"] != 2 || video["cover"] == nil {
		t.Fatalf("video = %#v", video)
	}
	// A reply in the same chat stays reply_to_message.
	msg.ReplyTo = &domain.MessageReply{Peer: msg.Peer, MessageID: 2}
	if out = apiMessage(msg, nil); out["external_reply"] != nil || out["reply_to_message"] == nil {
		t.Fatalf("same-chat reply projected as %v", out)
	}
}
