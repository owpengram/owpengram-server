package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// roundTrip turns a projection into what a bot decodes, so number and nesting
// checks see JSON values rather than Go types.
func roundTrip(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

func TestAPIChatForChannelsGroupsAndForums(t *testing.T) {
	channels := map[int64]domain.Channel{
		7: {ID: 7, Title: "News", Username: "news", Broadcast: true},
		8: {ID: 8, Title: "Chat", Megagroup: true},
		9: {ID: 9, Title: "Topics", Megagroup: true, Forum: true},
	}
	cases := []struct {
		peer int64
		want map[string]any
	}{
		{7, map[string]any{"id": int64(-1000000000007), "type": "channel", "title": "News", "username": "news"}},
		{8, map[string]any{"id": int64(-1000000000008), "type": "supergroup", "title": "Chat"}},
		{9, map[string]any{"id": int64(-1000000000009), "type": "supergroup", "title": "Topics", "is_forum": true}},
		// Unknown channel: what we know without its row.
		{10, map[string]any{"id": int64(-1000000000010), "type": "supergroup"}},
	}
	for _, tc := range cases {
		got := apiChat(domain.Peer{Type: domain.PeerTypeChannel, ID: tc.peer}, nil, channels)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("apiChat(%d) = %#v, want %#v", tc.peer, got, tc.want)
		}
	}
}

func TestAPIUpdateDeliversBroadcastPostsAsChannelPost(t *testing.T) {
	channel := domain.Channel{ID: 7, Title: "News", Broadcast: true}
	post := domain.Message{
		ID: 5, Date: 100, Body: "breaking", PostAuthor: "Ann",
		Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 7},
		From: domain.Peer{Type: domain.PeerTypeChannel, ID: 7},
	}
	item, kind, ok := apiUpdate(domain.UpdateEvent{
		Type: domain.UpdateEventNewMessage, BotAPIUpdateID: 1, Message: post, Channels: []domain.Channel{channel},
	})
	if !ok || kind != "channel_post" {
		t.Fatalf("kind = %q ok=%v, want channel_post", kind, ok)
	}
	got := roundTrip(t, item)
	msg, _ := got["channel_post"].(map[string]any)
	if msg == nil || got["message"] != nil {
		t.Fatalf("update = %v, want channel_post only", got)
	}
	if _, hasFrom := msg["from"]; hasFrom {
		t.Fatalf("post has from: %v", msg)
	}
	sender, _ := msg["sender_chat"].(map[string]any)
	if sender["type"] != "channel" || sender["title"] != "News" || msg["author_signature"] != "Ann" {
		t.Fatalf("post = %v, want sender_chat channel News and author_signature", msg)
	}
	chat, _ := msg["chat"].(map[string]any)
	if chat["type"] != "channel" {
		t.Fatalf("chat = %v, want channel", chat)
	}

	post.EditDate = 101
	_, kind, ok = apiUpdate(domain.UpdateEvent{
		Type: domain.UpdateEventEditMessage, BotAPIUpdateID: 2, Message: post, Channels: []domain.Channel{channel},
	})
	if !ok || kind != "edited_channel_post" {
		t.Fatalf("edit kind = %q, want edited_channel_post", kind)
	}

	group := domain.Channel{ID: 8, Title: "Chat", Megagroup: true}
	msg8 := domain.Message{ID: 6, Date: 100, Body: "hi", Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 8}, From: domain.Peer{Type: domain.PeerTypeUser, ID: 3}}
	_, kind, ok = apiUpdate(domain.UpdateEvent{Type: domain.UpdateEventNewMessage, BotAPIUpdateID: 3, Message: msg8, Channels: []domain.Channel{group}})
	if !ok || kind != "message" {
		t.Fatalf("group kind = %q, want message", kind)
	}
}

