package botapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/rpc"
)

// wave3-paidmedia handler and projection tests.

var _ PaidMediaGatewayService = (*rpc.Router)(nil)

type fakePaidMediaGateway struct {
	fakeBotAPIGateway
	input  domain.BotAPIPaidMediaInput
	chatID int64
	calls  int
	reply  domain.Message
}

func (f *fakePaidMediaGateway) BotAPISendPaidMedia(_ context.Context, _ int64, chatID int64, input domain.BotAPIPaidMediaInput, _ *domain.MessageReplyMarkup, _ domain.BotAPISendOptions) (domain.Message, error) {
	f.calls++
	f.input, f.chatID = input, chatID
	return f.reply, nil
}

func testPaidPhoto(id int64) domain.MessageMedia {
	return domain.MessageMedia{Kind: domain.MessageMediaKindPhoto, Photo: &domain.Photo{
		ID: id, AccessHash: 7, DCID: 1, Date: 1,
		Sizes: []domain.PhotoSize{
			{Kind: domain.PhotoSizeKindStripped, Type: "i", Bytes: []byte{1, 2, 3}},
			{Kind: domain.PhotoSizeKindDefault, Type: "x", W: 800, H: 600, Size: 1000},
		},
	}}
}

func testPaidVideo(id int64) domain.MessageMedia {
	return domain.MessageMedia{Kind: domain.MessageMediaKindDocument, Video: true, Document: &domain.Document{
		ID: id, AccessHash: 9, DCID: 1, MimeType: "video/mp4", Size: 5000,
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrVideo, W: 640, H: 360, Duration: 12}},
	}}
}

func testPaidMediaMessage(owner int64, peer domain.Peer, payee domain.Peer) domain.Message {
	return domain.Message{
		ID: 7, OwnerUserID: owner, Peer: peer, From: domain.Peer{Type: domain.PeerTypeUser, ID: 1001},
		Date: 100, Body: "secret set",
		Media: &domain.MessageMedia{Kind: domain.MessageMediaKindPaidMedia, PaidMedia: &domain.MessagePaidMedia{
			ID: 55, Stars: 30, Items: []domain.MessageMedia{testPaidPhoto(301), testPaidVideo(302)},
			PayeeType: payee.Type, PayeeID: payee.ID, Payload: "order-1",
		}},
	}
}

