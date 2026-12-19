package botapi

import (
	"net/http"
	"testing"
)

// wave3-small: the corrected texts, as telegram-bot-api / TDLib word them.
func TestSmallErrorTexts(t *testing.T) {
	for _, test := range []struct{ marker, method, want string }{
		{"BOTAPI_PRIVATE_BAN", "banchatmember", "Bad Request: can't ban members in private chats"},
		{"BOTAPI_PRIVATE_BAN", "banchatsenderchat", "Bad Request: can't ban members in private chats"},
		{"BOTAPI_PRIVATE_MEMBER_STATUS", "unbanchatsenderchat", "Bad Request: chat member status can't be changed in private chats"},
		{"BOTAPI_PRIVATE_LEAVE", "leavechat", "Bad Request: can't leave private chats"},
		{"BOTAPI_ONLY_SUPERGROUPS", "restrictchatmember", "Bad Request: method is available only in supergroups"},
		{"CHAT_ADMIN_REQUIRED", "setchatdescription", "Bad Request: not enough rights to set chat description"},
		{"CHAT_ADMIN_REQUIRED", "exportchatinvitelink", "Bad Request: not enough rights to manage chat invite link"},
		{"CHAT_ADMIN_REQUIRED", "approvechatjoinrequest", "Bad Request: not enough rights to manage chat join requests"},
		{"CHAT_TITLE_EMPTY", "setchattitle", "Bad Request: title must be non-empty"},
		{"BOTAPI_PERMISSIONS_INVALID", "setchatpermissions", "Bad Request: can't parse permissions JSON object"},
		{"MESSAGE_ID_INVALID", "forwardmessages", "Bad Request: message to forward not found"},
		{"MESSAGE_ID_INVALID", "copymessages", "Bad Request: message to forward not found"},
		{"BOTAPI_MESSAGE_POLL_NOT_FOUND", "stoppoll", "Bad Request: message poll not found"},
		{"BOTAPI_MEDIA_GROUP_EMPTY", "sendmediagroup", "Bad Request: there are no messages to send"},
		{"BOTAPI_MEDIA_GROUP_TOO_MANY", "sendmediagroup", "Bad Request: too many messages to send as an album"},
		{"POLL_QUESTION_INVALID", "sendpoll", "Bad Request: text must be non-empty"},
		{"POLL_ANSWERS_INVALID", "sendpoll", "Bad Request: POLL_ANSWERS_INVALID"},
		{"BOTAPI_POLL_NO_OPTIONS", "sendpoll", "Bad Request: poll must have at least one answer option"},
		{"POLL_CORRECT_OPTION_INVALID", "sendpoll", "Bad Request: wrong quiz correct_option_id"},
		{"Not enough rights to create a topic", "createforumtopic", "Bad Request: not enough rights to create a topic"},
		{"Name must be non-empty", "createforumtopic", "Bad Request: name must be non-empty"},
		{"BOTAPI_SENDER_CHAT_ID_EMPTY", "banchatsenderchat", "Bad Request: sender_chat_id is empty"},
	} {
		got := telegramAPIError(http.StatusBadRequest, test.marker, test.method)
		if got.Code != http.StatusBadRequest || got.Description != test.want {
			t.Errorf("%s/%s = %d %q, want %q", test.marker, test.method, got.Code, got.Description, test.want)
		}
	}
}
