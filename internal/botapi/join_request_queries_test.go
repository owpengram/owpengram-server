package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/rpc"
)

// wave5-joinq: the production gateway answers join request queries.
var _ JoinRequestQueryGatewayService = (*rpc.Router)(nil)

type fakeJoinRequestQueryGateway struct {
	fakeBotAPIGateway
	calls []string
	err   error
}

func (g *fakeJoinRequestQueryGateway) BotAPIAnswerChatJoinRequestQuery(_ context.Context, _ int64, queryID, result string) (bool, error) {
	g.calls = append(g.calls, "answer:"+queryID+":"+result)
	return g.err == nil, g.err
}

func (g *fakeJoinRequestQueryGateway) BotAPISendChatJoinRequestWebApp(_ context.Context, _ int64, queryID, webAppURL string) (bool, error) {
	g.calls = append(g.calls, "webapp:"+queryID+":"+webAppURL)
	return g.err == nil, g.err
}

// wave5-joinq: parameters are checked like Telegram before the gateway;
// the gateway's errors keep Telegram's texts.
func TestJoinRequestQueryMethods(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeJoinRequestQueryGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	const tooOld = "Bad Request: query is too old and response timeout expired or query ID is invalid"
	for _, tc := range []struct{ method, body, want string }{
		{"answerChatJoinRequestQuery", `{"chat_join_request_query_id":"5","result":"maybe"}`, `Bad Request: result must be one of "approve", "decline" or "queue"`},
		{"answerChatJoinRequestQuery", `{"result":"approve"}`, tooOld},
		{"sendChatJoinRequestWebApp", `{"chat_join_request_query_id":"5","web_app_url":"http://example.com/app"}`, "Bad Request: web_app_url must be an HTTPS URL"},
		{"sendChatJoinRequestWebApp", `{"web_app_url":"https://example.com/app"}`, tooOld},
	} {
		rec := performBotAPIRequest(t, h, bots.profile, tc.method, tc.body)
		if _, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || desc != tc.want {
			t.Fatalf("%s %s = %d %q, want %q", tc.method, tc.body, rec.Code, desc, tc.want)
		}
	}
	if len(gateway.calls) != 0 {
		t.Fatalf("refused calls reached the gateway: %v", gateway.calls)
	}
	for _, tc := range []struct{ method, body, call string }{
		{"answerChatJoinRequestQuery", `{"chat_join_request_query_id":"77","result":"approve"}`, "answer:77:approve"},
		{"answerChatJoinRequestQuery", `{"chat_join_request_query_id":"77","result":"queue"}`, "answer:77:queue"},
		{"sendChatJoinRequestWebApp", `{"chat_join_request_query_id":"77","web_app_url":"https://example.com/app"}`, "webapp:77:https://example.com/app"},
	} {
		gateway.calls = nil
		rec := performBotAPIRequest(t, h, bots.profile, tc.method, tc.body)
		if rec.Code != http.StatusOK || len(gateway.calls) != 1 || gateway.calls[0] != tc.call {
			t.Fatalf("%s = %d %s, calls %v", tc.method, rec.Code, rec.Body.String(), gateway.calls)
		}
	}
	gateway.err = errors.New("QUERY_ID_INVALID")
	rec := performBotAPIRequest(t, h, bots.profile, "answerChatJoinRequestQuery", `{"chat_join_request_query_id":"77","result":"decline"}`)
	if _, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || desc != tooOld {
		t.Fatalf("unknown query = %d %q", rec.Code, desc)
	}
}

// wave5-joinq: setMySettings passes supports_join_request_queries through
// and getMe reports it.
func TestJoinRequestQueriesSettingAndGetMe(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret", JoinRequestQueries: true}}
	gateway := &fakeMySettingsGateway{}
	gateway.self = domain.User{ID: 1001, Bot: true, FirstName: "Guard", Username: "guard_bot"}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "setMySettings", `{"supports_join_request_queries":true}`)
	if rec.Code != http.StatusOK || len(gateway.got) != 1 || gateway.got[0].SupportsJoinRequestQueries == nil || !*gateway.got[0].SupportsJoinRequestQueries {
		t.Fatalf("setMySettings = %d %s %+v", rec.Code, rec.Body.String(), gateway.got)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getMe", `{}`)
	var body struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || !body.OK {
		t.Fatalf("getMe = %s", rec.Body.String())
	}
	if body.Result["supports_join_request_queries"] != true {
		t.Fatalf("getMe supports_join_request_queries = %v", body.Result["supports_join_request_queries"])
	}
}

// wave5-joinq: the guard bot's chat_join_request carries query_id as a
// string; other administrators get none.
func TestChatJoinRequestQueryIDProjection(t *testing.T) {
	event := domain.BotAPIEvent{
		Chat: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, ActorUserID: 2001, Date: 100,
		JoinRequest: &domain.BotAPIChatJoinRequest{UserID: 2001, QueryID: 9007199254740993},
	}
	out := apiChatJoinRequest(event, nil, nil)
	if out["query_id"] != "9007199254740993" {
		t.Fatalf("query_id = %#v", out["query_id"])
	}
	event.JoinRequest.QueryID = 0
	if _, ok := apiChatJoinRequest(event, nil, nil)["query_id"]; ok {
		t.Fatal("query_id without a query")
	}
}
