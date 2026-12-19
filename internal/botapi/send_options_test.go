package botapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

func newSendOptionsTestHandler() (*fakeBotAPIBots, *fakeBotAPIGateway, http.Handler) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeBotAPIGateway{
		self:             domain.User{ID: 1001, FirstName: "Bot", Bot: true},
		sendMessage:      domain.Message{ID: 9, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}, From: domain.Peer{Type: domain.PeerTypeUser, ID: 1001}, Out: true, Body: "x"},
		sendMediaMessage: domain.Message{ID: 10, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}, From: domain.Peer{Type: domain.PeerTypeUser, ID: 1001}, Out: true},
		ephemeralMessage: domain.EphemeralMessage{
			ID: 77, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 3001},
			SenderUserID: 1001, ReceiverUserID: 2001, Date: 1_900_000_000,
			Content: domain.EphemeralContent{Message: "sent"},
		},
	}
	return bots, gateway, (&handler{bots: bots, gateway: gateway}).routes()
}

// Audit P1-2, P1-3, P1-13, P2-19: the shared send options of sendMessage.
func TestSendMessageParsesSendOptions(t *testing.T) {
	tests := []struct {
		name string
		body string
		want domain.BotAPISendOptions
		err  string
	}{
		{name: "defaults", body: `{"chat_id":2001,"text":"x"}`},
		{
			name: "legacy reply and preview fields",
			body: `{"chat_id":2001,"text":"x","reply_to_message_id":5,"allow_sending_without_reply":true,"disable_web_page_preview":true}`,
			want: domain.BotAPISendOptions{
				Reply:       domain.BotAPIReplyParameters{MessageID: 5, AllowSendingWithoutReply: true},
				LinkPreview: domain.BotAPILinkPreviewOptions{Disabled: true},
			},
		},
		{
			// TDLib: reply_parameters wins over the legacy fields, and
			// link_preview_options over disable_web_page_preview.
			name: "reply_parameters and link_preview_options win",
			body: `{"chat_id":2001,"text":"x","reply_to_message_id":5,"disable_web_page_preview":true,
				"reply_parameters":{"message_id":7,"chat_id":"-1001234","allow_sending_without_reply":true,"quote":"<b>hi</b>","quote_parse_mode":"HTML","quote_position":3},
				"link_preview_options":{"url":"https://example.com","prefer_large_media":true,"show_above_text":true}}`,
			want: domain.BotAPISendOptions{
				Reply: domain.BotAPIReplyParameters{
					MessageID: 7, ChatID: -1001234, AllowSendingWithoutReply: true, Quote: "hi", QuotePosition: 3,
					QuoteEntities: []domain.MessageEntity{{Type: domain.MessageEntityBold, Offset: 0, Length: 2}},
				},
				LinkPreview: domain.BotAPILinkPreviewOptions{URL: "https://example.com", PreferLargeMedia: true, ShowAboveText: true},
			},
		},
		{
			name: "reply_parameters as a JSON string, disabled preview",
			body: `{"chat_id":2001,"text":"x","reply_parameters":"{\"message_id\":4}","link_preview_options":{"is_disabled":true}}`,
			want: domain.BotAPISendOptions{Reply: domain.BotAPIReplyParameters{MessageID: 4}, LinkPreview: domain.BotAPILinkPreviewOptions{Disabled: true}},
		},
		{
			name: "message options",
			body: `{"chat_id":2001,"text":"x","disable_notification":true,"protect_content":true,"message_thread_id":12,"message_effect_id":"5104841245755180586","allow_paid_broadcast":true,"direct_messages_topic_id":3}`,
			want: domain.BotAPISendOptions{Silent: true, NoForwards: true, TopMessageID: 12, EffectID: 5104841245755180586, DirectMessagesTopicID: 3}, // wave4-content: topic
		},
		{name: "negative thread is no thread", body: `{"chat_id":2001,"text":"x","message_thread_id":-3}`},
		{name: "business connection", body: `{"chat_id":2001,"text":"x","business_connection_id":"abc"}`, err: "BUSINESS_CONNECTION_INVALID"},
		// wave4-content: suggested posts (Stars only).
		{name: "suggested post", body: `{"chat_id":2001,"text":"x","suggested_post_parameters":{"price":{"currency":"XTR","amount":5},"send_date":1900000000}}`,
			want: domain.BotAPISendOptions{SuggestedPost: &domain.SuggestedPost{Price: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: 5}, ScheduleDate: 1900000000}}},
		{name: "empty suggested post", body: `{"chat_id":2001,"text":"x","suggested_post_parameters":{}}`, want: domain.BotAPISendOptions{SuggestedPost: &domain.SuggestedPost{}}},
		{name: "suggested post in TON", body: `{"chat_id":2001,"text":"x","suggested_post_parameters":{"price":{"currency":"TON","amount":10000000}}}`, err: "SUGGESTED_POST_CURRENCY_UNSUPPORTED"},
		{name: "suggested post too cheap", body: `{"chat_id":2001,"text":"x","suggested_post_parameters":{"price":{"currency":"XTR","amount":4}}}`, err: "SUGGESTED_POST_AMOUNT_INVALID"},
		{name: "reply to a checklist task", body: `{"chat_id":2001,"text":"x","reply_parameters":{"message_id":4,"checklist_task_id":2}}`, err: "TODO_ITEM_ID_INVALID"},
		{name: "bad topic", body: `{"chat_id":2001,"text":"x","direct_messages_topic_id":"x"}`, err: "DIRECT_MESSAGES_TOPIC_ID_INVALID"},
		{name: "bad effect", body: `{"chat_id":2001,"text":"x","message_effect_id":"fire"}`, err: "EFFECT_ID_INVALID"},
		{name: "bad reply_parameters", body: `{"chat_id":2001,"text":"x","reply_parameters":"[1]"}`, err: "REPLY_PARAMETERS_INVALID"},
		{name: "reply to both", body: `{"chat_id":2001,"text":"x","reply_parameters":{"message_id":1,"ephemeral_message_id":2}}`, err: "REPLY_PARAMETERS_INVALID"},
		{name: "public reply to an ephemeral message", body: `{"chat_id":2001,"text":"x","reply_parameters":{"ephemeral_message_id":2}}`, err: "USER_ID_INVALID"},
		{name: "bad reply chat", body: `{"chat_id":2001,"text":"x","reply_parameters":{"message_id":1,"chat_id":"someone"}}`, err: "CHAT_ID_INVALID"},
		{name: "bad preview", body: `{"chat_id":2001,"text":"x","link_preview_options":"yes"}`, err: "LINK_PREVIEW_OPTIONS_INVALID"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			bots, gateway, h := newSendOptionsTestHandler()
			rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", test.body)
			if test.err != "" {
				if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), wantAPIDesc(400, test.err)) || gateway.sendCalled {
					t.Fatalf("status=%d body=%s sent=%v, want 400 %s", rec.Code, rec.Body.String(), gateway.sendCalled, test.err)
				}
				return
			}
			if rec.Code != http.StatusOK || !gateway.sendCalled {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			got, _ := json.Marshal(gateway.sendOptions)
			want, _ := json.Marshal(test.want)
			if string(got) != string(want) {
				t.Fatalf("options = %s\nwant      %s", got, want)
			}
		})
	}
}

