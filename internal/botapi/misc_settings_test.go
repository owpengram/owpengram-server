package botapi

import (
	"context"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

type fakeMySettingsGateway struct {
	fakeBotAPIGateway
	got []domain.BotAPIMySettings
}

func (g *fakeMySettingsGateway) BotAPISetMySettings(_ context.Context, _ int64, settings domain.BotAPIMySettings) (bool, error) {
	g.got = append(g.got, settings)
	return true, nil
}

// wave4-misc: setMySettings passes only the settings given; features this
// server lacks are refused when turned on. setPassportDataErrors is refused.
func TestMySettingsAndPassportMethods(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeMySettingsGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "setMySettings",
		`{"supports_inline_queries":true,"inline_query_placeholder":"","inline_feedback_share_denominator":100,"can_join_groups":false,"can_manage_bots":false,"callback_query_mode":"default"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("setMySettings = %d %s", rec.Code, rec.Body.String())
	}
	s := gateway.got[0]
	if s.SupportsInlineQueries == nil || !*s.SupportsInlineQueries || s.InlineQueryPlaceholder == nil || *s.InlineQueryPlaceholder != "" ||
		s.InlineFeedbackShareDenominator == nil || *s.InlineFeedbackShareDenominator != 100 ||
		s.CanJoinGroups == nil || *s.CanJoinGroups || s.CanReadAllGroupMessages != nil || s.NeedsInlineQueryLocation != nil {
		t.Fatalf("settings = %+v", s)
	}
	for _, tc := range []struct{ body, want string }{
		{`{"can_manage_bots":true}`, "Bad Request: managed bots are not supported on this server"},
		{`{"has_topics_enabled":true}`, "Bad Request: topics in private chats with bots are not supported on this server"},
		{`{"callback_query_mode":"inline"}`, "Bad Request: only the default callback_query_mode is supported on this server"},
		{`{"callback_query_mode":"weird"}`, "Bad Request: invalid callback_query_mode specified"},
		{`{"inline_feedback_share_denominator":"x"}`, "Bad Request: inline_feedback_share_denominator must be one of 0, 1, 10, 100 or 1000"},
	} {
		rec := performBotAPIRequest(t, h, bots.profile, "setMySettings", tc.body)
		if _, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || desc != tc.want {
			t.Fatalf("%s = %d %q", tc.body, rec.Code, desc)
		}
	}
	if len(gateway.got) != 1 {
		t.Fatalf("refused calls reached the gateway: %d", len(gateway.got))
	}
	for _, tc := range []struct{ body, want string }{
		{`{"errors":[]}`, "Bad Request: invalid user_id specified"},
		{`{"user_id":42,"errors":"nope"}`, "Bad Request: can't parse errors JSON object"},
		{`{"user_id":42,"errors":[{"source":"data","type":"passport","field_name":"x","data_hash":"aa","message":"m"}]}`, "Bad Request: PASSPORT_DATA_MISSING"},
	} {
		rec := performBotAPIRequest(t, h, bots.profile, "setPassportDataErrors", tc.body)
		if _, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || desc != tc.want {
			t.Fatalf("passport %s = %d %q", tc.body, rec.Code, desc)
		}
	}
}