func TestAPIUpdateCarriesWholeReplyOneLevelDeep(t *testing.T) {
	users := []domain.User{{ID: 3, FirstName: "Ann"}, {ID: 4, FirstName: "Bob"}}
	peer := domain.Peer{Type: domain.PeerTypeChannel, ID: 8}
	reply := domain.Message{
		ID: 10, Date: 90, Body: "spam", Peer: peer, From: domain.Peer{Type: domain.PeerTypeUser, ID: 4},
		ReplyTo: &domain.MessageReply{MessageID: 9},
	}
	msg := domain.Message{
		ID: 11, Date: 100, Body: "/ban", Peer: peer, From: domain.Peer{Type: domain.PeerTypeUser, ID: 3},
		ReplyTo: &domain.MessageReply{MessageID: 10},
	}
	item, _, ok := apiUpdate(domain.UpdateEvent{
		Type: domain.UpdateEventNewMessage, BotAPIUpdateID: 1, Message: msg, BotAPIReplyTo: &reply,
		Users: users, Channels: []domain.Channel{{ID: 8, Title: "Chat", Megagroup: true}},
	})
	if !ok {
		t.Fatal("update not projected")
	}
	got := roundTrip(t, item)["message"].(map[string]any)
	replied, _ := got["reply_to_message"].(map[string]any)
	from, _ := replied["from"].(map[string]any)
	if replied["text"] != "spam" || replied["date"] != float64(90) || from["id"] != float64(4) || from["first_name"] != "Bob" {
		t.Fatalf("reply_to_message = %v, want the whole replied message", replied)
	}
	if _, nested := replied["reply_to_message"]; nested {
		t.Fatalf("reply_to_message has its own reply: %v", replied)
	}

	// The replied message is gone: Telegram leaves the field out.
	item, _, _ = apiUpdate(domain.UpdateEvent{Type: domain.UpdateEventNewMessage, BotAPIUpdateID: 2, Message: msg, Users: users})
	if _, has := roundTrip(t, item)["message"].(map[string]any)["reply_to_message"]; has {
		t.Fatalf("reply_to_message present for an unknown replied message")
	}
}

func TestAPIMessageObjectFields(t *testing.T) {
	users := []domain.User{{ID: 3, FirstName: "Ann"}, {ID: 4, FirstName: "Inline", Bot: true, Username: "inl_bot"}}
	channels := []domain.Channel{{ID: 7, Title: "News", Broadcast: true}, {ID: 9, Title: "Topics", Megagroup: true, Forum: true}}
	base := domain.Message{ID: 1, Date: 100, Body: "x", Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 3}, From: domain.Peer{Type: domain.PeerTypeUser, ID: 3}}

	fromUser := base
	fromUser.Forward = &domain.MessageForward{From: domain.Peer{Type: domain.PeerTypeUser, ID: 3}, Date: 50}
	fromUser.ViaBotID = 4
	fromUser.GroupedID = 77
	fromUser.NoForwards = true
	fromUser.Effect = 5104841245755180586
	got := roundTrip(t, apiMessage(fromUser, users, channels))
	origin, _ := got["forward_origin"].(map[string]any)
	sender, _ := origin["sender_user"].(map[string]any)
	if origin["type"] != "user" || origin["date"] != float64(50) || sender["first_name"] != "Ann" || got["forward_date"] != float64(50) {
		t.Fatalf("forward_origin = %v (message %v)", origin, got)
	}
	if via, _ := got["via_bot"].(map[string]any); via["username"] != "inl_bot" {
		t.Fatalf("via_bot = %v", got["via_bot"])
	}
	if got["media_group_id"] != "77" || got["has_protected_content"] != true || got["effect_id"] != "5104841245755180586" {
		t.Fatalf("message = %v, want media_group_id, has_protected_content, effect_id", got)
	}

	fromChannel := base
	fromChannel.Forward = &domain.MessageForward{From: domain.Peer{Type: domain.PeerTypeChannel, ID: 7}, Date: 60, ChannelPost: 12}
	got = roundTrip(t, apiMessage(fromChannel, users, channels))
	origin, _ = got["forward_origin"].(map[string]any)
	chat, _ := origin["chat"].(map[string]any)
	if origin["type"] != "channel" || origin["message_id"] != float64(12) || chat["title"] != "News" || got["forward_from_message_id"] != float64(12) {
		t.Fatalf("forward_origin = %v", origin)
	}

	hidden := base
	hidden.Forward = &domain.MessageForward{FromName: "Somebody", Date: 70}
	got = roundTrip(t, apiMessage(hidden, users, channels))
	origin, _ = got["forward_origin"].(map[string]any)
	if origin["type"] != "hidden_user" || origin["sender_user_name"] != "Somebody" || got["forward_sender_name"] != "Somebody" {
		t.Fatalf("forward_origin = %v", origin)
	}

	topic := base
	topic.Peer = domain.Peer{Type: domain.PeerTypeChannel, ID: 9}
	topic.ReplyTo = &domain.MessageReply{MessageID: 40, TopMessageID: 40, ForumTopic: true, QuoteText: "quoted", QuoteOffset: 3}
	got = roundTrip(t, apiMessage(topic, users, channels))
	if got["message_thread_id"] != float64(40) || got["is_topic_message"] != true {
		t.Fatalf("message = %v, want topic fields", got)
	}
	if quote, _ := got["quote"].(map[string]any); quote["text"] != "quoted" || quote["position"] != float64(3) || quote["is_manual"] != true {
		t.Fatalf("quote = %v", got["quote"])
	}

	// None of the optional fields appear on a plain message.
	got = roundTrip(t, apiMessage(base, users, channels))
	for _, key := range []string{"forward_origin", "via_bot", "media_group_id", "has_protected_content", "sender_chat",
		"author_signature", "quote", "message_thread_id", "is_topic_message", "effect_id", "paid_star_count"} {
		if _, has := got[key]; has {
			t.Errorf("plain message has %s: %v", key, got)
		}
	}
}

