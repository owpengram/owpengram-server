package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/rpc"
)

// wave4-content handler and projection tests.

var (
	_ WidgetGatewayService                 = (*rpc.Router)(nil)
	_ SuggestedPostGatewayService          = (*rpc.Router)(nil)
	_ PreparedKeyboardButtonGatewayService = (*rpc.Router)(nil)
)

type fakeContentGateway struct {
	fakeBotAPIGateway
	widget     domain.BotAPIWidgetInput
	shared     domain.BotAPISharedWidgetInput
	opts       domain.BotAPISendOptions
	chatID     int64
	answerID   int64
	answer     string
	dataEdit   domain.BotAPIWidgetDataEdit
	sharedEdit struct {
		widgetID int64
		data     string
		cache    int
	}
	approve struct {
		chatID              int64
		messageID, sendDate int
	}
	decline struct {
		chatID    int64
		messageID int
		comment   string
	}
	button     domain.MarkupButton
	buttonUser int64
	calls      int
	reply      domain.Message
	gatewayErr error
}

func (f *fakeContentGateway) BotAPISendWidget(_ context.Context, _ int64, chatID int64, input domain.BotAPIWidgetInput, _ *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	f.calls++
	f.widget, f.chatID, f.opts = input, chatID, opts
	return f.reply, f.gatewayErr
}

func (f *fakeContentGateway) BotAPISendSharedWidget(_ context.Context, _ int64, chatID int64, input domain.BotAPISharedWidgetInput, _ *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	f.calls++
	f.shared, f.chatID, f.opts = input, chatID, opts
	return f.reply, f.gatewayErr
}

func (f *fakeContentGateway) BotAPIAnswerWidgetQuery(_ context.Context, _ int64, queryID int64, data string) error {
	f.calls++
	f.answerID, f.answer = queryID, data
	return f.gatewayErr
}

func (f *fakeContentGateway) BotAPIEditMessageWidgetData(_ context.Context, _ int64, edit domain.BotAPIWidgetDataEdit) error {
	f.calls++
	f.dataEdit = edit
	return f.gatewayErr
}

func (f *fakeContentGateway) BotAPIEditSharedWidgetData(_ context.Context, _ int64, widgetID int64, data string, cache int) error {
	f.calls++
	f.sharedEdit.widgetID, f.sharedEdit.data, f.sharedEdit.cache = widgetID, data, cache
	return f.gatewayErr
}

func (f *fakeContentGateway) BotAPIApproveSuggestedPost(_ context.Context, _ int64, chatID int64, messageID, sendDate int) error {
	f.calls++
	f.approve.chatID, f.approve.messageID, f.approve.sendDate = chatID, messageID, sendDate
	return f.gatewayErr
}

func (f *fakeContentGateway) BotAPIDeclineSuggestedPost(_ context.Context, _ int64, chatID int64, messageID int, comment string) error {
	f.calls++
	f.decline.chatID, f.decline.messageID, f.decline.comment = chatID, messageID, comment
	return f.gatewayErr
}

func (f *fakeContentGateway) BotAPISavePreparedKeyboardButton(_ context.Context, _ int64, userID int64, button domain.MarkupButton) (string, error) {
	f.calls++
	f.buttonUser, f.button = userID, button
	return "req-1", f.gatewayErr
}

func newContentTestHandler() (*fakeBotAPIBots, *fakeContentGateway, http.Handler) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeContentGateway{reply: domain.Message{ID: 9, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 5}, Date: 100}}
	return bots, gateway, (&handler{bots: bots, gateway: gateway}).routes()
}

