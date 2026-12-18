package botapi

import (
	"encoding/json"
	"testing"

	"telesrv/internal/domain"
)

func apiEventJSON(t *testing.T, kind domain.BotAPIUpdateKind, event domain.BotAPIEvent, users []domain.User, channels []domain.Channel) map[string]any {
	t.Helper()
	item, key, ok := apiUpdate(domain.UpdateEvent{
		Type: domain.UpdateEventBotAPIEvent, BotAPIUpdateID: 9, BotAPIEvent: &event, BotAPIEventKind: kind,
		Users: users, Channels: channels,
	})
	if !ok || key != string(kind) {
		t.Fatalf("apiUpdate ok=%v key=%q", ok, key)
	}
	data, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if out["update_id"] != float64(9) {
		t.Fatalf("update_id = %v", out["update_id"])
	}
	body, _ := out[string(kind)].(map[string]any)
	if body == nil {
		t.Fatalf("update has no %s: %s", kind, data)
	}
	return body
}

func TestAPIEventUpdateMyChatMemberInGroup(t *testing.T) {
	admin := domain.ChannelAdminRights{DeleteMessages: true, PinMessages: true, BanUsers: true}
	body := apiEventJSON(t, domain.BotAPIUpdateMyChatMember, domain.BotAPIEvent{
		Key: "k", Chat: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, ActorUserID: 5, Date: 100,
		ChatMember: &domain.BotAPIChatMemberUpdate{
			Old: domain.BotAPIChatMemberState{UserID: 9000, Status: domain.BotAPIChatMemberMember},
			New: domain.BotAPIChatMemberState{UserID: 9000, Status: domain.BotAPIChatMemberAdministrator, AdminRights: admin},
		},
	}, []domain.User{{ID: 5, FirstName: "Ann"}, {ID: 9000, FirstName: "Bot", Bot: true}},
		[]domain.Channel{{ID: 77, Title: "G", Megagroup: true}})
	chat := body["chat"].(map[string]any)
	if chat["id"] != float64(-1000000000077) || chat["type"] != "supergroup" || chat["title"] != "G" {
		t.Fatalf("chat = %v", chat)
	}
	if body["from"].(map[string]any)["first_name"] != "Ann" || body["date"] != float64(100) {
		t.Fatalf("from/date = %v %v", body["from"], body["date"])
	}
	newMember := body["new_chat_member"].(map[string]any)
	if newMember["status"] != "administrator" || newMember["can_delete_messages"] != true ||
		newMember["can_pin_messages"] != true || newMember["can_restrict_members"] != true ||
		newMember["can_post_messages"] != nil || newMember["user"].(map[string]any)["is_bot"] != true {
		t.Fatalf("new_chat_member = %v", newMember)
	}
	if body["old_chat_member"].(map[string]any)["status"] != "member" {
		t.Fatalf("old_chat_member = %v", body["old_chat_member"])
	}
}

func TestAPIEventUpdateMyChatMemberBlockedInPrivate(t *testing.T) {
	body := apiEventJSON(t, domain.BotAPIUpdateMyChatMember, domain.BotAPIEvent{
		Key: "k", Chat: domain.Peer{Type: domain.PeerTypeUser, ID: 5}, ActorUserID: 5, Date: 100,
		ChatMember: &domain.BotAPIChatMemberUpdate{
			Old: domain.BotAPIChatMemberState{UserID: 9000, Status: domain.BotAPIChatMemberMember},
			New: domain.BotAPIChatMemberState{UserID: 9000, Status: domain.BotAPIChatMemberKicked},
		},
	}, []domain.User{{ID: 5, FirstName: "Ann"}}, nil)
	if chat := body["chat"].(map[string]any); chat["type"] != "private" || chat["first_name"] != "Ann" {
		t.Fatalf("chat = %v", chat)
	}
	kicked := body["new_chat_member"].(map[string]any)
	if kicked["status"] != "kicked" || kicked["until_date"] != float64(0) {
		t.Fatalf("new_chat_member = %v", kicked)
	}
}

