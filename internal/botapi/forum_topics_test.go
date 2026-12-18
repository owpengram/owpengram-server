package botapi

import (
	"context"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

type forumCall struct {
	method  string
	chatID  int64
	topicID int
	edit    domain.EditChannelForumTopicRequest
}

type fakeForumGateway struct {
	fakeBotAPIGateway
	calls []forumCall
	err   error
}

func (f *fakeForumGateway) BotAPICreateForumTopic(_ context.Context, _ int64, chatID int64, name string, iconColor int, iconEmojiID int64) (domain.ChannelForumTopic, error) {
	f.calls = append(f.calls, forumCall{method: "create", chatID: chatID})
	if f.err != nil {
		return domain.ChannelForumTopic{}, f.err
	}
	return domain.ChannelForumTopic{TopicID: 77, Title: name, IconColor: iconColor, IconEmojiID: iconEmojiID}, nil
}

func (f *fakeForumGateway) BotAPIEditForumTopic(_ context.Context, _ int64, chatID int64, topicID int, edit domain.EditChannelForumTopicRequest) (bool, error) {
	f.calls = append(f.calls, forumCall{method: "edit", chatID: chatID, topicID: topicID, edit: edit})
	return f.err == nil, f.err
}

func (f *fakeForumGateway) BotAPIDeleteForumTopic(_ context.Context, _ int64, chatID int64, topicID int) (bool, error) {
	f.calls = append(f.calls, forumCall{method: "delete", chatID: chatID, topicID: topicID})
	return f.err == nil, f.err
}

func (f *fakeForumGateway) BotAPIUnpinAllForumTopicMessages(_ context.Context, _ int64, chatID int64, topicID int) (bool, error) {
	f.calls = append(f.calls, forumCall{method: "unpin", chatID: chatID, topicID: topicID})
	return f.err == nil, f.err
}

func TestForumTopicMethods(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeForumGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	rec := performBotAPIRequest(t, h, bots.profile, "createForumTopic", `{"chat_id":-1002000000001,"name":"Ideas","icon_color":16766590,"icon_custom_emoji_id":"5312536423851630001"}`)
	want := "{\"ok\":true,\"result\":{\"icon_color\":16766590,\"icon_custom_emoji_id\":\"5312536423851630001\",\"message_thread_id\":77,\"name\":\"Ideas\"}}\n"
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gateway.calls[0].chatID != -1002000000001 {
		t.Fatalf("create chat = %d", gateway.calls[0].chatID)
	}

	gateway.calls = nil
	for _, method := range []string{"closeForumTopic", "reopenForumTopic", "deleteForumTopic", "unpinAllForumTopicMessages"} {
		rec = performBotAPIRequest(t, h, bots.profile, method, `{"chat_id":-1002000000001,"message_thread_id":77}`)
		if rec.Code != http.StatusOK || rec.Body.String() != "{\"ok\":true,\"result\":true}\n" {
			t.Fatalf("%s status=%d body=%s", method, rec.Code, rec.Body.String())
		}
	}
	if len(gateway.calls) != 4 || *gateway.calls[0].edit.Closed != true || *gateway.calls[1].edit.Closed != false ||
		gateway.calls[2].method != "delete" || gateway.calls[3].method != "unpin" || gateway.calls[3].topicID != 77 {
		t.Fatalf("calls = %+v", gateway.calls)
	}

	gateway.calls = nil
	rec = performBotAPIRequest(t, h, bots.profile, "unpinAllGeneralForumTopicMessages", `{"chat_id":-1002000000001}`)
	if rec.Code != http.StatusOK || len(gateway.calls) != 1 || gateway.calls[0].topicID != 1 {
		t.Fatalf("general unpin status=%d calls=%+v", rec.Code, gateway.calls)
	}

	// editForumTopic changes only the fields that are present; an empty
	// icon_custom_emoji_id removes the icon.
	gateway.calls = nil
	rec = performBotAPIRequest(t, h, bots.profile, "editForumTopic", `{"chat_id":-1002000000001,"message_thread_id":77,"icon_custom_emoji_id":""}`)
	if rec.Code != http.StatusOK || len(gateway.calls) != 1 || gateway.calls[0].edit.Title != nil ||
		gateway.calls[0].edit.IconEmojiID == nil || *gateway.calls[0].edit.IconEmojiID != 0 {
		t.Fatalf("edit status=%d calls=%+v", rec.Code, gateway.calls)
	}

	rec = performBotAPIRequest(t, h, bots.profile, "closeForumTopic", `{"chat_id":-1002000000001}`)
	if rec.Code != http.StatusBadRequest || rec.Body.String() != "{\"description\":\"Bad Request: message thread not found\",\"error_code\":400,\"ok\":false}\n" {
		t.Fatalf("missing thread status=%d body=%s", rec.Code, rec.Body.String())
	}

	gateway.err = forumTestTextErr("Not enough rights to create a topic")
	rec = performBotAPIRequest(t, h, bots.profile, "createForumTopic", `{"chat_id":-1002000000001,"name":"x"}`)
	if rec.Code != http.StatusBadRequest || rec.Body.String() != "{\"description\":\"Bad Request: not enough rights to create a topic\",\"error_code\":400,\"ok\":false}\n" {
		t.Fatalf("rights status=%d body=%s", rec.Code, rec.Body.String())
	}

	// The General topic edits are not served.
	rec = performBotAPIRequest(t, h, bots.profile, "closeGeneralForumTopic", `{"chat_id":-1002000000001}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("closeGeneralForumTopic status=%d", rec.Code)
	}
}

type forumTestTextErr string

func (e forumTestTextErr) Error() string             { return string(e) }
func (e forumTestTextErr) BotAPIErrorMarker() string { return string(e) }