func TestSendWidgetHandler(t *testing.T) {
	bots, gateway, h := newContentTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "sendWidget", `{"chat_id":5,"html":"<b>hi</b>","width":300,"height":120,
		"public_data":"p","chat_data":"","caption":"*look*","parse_mode":"MarkdownV2","show_caption_above_media":true,
		"allow_queries":true,"is_shared":true,"protect_content":true}`)
	if rec.Code != http.StatusOK || gateway.calls != 1 {
		t.Fatalf("status=%d body=%s calls=%d", rec.Code, rec.Body.String(), gateway.calls)
	}
	w := gateway.widget
	if w.HTML != "<b>hi</b>" || w.Width != 300 || w.Height != 120 || !w.AllowQueries || !w.Shared || !w.InvertMedia {
		t.Fatalf("widget input = %+v", w)
	}
	if w.PublicData == nil || *w.PublicData != "p" || w.ChatData == nil || *w.ChatData != "" {
		t.Fatalf("widget data = %v / %v, want set public and set-but-empty chat data", w.PublicData, w.ChatData)
	}
	if w.Caption != "look" || len(w.Entities) != 1 || gateway.chatID != 5 || !gateway.opts.NoForwards {
		t.Fatalf("caption=%q entities=%v chat=%d opts=%+v", w.Caption, w.Entities, gateway.chatID, gateway.opts)
	}

	refused := []struct{ body, want string }{
		{`{"chat_id":5}`, "INPUT_MEDIA_WIDGET_HTML_INVALID"},
		{`{"chat_id":5,"html":"` + strings.Repeat("a", domain.WidgetMaxHTMLBytes+1) + `"}`, "INPUT_MEDIA_WIDGET_TOO_LARGE"},
		{`{"chat_id":5,"html":"x","public_data":"` + strings.Repeat("a", domain.WidgetMaxDataBytes+1) + `"}`, "PUBLIC_DATA_TOO_LARGE"},
		{`{"chat_id":5,"html":"x","chat_data":"a\u0000b"}`, "CHAT_DATA_INVALID"},
	}
	for _, test := range refused {
		_, gateway, h := newContentTestHandler()
		rec := performBotAPIRequest(t, h, bots.profile, "sendWidget", test.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), wantAPIDesc(400, test.want)) || gateway.calls != 0 {
			t.Fatalf("body %.60s: status=%d resp=%s, want %s", test.body, rec.Code, rec.Body.String(), test.want)
		}
	}
}

func TestSendSharedWidgetHandler(t *testing.T) {
	bots, gateway, h := newContentTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "sendSharedWidget", `{"chat_id":5,"widget_id":"77","chat_data":"c","caption":"x"}`)
	if rec.Code != http.StatusOK || gateway.shared.WidgetID != 77 || gateway.shared.ChatData == nil || *gateway.shared.ChatData != "c" || gateway.shared.Caption != "x" {
		t.Fatalf("status=%d body=%s input=%+v", rec.Code, rec.Body.String(), gateway.shared)
	}
	for _, body := range []string{`{"chat_id":5}`, `{"chat_id":5,"widget_id":"abc"}`, `{"chat_id":5,"widget_id":"-3"}`} {
		_, gateway, h := newContentTestHandler()
		rec := performBotAPIRequest(t, h, bots.profile, "sendSharedWidget", body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "WIDGET_ID_INVALID") || gateway.calls != 0 {
			t.Fatalf("%s: status=%d body=%s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestAnswerWidgetQueryHandler(t *testing.T) {
	bots, gateway, h := newContentTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "answerWidgetQuery", `{"widget_query_id":"-123","data":"{\"ok\":1}"}`)
	if rec.Code != http.StatusOK || gateway.answerID != -123 || gateway.answer != `{"ok":1}` {
		t.Fatalf("status=%d body=%s answer=%d %q", rec.Code, rec.Body.String(), gateway.answerID, gateway.answer)
	}
	refused := []struct{ body, want string }{
		{`{"widget_query_id":"x"}`, "QUERY_ID_INVALID"},
		{`{"widget_query_id":"1","data":"` + strings.Repeat("a", domain.WidgetMaxAnswerBytes+1) + `"}`, "WIDGET_RESULT_TOO_LARGE"},
	}
	for _, test := range refused {
		_, gateway, h := newContentTestHandler()
		rec := performBotAPIRequest(t, h, bots.profile, "answerWidgetQuery", test.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), wantAPIDesc(400, test.want)) || gateway.calls != 0 {
			t.Fatalf("%.40s: status=%d body=%s", test.body, rec.Code, rec.Body.String())
		}
	}
}