// Audit P0-7: ephemeral_message_parameters routes the send to the ephemeral
// path, and an ephemeral request is never posted publicly.
func TestEphemeralMessageParametersNeverFallBackToPublic(t *testing.T) {
	t.Run("object form", func(t *testing.T) {
		bots, gateway, h := newSendOptionsTestHandler()
		rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":-1000000003001,"text":"psst",
			"ephemeral_message_parameters":{"receiver_user_id":2001,"callback_query_id":"991"}}`)
		if rec.Code != http.StatusOK || gateway.sendCalled || len(gateway.ephemeralSends) != 1 {
			t.Fatalf("status=%d body=%s public=%v ephemeral=%d", rec.Code, rec.Body.String(), gateway.sendCalled, len(gateway.ephemeralSends))
		}
		if sent := gateway.ephemeralSends[0]; sent.ReceiverUserID != 2001 || sent.CallbackQueryID != 991 || sent.Text != "psst" {
			t.Fatalf("ephemeral send = %+v", sent)
		}
	})
	t.Run("object overrides top-level fields", func(t *testing.T) {
		bots, gateway, h := newSendOptionsTestHandler()
		rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":-1000000003001,"text":"psst","receiver_user_id":5,
			"ephemeral_message_parameters":"{\"receiver_user_id\":2001}"}`)
		if rec.Code != http.StatusOK || len(gateway.ephemeralSends) != 1 || gateway.ephemeralSends[0].ReceiverUserID != 2001 {
			t.Fatalf("status=%d body=%s sends=%+v", rec.Code, rec.Body.String(), gateway.ephemeralSends)
		}
	})
	t.Run("ephemeral reply", func(t *testing.T) {
		bots, gateway, h := newSendOptionsTestHandler()
		rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":-1000000003001,"text":"psst",
			"ephemeral_message_parameters":{"receiver_user_id":2001},"reply_parameters":{"ephemeral_message_id":44}}`)
		if rec.Code != http.StatusOK || len(gateway.ephemeralSends) != 1 || gateway.ephemeralSends[0].ReplyToEphemeralID != 44 {
			t.Fatalf("status=%d body=%s sends=%+v", rec.Code, rec.Body.String(), gateway.ephemeralSends)
		}
	})
	for _, test := range []struct{ name, body, err string }{
		{"callback query only", `{"chat_id":-1000000003001,"text":"psst","ephemeral_message_parameters":{"callback_query_id":"991"}}`, "USER_ID_INVALID"},
		{"top-level callback query only", `{"chat_id":-1000000003001,"text":"psst","callback_query_id":"991"}`, "USER_ID_INVALID"},
		{"empty receiver", `{"chat_id":-1000000003001,"text":"psst","ephemeral_message_parameters":{"receiver_user_id":0,"callback_query_id":"7"}}`, "USER_ID_INVALID"},
		{"bad object", `{"chat_id":-1000000003001,"text":"psst","ephemeral_message_parameters":"nope"}`, "EPHEMERAL_MESSAGE_PARAMETERS_INVALID"},
		{"public reply", `{"chat_id":-1000000003001,"text":"psst","ephemeral_message_parameters":{"receiver_user_id":2001},"reply_parameters":{"message_id":3}}`, "REPLY_PARAMETERS_INVALID"},
		{"rich message", `{"chat_id":-1000000003001,"rich_message":{"blocks":[]},"ephemeral_message_parameters":{"receiver_user_id":2001}}`, "RICH_MESSAGE_OPTION_UNSUPPORTED"},
	} {
		t.Run(test.name, func(t *testing.T) {
			bots, gateway, h := newSendOptionsTestHandler()
			method := "sendMessage"
			if strings.Contains(test.body, "rich_message") {
				method = "sendRichMessage"
			}
			rec := performBotAPIRequest(t, h, bots.profile, method, test.body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), wantAPIDesc(400, test.err)) {
				t.Fatalf("status=%d body=%s, want 400 %s", rec.Code, rec.Body.String(), test.err)
			}
			if gateway.sendCalled || gateway.sendRichCalled || len(gateway.ephemeralSends) != 0 {
				t.Fatalf("a refused ephemeral request was sent: public=%v rich=%v ephemeral=%d", gateway.sendCalled, gateway.sendRichCalled, len(gateway.ephemeralSends))
			}
		})
	}
}

// Audit P0-2: sendLocation, sendVenue and sendContact are ordinary messages.
func TestSendDirectMediaCallsGateway(t *testing.T) {
	tests := []struct {
		method string
		body   string
		check  func(*domain.MessageMedia) bool
		err    string
	}{
		{"sendLocation", `{"chat_id":2001,"latitude":50.45,"longitude":30.52,"horizontal_accuracy":20}`, func(m *domain.MessageMedia) bool {
			return m.Kind == domain.MessageMediaKindGeo && m.Geo != nil && m.Geo.Lat == 50.45 && m.Geo.AccuracyRadius == 20
		}, ""},
		{"sendLocation", `{"chat_id":2001,"latitude":50.45,"longitude":30.52,"live_period":900,"heading":90,"proximity_alert_radius":100}`, func(m *domain.MessageMedia) bool {
			return m.Kind == domain.MessageMediaKindGeoLive && m.GeoLive != nil && m.GeoLive.Period == 900 && m.GeoLive.Heading == 90 && m.GeoLive.ProximityNotificationRadius == 100
		}, ""},
		{"sendLocation", `{"chat_id":2001,"latitude":1,"longitude":2,"live_period":2147483647}`, func(m *domain.MessageMedia) bool {
			return m.Kind == domain.MessageMediaKindGeoLive && m.GeoLive.Period == 0x7FFFFFFF
		}, ""},
		{"sendLocation", `{"chat_id":2001,"latitude":1,"longitude":2,"live_period":30}`, nil, "MEDIA_INVALID"},
		{"sendLocation", `{"chat_id":2001,"latitude":91,"longitude":2}`, nil, "MEDIA_INVALID"},
		{"sendVenue", `{"chat_id":2001,"latitude":1,"longitude":2,"title":"Office","address":"Main st","foursquare_id":"4b"}`, func(m *domain.MessageMedia) bool {
			return m.Kind == domain.MessageMediaKindVenue && m.Venue != nil && m.Venue.Title == "Office" && m.Venue.Provider == "foursquare" && m.Venue.VenueID == "4b"
		}, ""},
		{"sendContact", `{"chat_id":2001,"phone_number":"+100","first_name":"Alice","last_name":"B"}`, func(m *domain.MessageMedia) bool {
			return m.Kind == domain.MessageMediaKindContact && m.Contact != nil && m.Contact.PhoneNumber == "+100" && m.Contact.LastName == "B"
		}, ""},
		{"sendContact", `{"chat_id":2001,"first_name":"Alice"}`, nil, "MEDIA_INVALID"},
	}
	for _, test := range tests {
		t.Run(test.method, func(t *testing.T) {
			bots, gateway, h := newSendOptionsTestHandler()
			body := strings.TrimSuffix(test.body, "}") + `,"protect_content":true,"reply_parameters":{"message_id":3},"reply_markup":{"inline_keyboard":[[{"text":"Go","url":"https://example.com"}]]}}`
			rec := performBotAPIRequest(t, h, bots.profile, test.method, body)
			if test.err != "" {
				if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), wantAPIDesc(400, test.err)) || gateway.sendMediaCalled {
					t.Fatalf("status=%d body=%s, want 400 %s", rec.Code, rec.Body.String(), test.err)
				}
				return
			}
			if rec.Code != http.StatusOK || !gateway.sendMediaCalled {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			input := gateway.sendMediaInput
			if input.DirectMedia == nil || !test.check(input.DirectMedia) {
				t.Fatalf("%s media = %+v", test.method, input.DirectMedia)
			}
			if !gateway.sendMediaOptions.NoForwards || gateway.sendMediaOptions.Reply.MessageID != 3 || gateway.sendMediaMarkup == nil {
				t.Fatalf("%s options = %+v markup = %+v", test.method, gateway.sendMediaOptions, gateway.sendMediaMarkup)
			}
		})
	}
}

// Audit P0-1: sendSticker and sendVideoNote take no caption; the other file
// methods pass caption, spoiler and caption placement through.
func TestSendMediaCaptionAndMediaOptions(t *testing.T) {
	documentID := encodeBotAPIFileID("doc:7001")
	for _, test := range []struct {
		method, field, kind string
		caption             bool
	}{
		{"sendVideo", "video", "video", true},
		{"sendAnimation", "animation", "animation", true},
		{"sendAudio", "audio", "audio", true},
		{"sendVoice", "voice", "voice", true},
		{"sendVideoNote", "video_note", "video_note", false},
		{"sendSticker", "sticker", "sticker", false},
	} {
		t.Run(test.method, func(t *testing.T) {
			bots, gateway, h := newSendOptionsTestHandler()
			body := `{"chat_id":2001,"` + test.field + `":"` + documentID + `","caption":"<b>c</b>","parse_mode":"HTML","has_spoiler":true,"show_caption_above_media":true,"disable_notification":true}`
			rec := performBotAPIRequest(t, h, bots.profile, test.method, body)
			if rec.Code != http.StatusOK || !gateway.sendMediaCalled {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			input := gateway.sendMediaInput
			if input.Kind != test.kind || input.File.LocationKey != "doc:7001" {
				t.Fatalf("input = %+v", input)
			}
			if test.caption && (input.Caption != "c" || len(input.Entities) != 1) {
				t.Fatalf("caption = %q entities = %+v", input.Caption, input.Entities)
			}
			if !test.caption && (input.Caption != "" || len(input.Entities) != 0) {
				t.Fatalf("%s kept a caption: %q", test.method, input.Caption)
			}
			if opts := gateway.sendMediaOptions; !opts.Spoiler || !opts.InvertMedia || !opts.Silent {
				t.Fatalf("options = %+v", opts)
			}
		})
	}
}
