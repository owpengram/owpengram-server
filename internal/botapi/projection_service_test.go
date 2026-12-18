package botapi

import (
	"encoding/json"
	"testing"

	"telesrv/internal/domain"
)

func apiMessageJSON(t *testing.T, msg domain.Message, reply *domain.Message, users []domain.User, channels []domain.Channel) map[string]any {
	t.Helper()
	if !apiMessageProjectable(msg) {
		t.Fatalf("message not projectable: %+v", msg)
	}
	data, err := json.Marshal(apiMessageWithReply(msg, reply, users, channels))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAPIMessageChannelServiceFields(t *testing.T) {
	group := []domain.Channel{{ID: 77, Title: "G", Megagroup: true}}
	users := []domain.User{{ID: 5, FirstName: "Ann"}, {ID: 6, FirstName: "Bob"}}
	base := domain.Message{ID: 10, Date: 100, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77},
		From: domain.Peer{Type: domain.PeerTypeUser, ID: 5}}

	added := base
	added.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionChatAddUser, UserIDs: []int64{6}}
	out := apiMessageJSON(t, added, nil, users, group)
	members := out["new_chat_members"].([]any)
	if len(members) != 1 || members[0].(map[string]any)["first_name"] != "Bob" ||
		out["new_chat_member"].(map[string]any)["id"] != float64(6) || out["text"] != nil {
		t.Fatalf("new_chat_members = %v", out)
	}

	joined := base
	joined.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionChatJoinedByLink, InviterUserID: 6}
	if out := apiMessageJSON(t, joined, nil, users, group); out["new_chat_members"].([]any)[0].(map[string]any)["id"] != float64(5) {
		t.Fatalf("joined by link = %v", out)
	}

	left := base
	left.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionChatDelete, UserIDs: []int64{6}}
	if out := apiMessageJSON(t, left, nil, users, group); out["left_chat_member"].(map[string]any)["id"] != float64(6) {
		t.Fatalf("left_chat_member = %v", out)
	}

	title := base
	title.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionEditTitle, Title: "New"}
	if out := apiMessageJSON(t, title, nil, users, group); out["new_chat_title"] != "New" {
		t.Fatalf("new_chat_title = %v", out)
	}

	deleted := base
	deleted.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionChatDeletePhoto}
	if out := apiMessageJSON(t, deleted, nil, users, group); out["delete_chat_photo"] != true {
		t.Fatalf("delete_chat_photo = %v", out)
	}

	closed := true
	topic := base
	topic.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionTopicEdit, Closed: &closed}
	if out := apiMessageJSON(t, topic, nil, users, group); out["forum_topic_closed"] == nil {
		t.Fatalf("forum_topic_closed = %v", out)
	}

	created := base
	created.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionTopicCreate, Title: "T", IconColor: 7322096, IconEmojiID: 9}
	if out := apiMessageJSON(t, created, nil, users, group); out["forum_topic_created"].(map[string]any)["icon_custom_emoji_id"] != "9" {
		t.Fatalf("forum_topic_created = %v", out)
	}

	call := base
	call.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionGroupCall, CallDuration: 30}
	if out := apiMessageJSON(t, call, nil, users, group); out["video_chat_ended"].(map[string]any)["duration"] != float64(30) {
		t.Fatalf("video_chat_ended = %v", out)
	}

	unknown := base
	unknown.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionHistoryClear}
	if apiMessageProjectable(unknown) {
		t.Fatal("history_clear must not reach bots")
	}
}

func TestAPIMessagePinnedMessage(t *testing.T) {
	peer := domain.Peer{Type: domain.PeerTypeUser, ID: 5}
	pin := domain.Message{ID: 11, Date: 100, Peer: peer, From: peer,
		ReplyTo: &domain.MessageReply{MessageID: 4, Peer: peer},
		Media: &domain.MessageMedia{Kind: domain.MessageMediaKindService,
			ServiceAction: &domain.MessageServiceAction{Kind: domain.MessageServiceActionPinMessage}}}
	pinned := domain.Message{ID: 4, Date: 90, Peer: peer, From: peer, Body: "hello"}
	out := apiMessageJSON(t, pin, &pinned, nil, nil)
	if out["reply_to_message"] != nil || out["pinned_message"].(map[string]any)["text"] != "hello" {
		t.Fatalf("pinned_message = %v", out)
	}
	gone := apiMessageJSON(t, pin, nil, nil, nil)
	if p := gone["pinned_message"].(map[string]any); p["message_id"] != float64(4) || p["date"] != float64(0) {
		t.Fatalf("inaccessible pinned_message = %v", gone)
	}
}

func TestAPIMessageExtraMediaKinds(t *testing.T) {
	peer := domain.Peer{Type: domain.PeerTypeUser, ID: 5}
	base := domain.Message{ID: 3, Date: 1, Peer: peer, From: peer}

	dice := base
	dice.Media = &domain.MessageMedia{Kind: domain.MessageMediaKindDice, Dice: &domain.MessageDice{Emoticon: "🎲", Value: 4}}
	if out := apiMessageJSON(t, dice, nil, nil, nil); out["dice"].(map[string]any)["value"] != float64(4) {
		t.Fatalf("dice = %v", out)
	}

	story := base
	story.Media = &domain.MessageMedia{Kind: domain.MessageMediaKindStory, Story: &domain.MessageStory{Peer: peer, ID: 8}}
	if out := apiMessageJSON(t, story, nil, nil, nil); out["story"].(map[string]any)["id"] != float64(8) {
		t.Fatalf("story = %v", out)
	}

	invoice := base
	invoice.Media = &domain.MessageMedia{Kind: domain.MessageMediaKindInvoice,
		ProductInvoice: &domain.Invoice{Title: "T", Description: "D", AmountStars: 5}}
	if out := apiMessageJSON(t, invoice, nil, nil, nil); out["invoice"].(map[string]any)["total_amount"] != float64(5) {
		t.Fatalf("invoice = %v", out)
	}

	todo := base
	todo.Media = &domain.MessageMedia{Kind: domain.MessageMediaKindTodo, Todo: &domain.MessageTodo{
		Title: "L", Items: []domain.MessageTodoItem{{ID: 1, Title: "a"}, {ID: 2, Title: "b"}},
		Completions: []domain.MessageTodoCompletion{{ID: 2, CompletedBy: 5, Date: 9}},
	}}
	out := apiMessageJSON(t, todo, nil, nil, nil)
	tasks := out["checklist"].(map[string]any)["tasks"].([]any)
	if len(tasks) != 2 || tasks[1].(map[string]any)["completion_date"] != float64(9) {
		t.Fatalf("checklist = %v", out)
	}

	giveaway := base
	giveaway.Media = &domain.MessageMedia{Kind: domain.MessageMediaKindGiveaway,
		Giveaway: &domain.MessageGiveaway{Channels: []int64{77}, Quantity: 3, UntilDate: 50, Stars: 100}}
	if out := apiMessageJSON(t, giveaway, nil, nil, nil); out["giveaway"].(map[string]any)["winner_count"] != float64(3) {
		t.Fatalf("giveaway = %v", out)
	}
}
