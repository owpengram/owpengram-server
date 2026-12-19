package rpc

import (
	"strings"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// wave4-content: Bot API widgets through the gateway.

func newBotAPIWidgetFixture(t *testing.T) botAPIReceiveFixture {
	t.Helper()
	f := newBotAPIReceiveFixture(t, false)
	f.router.deps.Widgets = memory.NewWidgetStore()
	botAPITestStartBot(t, f.router, f.owner.ID, f.bot.ID)
	return f
}

func TestBotAPISendWidgetPrivateOnlyAndProtected(t *testing.T) {
	f := newBotAPIWidgetFixture(t)
	public := "p"
	msg, err := f.router.BotAPISendWidget(f.ctx, f.bot.ID, f.owner.ID, domain.BotAPIWidgetInput{
		HTML: "<b>hello</b>", Width: 50, Height: 5000, PublicData: &public, Caption: "look", InvertMedia: true, AllowQueries: true, Shared: true,
	}, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("sendWidget: %v", err)
	}
	widget := msg.Media.Widget
	if msg.Media.Kind != domain.MessageMediaKindWidget || widget == nil {
		t.Fatalf("media = %+v", msg.Media)
	}
	if !msg.NoForwards || !msg.Media.InvertMedia || msg.Body != "look" {
		t.Fatalf("message flags = noforwards %v invert %v body %q", msg.NoForwards, msg.Media.InvertMedia, msg.Body)
	}
	if !domain.WidgetPayloadPacked(widget.Payload) || domain.WidgetHTML(widget.Payload) != "<b>hello</b>" {
		t.Fatalf("payload is not the packed HTML: %q", widget.Payload)
	}
	if widget.Width != domain.WidgetMinWidth || widget.Height != domain.WidgetMaxHeight || widget.PublicData != "p" || widget.WidgetID == 0 || !widget.CanQuery {
		t.Fatalf("widget = %+v", widget)
	}

	if _, err := f.router.BotAPISendWidget(f.ctx, f.bot.ID, -botAPIChannelChatIDBase-f.channel.ID, domain.BotAPIWidgetInput{HTML: "x"}, nil, domain.BotAPISendOptions{}); err == nil || err.Error() != "INPUT_MEDIA_WIDGET_NOT_ALLOWED" {
		t.Fatalf("widget to a group = %v, want INPUT_MEDIA_WIDGET_NOT_ALLOWED", err)
	}
	// Incompressible HTML over 4 KB packed is refused.
	var noise strings.Builder
	seed := uint32(7)
	for noise.Len() < 12000 {
		seed = seed*1664525 + 1013904223
		noise.WriteByte(byte('!' + seed>>24%90))
	}
	if _, err := f.router.BotAPISendWidget(f.ctx, f.bot.ID, f.owner.ID, domain.BotAPIWidgetInput{HTML: noise.String()}, nil, domain.BotAPISendOptions{}); err == nil || err.Error() != "INPUT_MEDIA_WIDGET_TOO_LARGE" {
		t.Fatalf("incompressible widget = %v, want INPUT_MEDIA_WIDGET_TOO_LARGE", err)
	}
}

func TestBotAPISharedWidgetOwnership(t *testing.T) {
	f := newBotAPIWidgetFixture(t)
	first, err := f.router.BotAPISendWidget(f.ctx, f.bot.ID, f.owner.ID, domain.BotAPIWidgetInput{HTML: "<i>shared</i>", Shared: true, AllowQueries: true}, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	widgetID := first.Media.Widget.WidgetID
	// The Postgres send transaction stores the shared definition; the
	// in-memory message store leaves it to the test.
	w := first.Media.Widget
	if _, err := f.router.deps.Widgets.CreateWidget(f.ctx, domain.BotWidget{
		WidgetID: widgetID, BotUserID: w.OwnerBotID, Payload: w.Payload, AllowQueries: w.AllowQueries,
	}); err != nil || w.OwnerBotID != f.bot.ID {
		t.Fatalf("store shared definition: %v (owner %d)", err, w.OwnerBotID)
	}
	chat := "mine"
	again, err := f.router.BotAPISendSharedWidget(f.ctx, f.bot.ID, f.owner.ID, domain.BotAPISharedWidgetInput{WidgetID: widgetID, ChatData: &chat}, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("sendSharedWidget: %v", err)
	}
	if w := again.Media.Widget; w.WidgetID != widgetID || w.IsCopy || w.ChatData != "mine" || domain.WidgetHTML(w.Payload) != "<i>shared</i>" || !again.NoForwards {
		t.Fatalf("shared copy = %+v", w)
	}
	// Another bot's widget, or an unknown one, is WIDGET_ID_INVALID.
	other, err := f.router.deps.Widgets.CreateWidget(f.ctx, domain.BotWidget{BotUserID: f.bot.ID + 1, Payload: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{other, widgetID + 999} {
		if _, err := f.router.BotAPISendSharedWidget(f.ctx, f.bot.ID, f.owner.ID, domain.BotAPISharedWidgetInput{WidgetID: id}, nil, domain.BotAPISendOptions{}); err == nil || err.Error() != "WIDGET_ID_INVALID" {
			t.Fatalf("widget %d = %v, want WIDGET_ID_INVALID", id, err)
		}
		if err := f.router.BotAPIEditSharedWidgetData(f.ctx, f.bot.ID, id, "x", 0); err == nil || err.Error() != "WIDGET_ID_INVALID" {
			t.Fatalf("edit widget %d = %v, want WIDGET_ID_INVALID", id, err)
		}
	}

	// editSharedWidgetData writes the widget, at most once a second.
	if err := f.router.BotAPIEditSharedWidgetData(f.ctx, f.bot.ID, widgetID, "v1", 60); err != nil {
		t.Fatalf("edit shared data: %v", err)
	}
	def, _, _ := f.router.deps.Widgets.GetWidget(f.ctx, widgetID)
	if def.PublicData != "v1" || def.CacheTime != 60 {
		t.Fatalf("widget after edit = %+v", def)
	}
	if err := f.router.BotAPIEditSharedWidgetData(f.ctx, f.bot.ID, widgetID, "v2", 0); err == nil || err.Error() != "FLOOD_WAIT_1" {
		t.Fatalf("second edit within a second = %v, want FLOOD_WAIT_1", err)
	}

	// editMessageWidgetData's public data of a shared widget is the widget's;
	// its chat data stays on the message.
	widgetEditLimiter.Lock()
	delete(widgetEditLimiter.last, widgetID)
	widgetEditLimiter.Unlock()
	public, chatData := "v3", "c2"
	if err := f.router.BotAPIEditMessageWidgetData(f.ctx, f.bot.ID, domain.BotAPIWidgetDataEdit{ChatID: f.owner.ID, MessageID: again.ID, PublicData: &public, ChatData: &chatData}); err != nil {
		t.Fatalf("editMessageWidgetData: %v", err)
	}
	def, _, _ = f.router.deps.Widgets.GetWidget(f.ctx, widgetID)
	if def.PublicData != "v3" || def.CacheTime != 60 {
		t.Fatalf("widget after message edit = %+v", def)
	}
	target, found := f.router.loadWidgetMessage(f.ctx, f.bot.ID, domain.Peer{Type: domain.PeerTypeUser, ID: f.owner.ID}, again.ID)
	if !found || widgetMediaOf(target.media).ChatData != "c2" {
		t.Fatalf("message chat data after edit = %+v", target.media)
	}
}

func TestBotAPIEditMessageWidgetDataOwnWidgetOnly(t *testing.T) {
	f := newBotAPIWidgetFixture(t)
	msg, err := f.router.BotAPISendWidget(f.ctx, f.bot.ID, f.owner.ID, domain.BotAPIWidgetInput{HTML: "<b>w</b>"}, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	public := "state"
	if err := f.router.BotAPIEditMessageWidgetData(f.ctx, f.bot.ID, domain.BotAPIWidgetDataEdit{ChatID: f.owner.ID, MessageID: msg.ID, PublicData: &public}); err != nil {
		t.Fatalf("edit own widget: %v", err)
	}
	target, found := f.router.loadWidgetMessage(f.ctx, f.bot.ID, domain.Peer{Type: domain.PeerTypeUser, ID: f.owner.ID}, msg.ID)
	if !found || widgetMediaOf(target.media).PublicData != "state" {
		t.Fatalf("message after edit = %+v", target.media)
	}
	// A plain message is not a widget.
	text, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.owner.ID, "plain", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.router.BotAPIEditMessageWidgetData(f.ctx, f.bot.ID, domain.BotAPIWidgetDataEdit{ChatID: f.owner.ID, MessageID: text.ID, PublicData: &public}); err == nil {
		t.Fatal("edited the widget data of a text message")
	}
	if err := f.router.BotAPIEditMessageWidgetData(f.ctx, f.bot.ID, domain.BotAPIWidgetDataEdit{ChatID: f.owner.ID, MessageID: msg.ID + 100, PublicData: &public}); err == nil || err.Error() != "MESSAGE_ID_INVALID" {
		t.Fatalf("edit of a missing message = %v", err)
	}
}

func TestBotAPIWidgetCantBeCopied(t *testing.T) {
	f := newBotAPIWidgetFixture(t)
	_, err := f.router.botAPICopyContent(f.ctx, f.bot.ID, domain.Peer{Type: domain.PeerTypeUser, ID: f.owner.ID}, botAPISourceMessage{
		id: 1, source: forwardSource{body: "c", media: &domain.MessageMedia{Kind: domain.MessageMediaKindWidget, Widget: &domain.MessageWidget{Payload: []byte("x")}}},
	}, domain.BotAPICopyOptions{})
	if err == nil || err.Error() != botAPIErrCopyForbidden {
		t.Fatalf("copy of a widget = %v, want %s", err, botAPIErrCopyForbidden)
	}
}

func TestBotAPIAnswerWidgetQueryUnknown(t *testing.T) {
	f := newBotAPIWidgetFixture(t)
	if err := f.router.BotAPIAnswerWidgetQuery(f.ctx, f.bot.ID, 12345, "x"); err == nil || err.Error() != "QUERY_ID_INVALID" {
		t.Fatalf("answer of an unknown query = %v, want QUERY_ID_INVALID", err)
	}
	if err := f.router.BotAPIAnswerWidgetQuery(f.ctx, f.bot.ID, 12345, strings.Repeat("a", domain.WidgetMaxAnswerBytes+1)); err == nil || err.Error() != "WIDGET_RESULT_TOO_LARGE" {
		t.Fatalf("too long answer = %v", err)
	}
}

// A user's widget query reaches a Bot API bot as widget_query, and a query
// from a forwarded shared widget as shared_widget_query, which names no chat.
func TestBotAPIWidgetQueryEnqueued(t *testing.T) {
	f := newBotAPIWidgetFixture(t)
	f.router.enqueueBotAPIWidgetQuery(f.ctx, f.bot.ID, &tg.UpdateBotWidgetQuery{
		QueryID: 77, UserID: f.owner.ID, Peer: &tg.PeerUser{UserID: f.owner.ID}, MsgID: 5, ChatInstance: 9,
		QueryType: &tg.WidgetQueryTypeData{}, Data: []byte("tap"),
	})
	f.router.enqueueBotAPIWidgetQuery(f.ctx, f.bot.ID, &tg.UpdateBotWidgetCopyQuery{
		QueryID: 78, UserID: f.owner.ID, WidgetID: 4, QueryType: &tg.WidgetQueryTypeData{}, Data: []byte("copy"),
	})
	store := f.router.deps.BotAPIUpdates.(*memory.BotAPIUpdateStore)
	queued, err := store.ListBotAPIUpdates(f.ctx, f.bot.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[domain.BotAPIUpdateKind]*domain.BotAPIEvent{}
	for _, item := range queued {
		kinds[item.Kind] = item.Event
	}
	query := kinds[domain.BotAPIUpdateWidgetQuery]
	if query == nil || query.WidgetQuery.QueryID != 77 || query.WidgetQuery.MessageID != 5 || query.Chat.ID != f.owner.ID || string(query.WidgetQuery.Data) != "tap" {
		t.Fatalf("widget_query = %+v", query)
	}
	copied := kinds[domain.BotAPIUpdateSharedWidgetQuery]
	if copied == nil || copied.WidgetQuery.WidgetID != 4 || copied.Chat.ID != 0 {
		t.Fatalf("shared_widget_query = %+v", copied)
	}

	// Delivered while fresh, skipped once nobody waits for the answer.
	now := time.Now()
	item := domain.BotAPIUpdate{ID: 1, BotUserID: f.bot.ID, Kind: domain.BotAPIUpdateWidgetQuery, Date: int(now.Unix()), Event: query}
	if !botAPIQueuedEventValid(item, now) {
		t.Fatal("fresh widget query skipped")
	}
	if botAPIQueuedEventValid(item, now.Add(widgetQueryTimeout+time.Second)) {
		t.Fatal("stale widget query delivered")
	}
}
