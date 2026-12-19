package botapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

func parseInlineResultForTest(t *testing.T, raw string) domain.BotAPIInlineResult {
	t.Helper()
	out, err := inlineQueryResultFromAPI(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	return out
}

func TestInlineQueryResultURLMediaTypes(t *testing.T) {
	cases := []struct {
		raw, wantType, wantMime string
	}{
		{`{"type":"photo","id":"1","photo_url":"https://x.test/a.jpg","thumbnail_url":"https://x.test/t.jpg","caption":"<b>hi</b>","parse_mode":"HTML"}`, "photo", "image/jpeg"},
		{`{"type":"gif","id":"2","gif_url":"https://x.test/a.gif","thumbnail_url":"https://x.test/t.jpg"}`, "gif", "image/gif"},
		{`{"type":"mpeg4_gif","id":"3","mpeg4_url":"https://x.test/a.mp4","thumbnail_url":"https://x.test/t.jpg"}`, "gif", "video/mp4"},
		{`{"type":"video","id":"4","video_url":"https://x.test/a.mp4","mime_type":"video/mp4","thumbnail_url":"https://x.test/t.jpg","title":"V"}`, "video", "video/mp4"},
		{`{"type":"audio","id":"5","audio_url":"https://x.test/a.mp3","title":"A","performer":"P"}`, "audio", "audio/mpeg"},
		{`{"type":"voice","id":"6","voice_url":"https://x.test/a.ogg","title":"V"}`, "voice", "audio/ogg"},
		{`{"type":"document","id":"7","document_url":"https://x.test/f.pdf","mime_type":"application/pdf","title":"D"}`, "file", "application/pdf"},
	}
	for _, tc := range cases {
		out := parseInlineResultForTest(t, tc.raw)
		if out.Result.Type != tc.wantType || !out.Result.MediaAuto || out.Result.Content == nil || out.Result.Content.MimeType != tc.wantMime {
			t.Fatalf("%s -> %+v", tc.raw, out.Result)
		}
	}
	photo := parseInlineResultForTest(t, cases[0].raw)
	if photo.Result.Message != "hi" || len(photo.Result.Entities) != 1 || photo.Result.Thumb == nil {
		t.Fatalf("photo caption = %+v", photo.Result)
	}
	doc := parseInlineResultForTest(t, cases[6].raw)
	if attrs := doc.Result.Content.Attributes; len(attrs) != 1 || attrs[0].FileName != "f.pdf" {
		t.Fatalf("document attributes = %+v", attrs)
	}
}

func TestInlineQueryResultCachedAndInlineContent(t *testing.T) {
	fileID := base64.RawURLEncoding.EncodeToString([]byte("doc:55"))
	cached := parseInlineResultForTest(t, `{"type":"sticker","id":"s","sticker_file_id":"`+fileID+`"}`)
	if cached.LocationKey != "doc:55" || cached.Result.Type != "sticker" || cached.Result.MediaAuto {
		t.Fatalf("cached sticker = %+v", cached)
	}
	photoID := base64.RawURLEncoding.EncodeToString([]byte("photo:9:x"))
	asText := parseInlineResultForTest(t, `{"type":"photo","id":"p","photo_file_id":"`+photoID+`","input_message_content":{"message_text":"just text"}}`)
	if asText.LocationKey != "" || asText.Result.Type != "article" || asText.Result.Message != "just text" {
		t.Fatalf("cached photo with text = %+v", asText)
	}
	urlText := parseInlineResultForTest(t, `{"type":"photo","id":"q","photo_url":"https://x.test/a.jpg","thumbnail_url":"https://x.test/t.jpg","input_message_content":{"message_text":"hey"}}`)
	if urlText.Result.MediaAuto || urlText.Result.Content == nil || urlText.Result.Message != "hey" || urlText.Result.Type != "photo" {
		t.Fatalf("url photo with text = %+v", urlText.Result)
	}
	venue := parseInlineResultForTest(t, `{"type":"article","id":"v","title":"T","input_message_content":{"latitude":1.5,"longitude":2.5,"title":"Cafe","address":"Main st"}}`)
	if venue.Result.Type != "venue" || venue.Result.Media == nil || venue.Result.Media.Venue.Title != "Cafe" {
		t.Fatalf("venue content = %+v", venue.Result)
	}
	location := parseInlineResultForTest(t, `{"type":"location","id":"l","latitude":10,"longitude":20,"title":"Here"}`)
	if location.Result.Type != "geo" || location.Result.Media.Geo.Lat != 10 {
		t.Fatalf("location = %+v", location.Result)
	}
	contact := parseInlineResultForTest(t, `{"type":"contact","id":"c","phone_number":"+100","first_name":"Ann"}`)
	if contact.Result.Media.Contact.FirstName != "Ann" || contact.Result.Title != "Ann" {
		t.Fatalf("contact = %+v", contact.Result)
	}
}

func TestInlineQueryResultErrors(t *testing.T) {
	cases := map[string]string{
		`{"type":"article","id":"","input_message_content":{"message_text":"x"}}`: "RESULT_ID_EMPTY",
		`{"type":"article","id":"a"}`:                                 "MESSAGE_EMPTY",
		`{"type":"photo","id":"p","photo_url":"http://x.test/a.jpg"}`: "WEBDOCUMENT_URL_INVALID",
		`{"type":"game","id":"g","game_short_name":"x"}`:              "GAME_SHORT_NAME_INVALID",
		`{"type":"sticker","id":"s","sticker_file_id":"bad"}`:         "FILE_ID_INVALID",
		`{"type":"video","id":"v","video_url":"https://x.test/v","mime_type":"text/html","thumbnail_url":"https://x.test/t.jpg","title":"V"}`:        "MESSAGE_EMPTY",
		`{"type":"article","id":"i","title":"T","input_message_content":{"title":"T","description":"D","payload":"p","currency":"XTR","prices":[]}}`: "INLINE_INVOICE_UNSUPPORTED",
	}
	for raw, want := range cases {
		if _, err := inlineQueryResultFromAPI(json.RawMessage(raw)); err == nil || err.Error() != want {
			t.Fatalf("%s: err = %v, want %s", raw, err, want)
		}
	}
}

func TestInlineAnswerFromAPI(t *testing.T) {
	answer, err := inlineAnswerFromAPI(map[string]string{
		"inline_query_id": "123",
		"results":         `[{"type":"photo","id":"1","photo_url":"https://x.test/a.jpg","thumbnail_url":"https://x.test/t.jpg"}]`,
		"cache_time":      "10",
		"is_personal":     "true",
		"next_offset":     "20",
		"button":          `{"text":"Open","web_app":{"url":"https://app.test/"}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if answer.QueryID != 123 || answer.CacheTime != 10 || !answer.IsPersonal || answer.NextOffset != "20" ||
		!answer.Gallery || answer.SwitchWeb == nil || answer.SwitchWeb.URL != "https://app.test/" || len(answer.Results) != 1 {
		t.Fatalf("answer = %+v", answer)
	}
	legacy, err := inlineAnswerFromAPI(map[string]string{
		"inline_query_id": "5", "results": `[]`, "switch_pm_text": "Go", "switch_pm_parameter": "start",
	})
	if err != nil || legacy.SwitchPM == nil || legacy.SwitchPM.StartParam != "start" || legacy.CacheTime != 300 {
		t.Fatalf("legacy switch_pm = %+v, %v", legacy, err)
	}
	if _, err := inlineAnswerFromAPI(map[string]string{"inline_query_id": "5",
		"results": `[{"type":"article","id":"x","input_message_content":{"message_text":"a"}},{"type":"article","id":"x","input_message_content":{"message_text":"b"}}]`,
	}); err == nil || err.Error() != "RESULT_ID_DUPLICATE" {
		t.Fatalf("duplicate ids err = %v", err)
	}
	if _, err := inlineAnswerFromAPI(map[string]string{"inline_query_id": "x"}); err == nil || err.Error() != "QUERY_ID_INVALID" {
		t.Fatalf("bad query id err = %v", err)
	}
}

type fakeInlineGateway struct {
	GatewayService
	answer   domain.BotAPIInlineAnswer
	resolved []domain.BotAPIInlineResult
}

func (g *fakeInlineGateway) BotAPIAnswerInlineQuery(_ context.Context, _ int64, answer domain.BotAPIInlineAnswer) error {
	g.answer = answer
	return nil
}

func (g *fakeInlineGateway) BotAPIResolveInlineResult(_ context.Context, _ int64, result domain.BotAPIInlineResult) (domain.BotInlineResult, error) {
	g.resolved = append(g.resolved, result)
	out := result.Result
	if result.LocationKey != "" {
		out.Media = &domain.MessageMedia{Kind: domain.MessageMediaKindPhoto, Photo: &domain.Photo{ID: 9}}
	}
	return out, nil
}

func TestAnswerInlineQueryHTTP(t *testing.T) {
	gateway := &fakeInlineGateway{}
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "answerInlineQuery", `{
		"inline_query_id": "42",
		"results": [{"type":"article","id":"a","title":"A","input_message_content":{"message_text":"hi"}}],
		"button": {"text":"Settings","start_parameter":"cfg"}
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if gateway.answer.QueryID != 42 || len(gateway.answer.Results) != 1 || gateway.answer.SwitchPM == nil {
		t.Fatalf("answer = %+v", gateway.answer)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "answerInlineQuery", `{"inline_query_id":"42","results":[{"type":"nope","id":"a"}]}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "RESULT_TYPE_INVALID") {
		t.Fatalf("bad result: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAnswerWebAppQueryAcceptsCachedPhoto(t *testing.T) {
	gateway := &fakeInlineGateway{}
	webapps := &fakeWebAppService{}
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	h := (&handler{bots: bots, webapps: webapps, gateway: gateway}).routes()
	fileID := base64.RawURLEncoding.EncodeToString([]byte("photo:9:x"))
	rec := performBotAPIRequest(t, h, bots.profile, "answerWebAppQuery", `{
		"web_app_query_id": "q",
		"result": {"type":"photo","id":"p","photo_file_id":"`+fileID+`","caption":"cap"}
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	got := webapps.answerResult
	if got.Media == nil || got.Media.Photo == nil || got.Message != "cap" || len(gateway.resolved) != 1 {
		t.Fatalf("result = %+v", got)
	}
}
