package botapi

import (
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

// wave4-misc: join request / guest queries answer what Telegram answers when
// there is nothing to act on; managed bots answer "not managed" without a
// gateway (wave5-managed: managed_bots_test.go covers the real methods).
func TestUnofferedQueriesAndManagedBots(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	h := (&handler{bots: bots, gateway: &fakeBotAPIGateway{}}).routes()
	const tooOld = "Bad Request: query is too old and response timeout expired or query ID is invalid"
	for _, tc := range []struct{ method, body, want string }{
		{"answerChatJoinRequestQuery", `{"chat_join_request_query_id":"5","result":"approve"}`, tooOld},
		{"answerChatJoinRequestQuery", `{"chat_join_request_query_id":"5","result":"maybe"}`, `Bad Request: result must be one of "approve", "decline" or "queue"`},
		{"answerChatJoinRequestQuery", `{"result":"approve"}`, tooOld},
		{"sendChatJoinRequestWebApp", `{"chat_join_request_query_id":"5","web_app_url":"https://example.com/app"}`, tooOld},
		{"sendChatJoinRequestWebApp", `{"chat_join_request_query_id":"5","web_app_url":"http://example.com/app"}`, "Bad Request: web_app_url must be an HTTPS URL"},
		{"answerGuestQuery", `{"guest_query_id":"7","result":{"type":"article","id":"1","title":"t","input_message_content":{"message_text":"x"}}}`, tooOld},
		{"answerGuestQuery", `{"guest_query_id":"7","result":"x"}`, "Bad Request: can't parse inline query result JSON object"},
		{"getManagedBotToken", `{"user_id":42}`, "Bad Request: the user is not a bot managed by the bot"},
		{"replaceManagedBotToken", `{}`, "Bad Request: invalid user_id specified"},
		{"getManagedBotAccessSettings", `{"user_id":42}`, "Bad Request: the user is not a bot managed by the bot"},
		{"setManagedBotAccessSettings", `{"user_id":42}`, "Bad Request: the user is not a bot managed by the bot"},
		{"setManagedBotAccessSettings", `{"user_id":42,"is_access_restricted":true,"added_user_ids":[1,2,3,4,5,6,7,8,9,10,11]}`, "Bad Request: added_user_ids must be a list of up to 10 user identifiers"},
		{"setManagedBotAccessSettings", `{"user_id":42,"is_access_restricted":true,"added_user_ids":[1]}`, "Bad Request: the user is not a bot managed by the bot"},
	} {
		rec := performBotAPIRequest(t, h, bots.profile, tc.method, tc.body)
		if _, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || desc != tc.want {
			t.Fatalf("%s %s = %d %q, want %q", tc.method, tc.body, rec.Code, desc, tc.want)
		}
	}
}
