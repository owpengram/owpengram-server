package botapi

// wave3-small: error texts checked against telegram-bot-api (Client.cpp) and
// TDLib. These entries replace guessed texts of the shared tables (and add
// new markers); they are applied after the tables of errors.go and
// errors_chat.go, so they win. A marker listed in apiSmallRawErrorMarkers has
// its text removed: Telegram passes the server's bare code through there.

var apiSmallErrorTexts = map[string]apiErrorText{
	"BOTAPI_ONLY_SUPERGROUPS":      {0, "method is available only in supergroups"},
	"BOTAPI_PRIVATE_JOIN_REQUESTS": {0, "the chat can't have join requests"},
	"BOTAPI_PRIVATE_BAN":           {0, "can't ban members in private chats"},
	"BOTAPI_PRIVATE_LEAVE":         {0, "can't leave private chats"},
	"BOTAPI_MESSAGE_POLL_NOT_FOUND": {0, "message poll not found"},
	"BOTAPI_PERMISSIONS_INVALID":   {0, "can't parse permissions JSON object"},
	"CHAT_TITLE_EMPTY":             {0, "title must be non-empty"},
	// banChatSenderChat / unbanChatSenderChat sender_chat_id parsing.
	"BOTAPI_SENDER_CHAT_ID_EMPTY":   {0, "sender_chat_id is empty"},
	"BOTAPI_SENDER_CHAT_ID_INVALID": {0, "sender_chat_id is not a valid Integer"},
	// sendMediaGroup (Client.cpp get_input_message_contents, TDLib
	// check_message_group_message_contents). One item is a valid album.
	"BOTAPI_MEDIA_NOT_ARRAY":      {0, "expected an Array of InputMedia"},
	"BOTAPI_MEDIA_GROUP_EMPTY":    {0, "there are no messages to send"},
	"BOTAPI_MEDIA_GROUP_TOO_MANY": {0, "too many messages to send as an album"},
	// sendPoll (TDLib fix_formatted_text, PollOption.cpp,
	// PollManager::check_quiz_correct_option_ids).
	"POLL_QUESTION_INVALID":             {0, "text must be non-empty"},
	"POLL_OPTION_INVALID":               {0, "text must be non-empty"},
	"BOTAPI_POLL_NO_OPTIONS":            {0, "poll must have at least one answer option"},
	"BOTAPI_POLL_TOO_MANY_OPTIONS":      {0, "poll can't have more than 12 options"},
	"POLL_CORRECT_OPTION_INVALID":       {0, "wrong quiz correct_option_id"},
	"BOTAPI_POLL_CORRECT_OPTIONS_EMPTY": {0, "correct quiz option list must be non-empty"},
}

// apiSmallRawErrorMarkers are answered as the bare server code, as Telegram
// does: a poll with a single option and an open period the server refuses.
var apiSmallRawErrorMarkers = []string{"POLL_ANSWERS_INVALID", "POLL_OPEN_PERIOD_INVALID"}

var apiSmallMethodErrorTexts = map[string]map[string]apiErrorText{
	"CHAT_ADMIN_REQUIRED": {
		"setchatdescription":     {0, "not enough rights to set chat description"},
		"exportchatinvitelink":   {0, "not enough rights to manage chat invite link"},
		"approvechatjoinrequest": {0, "not enough rights to manage chat join requests"},
		"declinechatjoinrequest": {0, "not enough rights to manage chat join requests"},
	},
	"MESSAGE_ID_INVALID": {
		// copyMessages reuses forwardMessages' text upstream.
		"forwardmessages": {0, "message to forward not found"},
		"copymessages":    {0, "message to forward not found"},
	},
	"BOTAPI_MESSAGE_POLL_NOT_FOUND": {
		"stoppoll": {0, "message poll not found"},
	},
}

func init() {
	for marker, entry := range apiSmallErrorTexts {
		apiErrorTexts[marker] = entry
	}
	for _, marker := range apiSmallRawErrorMarkers {
		delete(apiErrorTexts, marker)
	}
	for marker, byMethod := range apiSmallMethodErrorTexts {
		target, ok := apiMethodErrorTexts[marker]
		if !ok {
			target = map[string]apiErrorText{}
			apiMethodErrorTexts[marker] = target
		}
		for method, entry := range byMethod {
			target[method] = entry
		}
	}
}