func TestEditWidgetDataHandlers(t *testing.T) {
	bots, gateway, h := newContentTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "editMessageWidgetData", `{"chat_id":5,"message_id":9,"public_data":""}`)
	if rec.Code != http.StatusOK || gateway.dataEdit.ChatID != 5 || gateway.dataEdit.MessageID != 9 ||
		gateway.dataEdit.PublicData == nil || *gateway.dataEdit.PublicData != "" || gateway.dataEdit.ChatData != nil {
		t.Fatalf("status=%d body=%s edit=%+v", rec.Code, rec.Body.String(), gateway.dataEdit)
	}
	_, gateway, h = newContentTestHandler()
	rec = performBotAPIRequest(t, h, bots.profile, "editMessageWidgetData", `{"chat_id":5,"message_id":9}`)
	if rec.Code != http.StatusBadRequest || gateway.calls != 0 {
		t.Fatalf("edit with nothing: status=%d body=%s", rec.Code, rec.Body.String())
	}

	_, gateway, h = newContentTestHandler()
	rec = performBotAPIRequest(t, h, bots.profile, "editSharedWidgetData", `{"widget_id":"77","public_data":"x","cache_time":1}`)
	if rec.Code != http.StatusOK || gateway.sharedEdit.widgetID != 77 || gateway.sharedEdit.data != "x" || gateway.sharedEdit.cache != domain.WidgetMinCacheSec {
		t.Fatalf("status=%d body=%s edit=%+v", rec.Code, rec.Body.String(), gateway.sharedEdit)
	}
	_, gateway, h = newContentTestHandler()
	rec = performBotAPIRequest(t, h, bots.profile, "editSharedWidgetData", `{"widget_id":"77"}`)
	if rec.Code != http.StatusBadRequest || gateway.calls != 0 {
		t.Fatalf("edit without public_data: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSuggestedPostHandlers(t *testing.T) {
	bots, gateway, h := newContentTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "approveSuggestedPost", `{"chat_id":-1000000000077,"message_id":3,"send_date":1900000000}`)
	if rec.Code != http.StatusOK || gateway.approve.chatID != -1000000000077 || gateway.approve.messageID != 3 || gateway.approve.sendDate != 1900000000 {
		t.Fatalf("status=%d body=%s approve=%+v", rec.Code, rec.Body.String(), gateway.approve)
	}
	_, gateway, h = newContentTestHandler()
	rec = performBotAPIRequest(t, h, bots.profile, "declineSuggestedPost", `{"chat_id":-1000000000077,"message_id":3,"comment":"no thanks"}`)
	if rec.Code != http.StatusOK || gateway.decline.comment != "no thanks" {
		t.Fatalf("status=%d body=%s decline=%+v", rec.Code, rec.Body.String(), gateway.decline)
	}
	_, gateway, h = newContentTestHandler()
	rec = performBotAPIRequest(t, h, bots.profile, "declineSuggestedPost", `{"chat_id":-1000000000077,"message_id":3,"comment":"`+strings.Repeat("я", 129)+`"}`)
	if rec.Code != http.StatusBadRequest || gateway.calls != 0 {
		t.Fatalf("long comment: status=%d body=%s", rec.Code, rec.Body.String())
	}
	_, gateway, h = newContentTestHandler()
	rec = performBotAPIRequest(t, h, bots.profile, "approveSuggestedPost", `{"chat_id":-1000000000077}`)
	if rec.Code != http.StatusBadRequest || gateway.calls != 0 {
		t.Fatalf("no message id: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSavePreparedKeyboardButtonHandler(t *testing.T) {
	bots, gateway, h := newContentTestHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "savePreparedKeyboardButton", `{"user_id":5,"button":{"text":"Pick","request_users":{"request_id":4,"max_quantity":3,"request_name":true}}}`)
	if rec.Code != http.StatusOK || gateway.buttonUser != 5 || gateway.button.ButtonID != 4 || gateway.button.MaxQuantity != 3 || !gateway.button.NameRequested {
		t.Fatalf("status=%d body=%s button=%+v", rec.Code, rec.Body.String(), gateway.button)
	}
	var resp apiResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if string(resp.Result) != `{"id":"req-1"}` {
		t.Fatalf("result = %s", resp.Result)
	}
	for _, body := range []string{
		`{"user_id":5,"button":{"text":"Plain"}}`,
		`{"user_id":5,"button":{"text":"Phone","request_contact":true}}`,
		`{"user_id":0,"button":{"text":"Pick","request_chat":{"request_id":1,"chat_is_channel":false}}}`,
		`{"user_id":5}`,
	} {
		_, gateway, h := newContentTestHandler()
		rec := performBotAPIRequest(t, h, bots.profile, "savePreparedKeyboardButton", body)
		if rec.Code != http.StatusBadRequest || gateway.calls != 0 {
			t.Fatalf("%s: status=%d body=%s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestChecklistHandlersNeedBusinessConnection(t *testing.T) {
	bots, gateway, h := newContentTestHandler()
	checklist := `{"title":"Trip","tasks":[{"id":1,"text":"Tickets"},{"id":2,"text":"Hotel"}]}`
	for _, method := range []string{"sendChecklist", "editMessageChecklist"} {
		rec := performBotAPIRequest(t, h, bots.profile, method, `{"chat_id":5,"message_id":1,"checklist":`+checklist+`}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "business connection not found") {
			t.Fatalf("%s without connection: status=%d body=%s", method, rec.Code, rec.Body.String())
		}
		rec = performBotAPIRequest(t, h, bots.profile, method, `{"business_connection_id":"abc","chat_id":5,"message_id":1,"checklist":`+checklist+`}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "business connection not found") {
			t.Fatalf("%s without a business gateway: status=%d body=%s", method, rec.Code, rec.Body.String())
		}
	}
	if gateway.calls != 0 {
		t.Fatalf("gateway called %d times", gateway.calls)
	}
}

func TestParseInputChecklist(t *testing.T) {
	got, err := parseInputChecklist(`{"title":"<b>Trip</b>","parse_mode":"HTML","others_can_add_tasks":true,
		"tasks":[{"id":1,"text":"<i>Tickets</i> <a href=\"https://x.example\">link</a>","parse_mode":"HTML"},{"id":7,"text":"Hotel"}]}`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.Title != "Trip" || len(got.TitleEntities) != 1 || !got.OthersCanAppend || got.OthersCanComplete || len(got.Items) != 2 {
		t.Fatalf("checklist = %+v", got)
	}
	// Only the formatting a checklist keeps survives: the link is dropped.
	if got.Items[0].Title != "Tickets link" || len(got.Items[0].Entities) != 1 || got.Items[0].Entities[0].Type != domain.MessageEntityItalic {
		t.Fatalf("task 1 = %+v", got.Items[0])
	}
	tooMany := make([]string, domain.MaxChecklistTasks+1)
	for i := range tooMany {
		tooMany[i] = `{"id":` + string(rune('1'+i%9)) + `,"text":"t"}`
	}
	for raw, want := range map[string]string{
		``: `Parameter "checklist" is required`,
		`{"title":"","tasks":[{"id":1,"text":"a"}]}`:                                 "TODO_TITLE_EMPTY",
		`{"title":"` + strings.Repeat("a", 256) + `","tasks":[{"id":1,"text":"a"}]}`: "TODO_TITLE_TOO_LONG",
		`{"title":"t","tasks":[]}`:                                                   "TODO_ITEMS_EMPTY",
		`{"title":"t","tasks":[` + strings.Join(tooMany, ",") + `]}`:                 "TODO_ITEMS_TOO_MANY",
		`{"title":"t","tasks":[{"id":0,"text":"a"}]}`:                                "TODO_ITEM_ID_INVALID",
		`{"title":"t","tasks":[{"id":1,"text":"a"},{"id":1,"text":"b"}]}`:            "TODO_ITEM_DUPLICATE",
		`{"title":"t","tasks":[{"id":1,"text":" "}]}`:                                "TODO_ITEM_EMPTY",
		`{"title":"t","tasks":[{"id":1,"text":"` + strings.Repeat("a", 101) + `"}]}`: "TODO_ITEM_TOO_LONG",
	} {
		if _, err := parseInputChecklist(raw); err == nil || err.Error() != want {
			t.Fatalf("%.50s: err=%v, want %s", raw, err, want)
		}
	}
}

func TestWidgetMessageProjection(t *testing.T) {
	payload, err := domain.PackWidgetHTML("<b>w</b>")
	if err != nil {
		t.Fatal(err)
	}
	msg := domain.Message{
		ID: 4, OwnerUserID: 1001, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 5}, From: domain.Peer{Type: domain.PeerTypeUser, ID: 1001},
		Out: true, Date: 100, Body: "caption",
		Media: &domain.MessageMedia{Kind: domain.MessageMediaKindWidget, InvertMedia: true, Widget: &domain.MessageWidget{
			WidgetID: 77, Width: 300, Height: 120, Payload: payload, PublicData: "p", ChatData: "c",
		}},
	}
	out := apiMessage(msg, nil)
	widget, ok := out["widget"].(map[string]any)
	if !ok {
		t.Fatalf("no widget: %+v", out)
	}
	if widget["html"] != "<b>w</b>" || widget["id"] != "77" || widget["width"] != 300 || widget["height"] != 120 || widget["public_data"] != "p" || widget["chat_data"] != "c" {
		t.Fatalf("widget = %+v", widget)
	}
	if out["caption"] != "caption" || out["text"] != nil || out["show_caption_above_media"] != true {
		t.Fatalf("caption fields = %+v", out)
	}
}

func TestWidgetQueryUpdateProjection(t *testing.T) {
	users := []domain.User{{ID: 5, FirstName: "Ann"}}
	event := domain.UpdateEvent{
		Type: domain.UpdateEventBotAPIEvent, BotAPIEventKind: domain.BotAPIUpdateWidgetQuery, Users: users,
		BotAPIEvent: &domain.BotAPIEvent{
			Key: "widget-query:1", ActorUserID: 5, Chat: domain.Peer{Type: domain.PeerTypeUser, ID: 5}, Date: 100,
			WidgetQuery: &domain.BotAPIWidgetQuery{QueryID: 42, MessageID: 9, ChatInstance: -7, Type: "data", Data: []byte("tap")},
		},
	}
	update, kind, ok := apiEventUpdate(event, 3)
	if !ok || kind != "widget_query" {
		t.Fatalf("projection = %v %q %v", update, kind, ok)
	}
	query := update["widget_query"].(map[string]any)
	if query["id"] != "42" || query["data"] != "tap" || query["message_id"] != 9 || query["chat_instance"] != "-7" || query["chat"] == nil {
		t.Fatalf("widget_query = %+v", query)
	}
	if typ := query["type"].(map[string]any); typ["type"] != "data" || typ["wallet"] != nil {
		t.Fatalf("query type = %+v", typ)
	}

	event.BotAPIEventKind = domain.BotAPIUpdateSharedWidgetQuery
	event.BotAPIEvent.Chat = domain.Peer{}
	event.BotAPIEvent.WidgetQuery = &domain.BotAPIWidgetQuery{QueryID: 43, WidgetID: 77, Type: "sign_data", SignData: `{"text":"x"}`,
		Wallet: &domain.BotAPIWidgetWallet{Address: "UQ", Amount: 1500}, Data: []byte("sign")}
	update, kind, ok = apiEventUpdate(event, 4)
	if !ok || kind != "shared_widget_query" {
		t.Fatalf("shared projection = %v %q %v", update, kind, ok)
	}
	query = update["shared_widget_query"].(map[string]any)
	if query["widget_id"] != "77" || query["chat"] != nil || query["message_id"] != nil {
		t.Fatalf("shared_widget_query = %+v", query)
	}
	typ := query["type"].(map[string]any)
	if typ["type"] != "sign_data" || typ["sign_data"] != `{"text":"x"}` || typ["wallet"].(map[string]any)["amount"] != "1500" {
		t.Fatalf("shared query type = %+v", typ)
	}
}

func TestSuggestedPostMessageProjection(t *testing.T) {
	users := []domain.User{{ID: 5, FirstName: "Ann"}}
	channels := []domain.Channel{{ID: 77, Title: "News DMs", Monoforum: true, Megagroup: true}}
	msg := domain.Message{
		ID: 3, OwnerUserID: 1001, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, From: domain.Peer{Type: domain.PeerTypeUser, ID: 5},
		Date: 100, Body: "Post this", SavedPeer: domain.Peer{Type: domain.PeerTypeUser, ID: 5},
		SuggestedPost: &domain.SuggestedPost{Price: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: 50}, ScheduleDate: 2000},
	}
	out := apiMessage(msg, users, channels)
	topic, _ := out["direct_messages_topic"].(map[string]any)
	if topic == nil || topic["topic_id"] != int64(5) {
		t.Fatalf("direct_messages_topic = %+v", out["direct_messages_topic"])
	}
	info, _ := out["suggested_post_info"].(map[string]any)
	if info == nil || info["state"] != "pending" || info["send_date"] != 2000 || info["price"].(map[string]any)["currency"] != "XTR" {
		t.Fatalf("suggested_post_info = %+v", out["suggested_post_info"])
	}
	msg.SuggestedPost.Accepted = true
	if out := apiMessage(msg, users, channels); out["suggested_post_info"].(map[string]any)["state"] != "approved" || out["is_paid_post"] != nil {
		t.Fatalf("approved suggestion = %+v", out)
	}
	// The published post in the channel is a paid post.
	post := msg
	post.SavedPeer = domain.Peer{}
	post.Peer = domain.Peer{Type: domain.PeerTypeChannel, ID: 78}
	if out := apiMessage(post, users, channels); out["is_paid_post"] != true || out["suggested_post_info"] != nil {
		t.Fatalf("published paid post = %+v", out)
	}

	service := domain.Message{
		ID: 4, OwnerUserID: 1001, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, Date: 101, SavedPeer: msg.SavedPeer,
		ChannelAction: &domain.ChannelMessageAction{Type: domain.ChannelActionSuggestedPostApproval, SuggestedPostRejected: true, SuggestedPostRejectComment: "no"},
	}
	if out := apiMessage(service, users, channels); out["suggested_post_declined"].(map[string]any)["comment"] != "no" {
		t.Fatalf("declined service = %+v", out)
	}
	service.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionSuggestedPostApproval, SuggestedPostScheduleDate: 3000,
		SuggestedPostPrice: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: 50}}
	if approved := apiMessage(service, users, channels)["suggested_post_approved"].(map[string]any); approved["send_date"] != 3000 || approved["price"] == nil {
		t.Fatalf("approved service = %+v", approved)
	}
	service.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionSuggestedPostRefund, SuggestedPostPayerInitiated: true}
	if refunded := apiMessage(service, users, channels)["suggested_post_refunded"].(map[string]any); refunded["reason"] != "payment_refunded" {
		t.Fatalf("refunded service = %+v", refunded)
	}
}