func TestAPIUserPremiumAndCallbackWithoutData(t *testing.T) {
	premium := apiUser(domain.User{ID: 5, FirstName: "A", PremiumUntil: int(time.Now().Add(time.Hour).Unix())})
	if premium["is_premium"] != true {
		t.Fatalf("user = %v, want is_premium", premium)
	}
	expired := apiUser(domain.User{ID: 5, FirstName: "A", PremiumUntil: int(time.Now().Add(-time.Hour).Unix())})
	if _, has := expired["is_premium"]; has {
		t.Fatalf("user = %v, want no is_premium after expiry", expired)
	}

	item, _, ok := apiUpdate(domain.UpdateEvent{
		Type: domain.UpdateEventBotCallbackQuery, BotAPIUpdateID: 1,
		BotCallbackQuery: &domain.BotCallbackQuery{ID: 9, UserID: 5, ChatInstance: 1, MessageID: 3, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 5}},
		Message:          domain.Message{ID: 3, Date: 1, Body: "m", Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 5}},
	})
	if !ok {
		t.Fatal("callback not projected")
	}
	query := roundTrip(t, item)["callback_query"].(map[string]any)
	if _, has := query["data"]; has {
		t.Fatalf("callback_query = %v, want no data", query)
	}
}

func TestPollHasMembersOnly(t *testing.T) {
	poll := apiPoll(domain.MessagePoll{ID: 1, Question: "q"}, nil)
	if v, ok := poll["members_only"]; !ok || v != false {
		t.Fatalf("poll = %v, want members_only false", poll)
	}
}

func TestGetMeReturnsBotFullInfo(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{
		BotUserID: 1001, TokenSecret: "secret", ChatHistory: true, InlinePlaceholder: "Search...", HasMainApp: true,
	}}
	gateway := &fakeBotAPIGateway{self: domain.User{ID: 1001, FirstName: "Echo", Username: "echo_bot", Bot: true}}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "getMe", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	result := roundTrip(t, json.RawMessage(rec.Body.Bytes()))["result"].(map[string]any)
	want := map[string]any{
		"can_join_groups": true, "can_read_all_group_messages": true, "supports_inline_queries": true,
		"inline_query_placeholder": "Search...", "has_main_web_app": true, "can_connect_to_business": false,
		"has_topics_enabled": false, "allows_users_to_create_topics": false,
	}
	for key, value := range want {
		if result[key] != value {
			t.Errorf("getMe %s = %v, want %v (result %v)", key, result[key], value, result)
		}
	}
}

type contextBotAPIGateway struct {
	*fakeBotAPIGateway
	context domain.UpdateEvent
}

func (g *contextBotAPIGateway) BotAPIMessageContext(context.Context, int64, domain.Message) (domain.UpdateEvent, error) {
	return g.context, nil
}

func TestSendResultUsesMessageContext(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	peer := domain.Peer{Type: domain.PeerTypeChannel, ID: 8}
	replied := domain.Message{ID: 4, Date: 90, Body: "question", Peer: peer, From: domain.Peer{Type: domain.PeerTypeUser, ID: 3}}
	gateway := &contextBotAPIGateway{
		fakeBotAPIGateway: &fakeBotAPIGateway{
			self: domain.User{ID: 1001, FirstName: "Echo", Bot: true},
			sendMessage: domain.Message{
				ID: 5, Date: 100, Body: "answer", Out: true, OwnerUserID: 1001, Peer: peer,
				From: domain.Peer{Type: domain.PeerTypeUser, ID: 1001}, ReplyTo: &domain.MessageReply{MessageID: 4},
			},
		},
		context: domain.UpdateEvent{
			Users:         []domain.User{{ID: 3, FirstName: "Ann"}},
			Channels:      []domain.Channel{{ID: 8, Title: "Chat", Megagroup: true}},
			BotAPIReplyTo: &replied,
		},
	}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":-1000000000008,"text":"answer"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	result := roundTrip(t, json.RawMessage(rec.Body.Bytes()))["result"].(map[string]any)
	chat, _ := result["chat"].(map[string]any)
	replyTo, _ := result["reply_to_message"].(map[string]any)
	replyFrom, _ := replyTo["from"].(map[string]any)
	if chat["title"] != "Chat" || chat["type"] != "supergroup" || replyTo["text"] != "question" || replyFrom["first_name"] != "Ann" {
		t.Fatalf("result = %v, want titled chat and whole reply", result)
	}
}
