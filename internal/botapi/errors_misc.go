package botapi

// wave4-misc: error texts of the wave 4 "misc" methods, checked against
// telegram-bot-api (Client.cpp) and TDLib. Applied after the shared tables
// (file order: errors.go, errors_chat.go, errors_misc.go, errors_small.go),
// so only markers no other table defines belong here.

var apiMiscErrorTexts = map[string]apiErrorText{
	// A closed forum topic: Telegram passes the server code through.
	"TOPIC_CLOSED": {0, "TOPIC_CLOSED"},
	// Required parameters (Client.cpp wording).
	"BOTAPI_CHAT_ID_EMPTY":               {0, "chat_id is empty"},
	"BOTAPI_ACTOR_CHAT_ID_INVALID":       {0, "actor_chat_id is not a valid Integer"},
	"BOTAPI_REACTION_ACTOR_EMPTY":        {0, "user_id or actor_chat_id must be specified"},
	"BOTAPI_PERSONAL_CHAT_LIMIT_INVALID": {0, "limit must be between 1 and 20"},
	"BOTAPI_GIFT_NAME_EMPTY":             {0, "name is empty"},
	// setMySettings.
	"BOTAPI_SETTING_BUSINESS_UNSUPPORTED":             {0, "business connections are not supported on this server"},
	"BOTAPI_SETTING_MANAGE_BOTS_UNSUPPORTED":          {0, "managed bots are not supported on this server"},
	"BOTAPI_SETTING_GUEST_QUERIES_UNSUPPORTED":        {0, "guest queries are not supported on this server"},
	"BOTAPI_SETTING_JOIN_REQUEST_QUERIES_UNSUPPORTED": {0, "join request queries are not supported on this server"},
	"BOTAPI_SETTING_TOPICS_UNSUPPORTED":               {0, "topics in private chats with bots are not supported on this server"},
	"BOTAPI_SETTING_BOT_TO_BOT_UNSUPPORTED":           {0, "bot-to-bot communication is not supported on this server"},
	"BOTAPI_CALLBACK_QUERY_MODE_UNSUPPORTED":          {0, "only the default callback_query_mode is supported on this server"},
	"BOTAPI_CALLBACK_QUERY_MODE_INVALID":              {0, "invalid callback_query_mode specified"},
	"BOTAPI_INLINE_FEEDBACK_DENOMINATOR_INVALID":      {0, "inline_feedback_share_denominator must be one of 0, 1, 10, 100 or 1000"},
	"BOTAPI_INLINE_PLACEHOLDER_TOO_LONG":              {0, "inline query placeholder is too long"},
	// setPassportDataErrors.
	"BOTAPI_PASSPORT_ERRORS_INVALID": {0, "can't parse errors JSON object"},
	"BOTAPI_PASSPORT_DATA_MISSING":   {0, "PASSPORT_DATA_MISSING"},
	// Queries and managed bots this server does not offer.
	"BOTAPI_JOIN_REQUEST_RESULT_INVALID": {0, "result must be one of \"approve\", \"decline\" or \"queue\""},
	"BOTAPI_WEB_APP_URL_INVALID":         {0, "web_app_url must be an HTTPS URL"},
	"BOTAPI_GUEST_RESULT_INVALID":        {0, "can't parse inline query result JSON object"},
	"BOTAPI_ACCESS_RESTRICTED_EMPTY":     {0, "is_access_restricted is required"},
	"BOTAPI_ADDED_USER_IDS_INVALID":      {0, "added_user_ids must be a list of up to 10 user identifiers"},
	"BOTAPI_NOT_MANAGED_BOT":             {0, "the user is not a bot managed by the bot"},
	// Member tags (setChatMemberTag).
	"ADMIN_RANK_EMOJI_NOT_ALLOWED": {0, "emoji are not allowed in the tag"},
}

var apiMiscMethodErrorTexts = map[string]map[string]apiErrorText{
	"ADMIN_RANK_INVALID": {
		"setchatmembertag": {0, "tag is too long"},
	},
	"CHAT_ADMIN_REQUIRED": {
		"setchatmembertag":          {0, "not enough rights to change the member's tag"},
		"deletemessagereaction":     {0, "not enough rights to delete reactions"},
		"deleteallmessagereactions": {0, "not enough rights to delete reactions"},
	},
}

func init() {
	for marker, entry := range apiMiscErrorTexts {
		apiErrorTexts[marker] = entry
	}
	for marker, byMethod := range apiMiscMethodErrorTexts {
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