func TestAPIEventUpdatePollAnswerReactionsAndInline(t *testing.T) {
	answer := apiEventJSON(t, domain.BotAPIUpdatePollAnswer, domain.BotAPIEvent{
		Key: "k", ActorUserID: 5, Date: 1, PollAnswer: &domain.BotAPIPollAnswer{PollID: 42, OptionIDs: []int{1}},
	}, []domain.User{{ID: 5, FirstName: "Ann"}}, nil)
	if answer["poll_id"] != "42" || answer["user"].(map[string]any)["id"] != float64(5) ||
		len(answer["option_ids"].([]any)) != 1 {
		t.Fatalf("poll_answer = %v", answer)
	}
	retracted := apiEventJSON(t, domain.BotAPIUpdatePollAnswer, domain.BotAPIEvent{
		Key: "k", ActorUserID: 5, Date: 1, PollAnswer: &domain.BotAPIPollAnswer{PollID: 42},
	}, nil, nil)
	if ids, ok := retracted["option_ids"].([]any); !ok || len(ids) != 0 {
		t.Fatalf("retracted option_ids = %v", retracted["option_ids"])
	}
	reaction := apiEventJSON(t, domain.BotAPIUpdateMessageReaction, domain.BotAPIEvent{
		Key: "k", Chat: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, ActorUserID: 5, Date: 1,
		Reaction: &domain.BotAPIMessageReaction{MessageID: 3,
			New: []domain.BotAPIReactionType{{Emoji: "👍"}, {CustomEmojiID: 12}}},
	}, nil, nil)
	newReaction := reaction["new_reaction"].([]any)
	if len(newReaction) != 2 || newReaction[0].(map[string]any)["emoji"] != "👍" ||
		newReaction[1].(map[string]any)["custom_emoji_id"] != "12" || len(reaction["old_reaction"].([]any)) != 0 {
		t.Fatalf("message_reaction = %v", reaction)
	}
	count := apiEventJSON(t, domain.BotAPIUpdateMessageReactionCount, domain.BotAPIEvent{
		Key: "k", Chat: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, Date: 1,
		ReactionCount: &domain.BotAPIMessageReactionCount{MessageID: 3,
			Reactions: []domain.BotAPIReactionCount{{Type: domain.BotAPIReactionType{Emoji: "🔥"}, Count: 4}}},
	}, nil, nil)
	if r := count["reactions"].([]any)[0].(map[string]any); r["total_count"] != float64(4) {
		t.Fatalf("message_reaction_count = %v", count)
	}
	query := apiEventJSON(t, domain.BotAPIUpdateInlineQuery, domain.BotAPIEvent{
		Key: "k", ActorUserID: 5, Date: 1,
		InlineQuery: &domain.BotAPIInlineQuery{QueryID: 123, Query: "cats", Offset: "", ChatType: "sender",
			Location: &domain.MessageGeoPoint{Lat: 1.5, Long: 2.5}},
	}, nil, nil)
	if query["id"] != "123" || query["query"] != "cats" || query["chat_type"] != "sender" || query["offset"] != "" ||
		query["location"].(map[string]any)["latitude"] != 1.5 {
		t.Fatalf("inline_query = %v", query)
	}
	chosen := apiEventJSON(t, domain.BotAPIUpdateChosenInlineResult, domain.BotAPIEvent{
		Key: "k", ActorUserID: 5, Date: 1,
		ChosenInline: &domain.BotAPIChosenInlineResult{ResultID: "r1", Query: "cats",
			InlineMessageID: &domain.BotInlineMessageID{DCID: 1, OwnerID: 5, ID: 7, AccessHash: 9}},
	}, nil, nil)
	if chosen["result_id"] != "r1" || chosen["query"] != "cats" || chosen["inline_message_id"] == nil {
		t.Fatalf("chosen_inline_result = %v", chosen)
	}
}

func TestAPIEventUpdatePollStateCarriesCounts(t *testing.T) {
	poll := &domain.MessagePoll{ID: 42, Question: "Q", Quiz: true, Answers: []domain.MessagePollAnswer{
		{Text: "a", Option: []byte{0}}, {Text: "b", Option: []byte{1}},
	}}
	poll.Results = &domain.MessagePollResults{TotalVoters: 3, Voters: []domain.MessagePollAnswerVoters{
		{Option: []byte{0}, Voters: 1}, {Option: []byte{1}, Voters: 2, Correct: true},
	}}
	state := domain.NewBotAPIPollState(poll)
	stored := *poll
	stored.Results = nil
	event := domain.BotAPIEvent{Key: "p", Date: 1, Poll: &stored, PollState: state}
	// The queue stores the event as JSON: results must survive that.
	out := apiEventJSON(t, domain.BotAPIUpdatePoll, *event.Clone(), nil, nil)
	options := out["options"].([]any)
	if out["id"] != "42" || out["total_voter_count"] != float64(3) ||
		options[1].(map[string]any)["voter_count"] != float64(2) || out["correct_option_ids"].([]any)[0] != float64(1) {
		t.Fatalf("poll = %v", out)
	}
}

func TestAPIUserLanguageCode(t *testing.T) {
	user := apiUser(domain.User{ID: 5, FirstName: "Ann", BotAPILanguageCode: "uk"})
	if user["language_code"] != "uk" {
		t.Fatalf("user = %v", user)
	}
	bot := apiUser(domain.User{ID: 6, FirstName: "Bot", Bot: true, BotAPILanguageCode: "uk"})
	if _, ok := bot["language_code"]; ok {
		t.Fatalf("bot = %v", bot)
	}
	if _, ok := apiUser(domain.User{ID: 7, FirstName: "X"})["language_code"]; ok {
		t.Fatal("empty language_code must be omitted")
	}
}