func TestChatFullInfoParentChat(t *testing.T) {
	mono := domain.Channel{ID: 77, Title: "News", Monoforum: true, Megagroup: true, LinkedMonoforumID: 76}
	parent := domain.Channel{ID: 76, Title: "News", Broadcast: true, Username: "news"}
	out := apiChatFullInfo(domain.BotAPIChatFullInfo{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, Channel: &mono, ParentChannel: &parent})
	if out["is_direct_messages"] != true {
		t.Fatalf("is_direct_messages = %v", out["is_direct_messages"])
	}
	chat, _ := out["parent_chat"].(map[string]any)
	if chat == nil || chat["type"] != "channel" || chat["id"] != int64(-1000000000076) || chat["username"] != "news" {
		t.Fatalf("parent_chat = %+v", out["parent_chat"])
	}
}

// suggested-money: the money service messages a bot sees in a direct
// messages chat, with the suggestion in suggested_post_message.
func TestSuggestedPostMoneyServiceProjection(t *testing.T) {
	users := []domain.User{{ID: 5, FirstName: "Ann"}}
	channels := []domain.Channel{{ID: 77, Title: "News DMs", Monoforum: true, Megagroup: true}}
	saved := domain.Peer{Type: domain.PeerTypeUser, ID: 5}
	suggestion := domain.Message{
		ID: 3, OwnerUserID: 1001, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, From: saved,
		Date: 100, Body: "Post this", SavedPeer: saved,
		SuggestedPost: &domain.SuggestedPost{Accepted: true, Price: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: 100}, ScheduleDate: 2000},
	}
	service := func(action domain.ChannelMessageAction, replyID int) domain.Message {
		msg := domain.Message{ID: 9, OwnerUserID: 1001, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, Date: 200, SavedPeer: saved, ChannelAction: &action}
		if replyID > 0 {
			msg.ReplyTo = &domain.MessageReply{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, MessageID: replyID}
		}
		return msg
	}

	paid := apiMessageWithReply(service(domain.ChannelMessageAction{Type: domain.ChannelActionSuggestedPostSuccess,
		SuggestedPostPrice: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: 85}}, 3), &suggestion, users, channels)
	obj, _ := paid["suggested_post_paid"].(map[string]any)
	if obj == nil || obj["currency"] != "XTR" || obj["star_amount"].(map[string]any)["amount"] != int64(85) || obj["amount"] != nil {
		t.Fatalf("suggested_post_paid = %+v", paid["suggested_post_paid"])
	}
	if inner, _ := obj["suggested_post_message"].(map[string]any); inner == nil || inner["message_id"] != 3 || inner["text"] != "Post this" {
		t.Fatalf("suggested_post_message = %+v", obj["suggested_post_message"])
	}
	if paid["reply_to_message"] != nil {
		t.Fatalf("paid service keeps reply_to_message: %+v", paid["reply_to_message"])
	}

	failed := apiMessageWithReply(service(domain.ChannelMessageAction{Type: domain.ChannelActionSuggestedPostApproval, SuggestedPostBalanceTooLow: true,
		SuggestedPostPrice: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: 100}}, 3), &suggestion, users, channels)
	obj, _ = failed["suggested_post_approval_failed"].(map[string]any)
	if obj == nil || obj["price"].(map[string]any)["amount"] != int64(100) || obj["suggested_post_message"] == nil || failed["suggested_post_approved"] != nil {
		t.Fatalf("suggested_post_approval_failed = %+v", failed)
	}

	// A refund after the suggestion was deleted has no reply and no
	// suggested_post_message.
	refunded := apiMessageWithReply(service(domain.ChannelMessageAction{Type: domain.ChannelActionSuggestedPostRefund}, 0), nil, users, channels)
	obj, _ = refunded["suggested_post_refunded"].(map[string]any)
	if obj == nil || obj["reason"] != "post_deleted" || obj["suggested_post_message"] != nil {
		t.Fatalf("suggested_post_refunded = %+v", refunded)
	}
}
