package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

// wave5-guest: answerGuestQuery, guest_message, supports_guest_queries.

type fakeGuestQueryGateway struct {
	fakeMySettingsGateway
	queryID int64
	answers []domain.BotInlineResult
}

func (g *fakeGuestQueryGateway) BotAPIAnswerGuestQuery(_ context.Context, _ int64, queryID int64, result domain.BotInlineResult) (domain.BotInlineMessageID, error) {
	if queryID != g.queryID {
		return domain.BotInlineMessageID{}, errors.New("QUERY_ID_INVALID")
	}
	g.answers = append(g.answers, result)
	g.queryID = 0 // single use
	return domain.BotInlineMessageID{DCID: 2, OwnerID: -1000000000123, ID: 7, AccessHash: 99}, nil
}

func TestAnswerGuestQuery(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeGuestQueryGateway{queryID: 77}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	const article = `{"type":"article","id":"1","title":"t","input_message_content":{"message_text":"forty two"}}`
	const tooOld = "Bad Request: query is too old and response timeout expired or query ID is invalid"
	for _, tc := range []struct{ body, want string }{
		{`{"result":` + article + `}`, tooOld},
		{`{"guest_query_id":"77","result":"x"}`, "Bad Request: can't parse inline query result JSON object"},
		{`{"guest_query_id":"abc","result":` + article + `}`, tooOld},
		{`{"guest_query_id":"78","result":` + article + `}`, tooOld},
	} {
		rec := performBotAPIRequest(t, h, bots.profile, "answerGuestQuery", tc.body)
		if _, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || desc != tc.want {
			t.Fatalf("%s = %d %q, want %q", tc.body, rec.Code, desc, tc.want)
		}
	}
	rec := performBotAPIRequest(t, h, bots.profile, "answerGuestQuery", `{"guest_query_id":"77","result":`+article+`}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("answerGuestQuery = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		OK     bool `json:"ok"`
		Result struct {
			InlineMessageID string `json:"inline_message_id"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || !body.OK || body.Result.InlineMessageID == "" {
		t.Fatalf("SentGuestMessage = %s", rec.Body.String())
	}
	if id, err := decodeBotAPIInlineMessageID(body.Result.InlineMessageID); err != nil || id.ID != 7 || id.OwnerID != -1000000000123 {
		t.Fatalf("inline_message_id decodes to %+v, %v", id, err)
	}
	if len(gateway.answers) != 1 || gateway.answers[0].Message != "forty two" {
		t.Fatalf("answers = %+v", gateway.answers)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "answerGuestQuery", `{"guest_query_id":"77","result":`+article+`}`)
	if _, desc := decodeAPIError(t, rec.Body.Bytes()); desc != tooOld {
		t.Fatalf("second answer = %q, want %q", desc, tooOld)
	}

	// setMySettings passes supports_guest_queries on instead of refusing it.
	rec = performBotAPIRequest(t, h, bots.profile, "setMySettings", `{"supports_guest_queries":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("setMySettings = %d %s", rec.Code, rec.Body.String())
	}
	if got := gateway.got[len(gateway.got)-1].SupportsGuestQueries; got == nil || !*got {
		t.Fatalf("supports_guest_queries = %v", got)
	}
}

func TestGuestMessageUpdateAndGuestAnswerProjection(t *testing.T) {
	alice := domain.User{ID: 501, FirstName: "Alice"}
	bob := domain.User{ID: 502, FirstName: "Bob"}
	bot := domain.User{ID: 1001, FirstName: "Guest", Username: "guest_helper_bot", Bot: true}
	calling := domain.Message{ID: 9, OwnerUserID: bot.ID, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: bob.ID},
		From: domain.Peer{Type: domain.PeerTypeUser, ID: alice.ID}, Date: 100, Body: "@guest_helper_bot hi"}
	event := domain.UpdateEvent{
		Type: domain.UpdateEventBotAPIEvent, BotAPIEventKind: domain.BotAPIUpdateGuestMessage, BotAPIUpdateID: 3,
		Message: calling, Users: []domain.User{alice, bob, bot},
		BotAPIEvent: &domain.BotAPIEvent{Key: "guest:5", Chat: calling.Peer, ActorUserID: alice.ID, Date: 100,
			GuestQuery: &domain.BotAPIGuestQuery{QueryID: 5, Message: calling}},
	}
	update, key, ok := apiUpdate(event)
	if !ok || key != "guest_message" {
		t.Fatalf("apiUpdate = %v %q %v", update, key, ok)
	}
	msg := update["guest_message"].(map[string]any)
	if msg["guest_query_id"] != "5" || msg["text"] != "@guest_helper_bot hi" {
		t.Fatalf("guest_message = %+v", msg)
	}
	if from := msg["from"].(map[string]any); from["id"] != alice.ID {
		t.Fatalf("guest_message from = %+v", from)
	}

	// An answer seen by another bot: from the guest bot, called by Alice.
	answer := domain.Message{ID: 10, OwnerUserID: 2002, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77},
		From: domain.Peer{Type: domain.PeerTypeUser, ID: bot.ID}, ViaBotID: bot.ID, GuestCallerUserID: alice.ID, Date: 101, Body: "hello"}
	fields := map[string]any{}
	apiMessageObjectFields(fields, answer, map[int64]domain.User{alice.ID: alice, bot.ID: bot}, nil)
	if _, ok := fields["via_bot"]; ok {
		t.Fatalf("guest answer has via_bot: %+v", fields)
	}
	if caller, _ := fields["guest_bot_caller_user"].(map[string]any); caller == nil || caller["id"] != alice.ID {
		t.Fatalf("guest_bot_caller_user = %+v", fields["guest_bot_caller_user"])
	}

	out := map[string]any{}
	apiBotFullInfo(out, domain.BotProfile{GuestChat: true})
	if out["supports_guest_queries"] != true {
		t.Fatalf("getMe supports_guest_queries = %v", out["supports_guest_queries"])
	}
}