func TestSendPaidMediaHandler(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakePaidMediaGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	tooMany := make([]string, 11)
	for i := range tooMany {
		tooMany[i] = `{"type":"photo","media":"https://img.example/a.jpg"}`
	}
	refused := []struct{ body, want string }{
		{`{"chat_id":5,"star_count":0,"media":[{"type":"photo","media":"https://img.example/a.jpg"}]}`, "STARS_AMOUNT_INVALID"},
		{`{"chat_id":5,"star_count":25001,"media":[{"type":"photo","media":"https://img.example/a.jpg"}]}`, "STARS_AMOUNT_INVALID"},
		{`{"chat_id":5,"star_count":10,"media":"x"}`, "can't parse input paid media JSON object"},
		{`{"chat_id":5,"star_count":10,"media":[5]}`, "can't parse InputPaidMedia: expected an Object"},
		{`{"chat_id":5,"star_count":10,"media":[{"type":"animation","media":"https://img.example/a.jpg"}]}`, `can't parse InputPaidMedia: type \"animation\" is unsupported`},
		{`{"chat_id":5,"star_count":10,"media":[{"type":"photo"}]}`, "can't parse InputPaidMedia: media not found"},
		{`{"chat_id":5,"star_count":10,"media":[]}`, "MEDIA_INVALID"},
		{`{"chat_id":5,"star_count":10,"media":[` + strings.Join(tooMany, ",") + `]}`, "MEDIA_INVALID"},
		{`{"chat_id":5,"star_count":10,"media":[{"type":"photo","media":"https://img.example/a.jpg"}],"payload":"` + strings.Repeat("p", 129) + `"}`, "PAYLOAD_INVALID"},
	}
	for _, tc := range refused {
		rec := performBotAPIRequest(t, h, bots.profile, "sendPaidMedia", tc.body)
		if rec.Code != http.StatusBadRequest || !bytes.Contains(rec.Body.Bytes(), []byte(tc.want)) {
			t.Fatalf("%s: status=%d body=%s", tc.want, rec.Code, rec.Body.String())
		}
	}
	if gateway.calls != 0 {
		t.Fatalf("gateway called for refused requests")
	}

	// The bot's own paid media comes back unlocked, with the caption.
	gateway.reply = testPaidMediaMessage(1001, domain.Peer{Type: domain.PeerTypeUser, ID: 5}, domain.Peer{Type: domain.PeerTypeUser, ID: 1001})
	gateway.reply.Out = true
	rec := performBotAPIRequest(t, h, bots.profile, "sendPaidMedia",
		`{"chat_id":5,"star_count":30,"payload":"order-1","caption":"secret set","show_caption_above_media":true,"media":[{"type":"photo","media":"https://img.example/a.jpg"},{"type":"video","media":"https://img.example/b.mp4","duration":12}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("send: %d %s", rec.Code, rec.Body.String())
	}
	in := gateway.input
	if gateway.chatID != 5 || in.StarCount != 30 || in.Payload != "order-1" || in.Caption != "secret set" || !in.InvertMedia ||
		len(in.Items) != 2 || in.Items[0].Kind != "photo" || in.Items[1].Kind != "video" || in.Items[1].File.Duration != 12 {
		t.Fatalf("input = %+v", in)
	}
	var resp apiResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	var msg struct {
		Caption   string `json:"caption"`
		Text      string `json:"text"`
		PaidMedia struct {
			StarCount int              `json:"star_count"`
			PaidMedia []map[string]any `json:"paid_media"`
		} `json:"paid_media"`
	}
	if err := json.Unmarshal(resp.Result, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Caption != "secret set" || msg.Text != "" || msg.PaidMedia.StarCount != 30 || len(msg.PaidMedia.PaidMedia) != 2 ||
		msg.PaidMedia.PaidMedia[0]["type"] != "photo" || msg.PaidMedia.PaidMedia[1]["type"] != "video" {
		t.Fatalf("message = %s", resp.Result)
	}
}

func TestAPIMessagePaidMediaLockedForOthers(t *testing.T) {
	channel := domain.Peer{Type: domain.PeerTypeChannel, ID: 777}
	cases := []struct {
		name     string
		msg      domain.Message
		unlocked bool
	}{
		{"bot's own private message", testPaidMediaMessage(1001, domain.Peer{Type: domain.PeerTypeUser, ID: 5}, domain.Peer{Type: domain.PeerTypeUser, ID: 1001}), true},
		{"another bot's media forwarded to this bot", testPaidMediaMessage(2002, domain.Peer{Type: domain.PeerTypeUser, ID: 5}, domain.Peer{Type: domain.PeerTypeUser, ID: 1001}), false},
		{"post in the paid channel", testPaidMediaMessage(1001, channel, channel), true},
		{"channel media forwarded elsewhere", testPaidMediaMessage(1001, domain.Peer{Type: domain.PeerTypeChannel, ID: 888}, channel), false},
	}
	for _, tc := range cases {
		out := apiMessage(tc.msg, nil)
		raw, _ := json.Marshal(out)
		info, ok := out["paid_media"].(map[string]any)
		if !ok {
			t.Fatalf("%s: no paid_media in %s", tc.name, raw)
		}
		items := info["paid_media"].([]map[string]any)
		for _, item := range items {
			preview := item["type"] == "preview"
			if preview == tc.unlocked {
				t.Fatalf("%s: item %v", tc.name, item)
			}
		}
		if !tc.unlocked {
			// No file of a locked media reaches the bot.
			if bytes.Contains(raw, []byte("file_id")) || bytes.Contains(raw, []byte("file_unique_id")) {
				t.Fatalf("%s: locked media leaks a file: %s", tc.name, raw)
			}
			if items[0]["width"] != 800 || items[1]["duration"] != 12 {
				t.Fatalf("%s: preview = %v", tc.name, items)
			}
		}
		if out["caption"] != "secret set" {
			t.Fatalf("%s: caption = %v", tc.name, out["caption"])
		}
		if bytes.Contains(raw, []byte("order-1")) {
			t.Fatalf("%s: the payload leaked into the message: %s", tc.name, raw)
		}
	}
}

func TestPurchasedPaidMediaUpdate(t *testing.T) {
	event := domain.UpdateEvent{
		Type: domain.UpdateEventBotAPIEvent, BotAPIUpdateID: 42, BotAPIEventKind: domain.BotAPIUpdatePurchasedPaidMedia,
		BotAPIEvent: &domain.BotAPIEvent{Key: "paid-media:pm-1", ActorUserID: 5, Date: 100,
			PaidMediaPurchased: &domain.BotAPIPaidMediaPurchased{Payload: "order-1"}},
		Users: []domain.User{{ID: 5, FirstName: "Buyer"}},
	}
	out, key, ok := apiUpdate(event)
	if !ok || key != "purchased_paid_media" {
		t.Fatalf("update = %v %q %v", out, key, ok)
	}
	body := out["purchased_paid_media"].(map[string]any)
	if body["paid_media_payload"] != "order-1" || body["from"].(map[string]any)["id"] != int64(5) {
		t.Fatalf("body = %v", body)
	}
	// An empty payload is not an update Telegram sends.
	event.BotAPIEvent.PaidMediaPurchased.Payload = ""
	if _, _, ok := apiUpdate(event); ok {
		t.Fatalf("empty payload projected")
	}
}

func TestStarTransactionPaidMedia(t *testing.T) {
	paid := testPaidMediaMessage(1001, domain.Peer{Type: domain.PeerTypeUser, ID: 5}, domain.Peer{Type: domain.PeerTypeUser, ID: 1001}).Media.PaidMedia
	entry := domain.BotStarsLedgerEntry{ID: 1, PeerUserID: 5, Amount: 30, Date: 100, Reason: domain.StarsReasonPaidMedia,
		ChargeID: "pm-5-9", Payload: "order-1", PaidMedia: paid}
	out := apiStarTransaction(entry, map[int64]domain.User{5: {ID: 5, FirstName: "Buyer"}})
	source := out["source"].(map[string]any)
	if out["id"] != "pm-5-9" || source["transaction_type"] != "paid_media_payment" || source["paid_media_payload"] != "order-1" {
		t.Fatalf("transaction = %v", out)
	}
	items := source["paid_media"].([]map[string]any)
	if len(items) != 2 || items[0]["type"] != "photo" || items[1]["type"] != "video" {
		t.Fatalf("paid_media = %v", items)
	}
}

func TestChatFullInfoCanSendPaidMedia(t *testing.T) {
	broadcast := domain.Channel{ID: 777, Title: "Club", Broadcast: true}
	if out := apiChatFullInfo(domain.BotAPIChatFullInfo{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 777}, Channel: &broadcast}); out["can_send_paid_media"] != true {
		t.Fatalf("channel: %v", out["can_send_paid_media"])
	}
	group := domain.Channel{ID: 778, Title: "Group", Megagroup: true}
	if out := apiChatFullInfo(domain.BotAPIChatFullInfo{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 778}, Channel: &group}); out["can_send_paid_media"] != nil {
		t.Fatalf("group: %v", out["can_send_paid_media"])
	}
}
