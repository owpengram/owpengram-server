package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

// wave5-managed: getManagedBotToken, replaceManagedBotToken and the access
// settings methods, Update.managed_bot, Message.managed_bot_created and the
// request_managed_bot keyboard button.

type fakeManagedBotGateway struct {
	fakeBotAPIGateway
	tokenCalls []bool
	setCalls   []struct {
		restricted bool
		ids        []int64
	}
	settings domain.BotAPIManagedBotAccessSettings
}

func (g *fakeManagedBotGateway) BotAPIManagedBotToken(_ context.Context, _ int64, userID int64, replace bool) (string, error) {
	if userID != 42 {
		return "", errors.New("BOTAPI_NOT_MANAGED_BOT")
	}
	g.tokenCalls = append(g.tokenCalls, replace)
	if replace {
		return "42:new", nil
	}
	return "42:old", nil
}

func (g *fakeManagedBotGateway) BotAPIManagedBotAccessSettings(_ context.Context, _ int64, userID int64) (domain.BotAPIManagedBotAccessSettings, error) {
	if userID != 42 {
		return domain.BotAPIManagedBotAccessSettings{}, errors.New("BOTAPI_NOT_MANAGED_BOT")
	}
	return g.settings, nil
}

func (g *fakeManagedBotGateway) BotAPISetManagedBotAccessSettings(_ context.Context, _ int64, userID int64, restricted bool, ids []int64) (bool, error) {
	if userID != 42 {
		return false, errors.New("BOTAPI_NOT_MANAGED_BOT")
	}
	g.setCalls = append(g.setCalls, struct {
		restricted bool
		ids        []int64
	}{restricted, ids})
	return true, nil
}

func TestManagedBotMethods(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeManagedBotGateway{settings: domain.BotAPIManagedBotAccessSettings{
		Restricted: true, Users: []domain.User{{ID: 7, FirstName: "Friend"}},
	}}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	result := func(method, body string) json.RawMessage {
		t.Helper()
		rec := performBotAPIRequest(t, h, bots.profile, method, body)
		ok, raw, desc := decodeResult(t, rec.Body.Bytes())
		if !ok {
			t.Fatalf("%s %s: %s", method, body, desc)
		}
		return raw
	}
	if got := string(result("getManagedBotToken", `{"user_id":42}`)); got != `"42:old"` {
		t.Fatalf("getManagedBotToken = %s", got)
	}
	if got := string(result("replaceManagedBotToken", `{"user_id":42}`)); got != `"42:new"` {
		t.Fatalf("replaceManagedBotToken = %s", got)
	}
	if len(gateway.tokenCalls) != 2 || gateway.tokenCalls[0] || !gateway.tokenCalls[1] {
		t.Fatalf("token calls = %v", gateway.tokenCalls)
	}
	var settings struct {
		Restricted bool             `json:"is_access_restricted"`
		Added      []map[string]any `json:"added_users"`
	}
	if err := json.Unmarshal(result("getManagedBotAccessSettings", `{"user_id":42}`), &settings); err != nil {
		t.Fatal(err)
	}
	if !settings.Restricted || len(settings.Added) != 1 || settings.Added[0]["id"] != float64(7) {
		t.Fatalf("access settings = %+v", settings)
	}
	gateway.settings = domain.BotAPIManagedBotAccessSettings{}
	if got := string(result("getManagedBotAccessSettings", `{"user_id":42}`)); got != `{"is_access_restricted":false}` {
		t.Fatalf("open access settings = %s (added_users must be omitted)", got)
	}
	// added_user_ids is read only when access is restricted.
	result("setManagedBotAccessSettings", `{"user_id":42,"is_access_restricted":true,"added_user_ids":[7,8]}`)
	result("setManagedBotAccessSettings", `{"user_id":42,"added_user_ids":"junk"}`)
	if len(gateway.setCalls) != 2 || !gateway.setCalls[0].restricted || len(gateway.setCalls[0].ids) != 2 ||
		gateway.setCalls[1].restricted || gateway.setCalls[1].ids != nil {
		t.Fatalf("set calls = %+v", gateway.setCalls)
	}

	for _, tc := range []struct{ method, body, want string }{
		{"getManagedBotToken", `{"user_id":43}`, "Bad Request: the user is not a bot managed by the bot"},
		{"replaceManagedBotToken", `{}`, "Bad Request: invalid user_id specified"},
		{"getManagedBotAccessSettings", `{"user_id":43}`, "Bad Request: the user is not a bot managed by the bot"},
		{"setManagedBotAccessSettings", `{"user_id":42,"is_access_restricted":true,"added_user_ids":[1,2,3,4,5,6,7,8,9,10,11]}`, "Bad Request: added_user_ids must be a list of up to 10 user identifiers"},
		{"setManagedBotAccessSettings", `{"user_id":42,"is_access_restricted":true,"added_user_ids":"x"}`, "Bad Request: added_user_ids must be a list of up to 10 user identifiers"},
	} {
		rec := performBotAPIRequest(t, h, bots.profile, tc.method, tc.body)
		if _, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || desc != tc.want {
			t.Fatalf("%s %s = %d %q, want %q", tc.method, tc.body, rec.Code, desc, tc.want)
		}
	}
}

func TestManagedBotProjections(t *testing.T) {
	owner := domain.User{ID: 5, FirstName: "Owner"}
	bot := domain.User{ID: 42, FirstName: "My Bot", Username: "my_bot", Bot: true}
	update, kind, ok := apiEventUpdate(domain.UpdateEvent{
		BotAPIEventKind: domain.BotAPIUpdateManagedBot,
		BotAPIEvent: &domain.BotAPIEvent{
			Key: "k", ActorUserID: owner.ID, Date: 1, ManagedBot: &domain.BotAPIManagedBotUpdated{BotUserID: bot.ID},
		},
		Users: []domain.User{owner, bot},
	}, 9)
	if !ok || kind != "managed_bot" {
		t.Fatalf("managed_bot update = %v %q", ok, kind)
	}
	body, _ := update["managed_bot"].(map[string]any)
	if u, _ := body["user"].(map[string]any); u == nil || u["id"] != int64(5) {
		t.Fatalf("managed_bot.user = %#v", body["user"])
	}
	if b, _ := body["bot"].(map[string]any); b == nil || b["id"] != int64(42) || b["is_bot"] != true || b["username"] != "my_bot" {
		t.Fatalf("managed_bot.bot = %#v", body["bot"])
	}

	media := apiMessageMedia(&domain.MessageMedia{Kind: domain.MessageMediaKindService, ServiceAction: &domain.MessageServiceAction{
		Kind: domain.MessageServiceActionManagedBotCreated, ManagedBotID: bot.ID,
	}}, map[int64]domain.User{bot.ID: bot}, nil)
	created, _ := media["managed_bot_created"].(map[string]any)
	if b, _ := created["bot"].(map[string]any); b == nil || b["id"] != int64(42) || b["is_bot"] != true {
		t.Fatalf("managed_bot_created = %#v", media)
	}

	out := map[string]any{}
	apiBotFullInfo(out, domain.BotProfile{Managed: domain.ManagedBotSettings{CanManageBots: true}})
	if out["can_manage_bots"] != true {
		t.Fatalf("getMe can_manage_bots = %v", out["can_manage_bots"])
	}
}

func TestRequestManagedBotButton(t *testing.T) {
	markup, err := replyMarkupFromAPI(json.RawMessage(`{"keyboard":[[{"text":"Create","request_managed_bot":{"request_id":3,"suggested_name":"Shop","suggested_username":"@shop_bot"}}]]}`))
	if err != nil {
		t.Fatalf("request_managed_bot: %v", err)
	}
	b := markup.Keyboard[0][0]
	if b.Type != domain.MarkupButtonRequestPeer || b.ButtonID != 3 || b.RequestPeerType != domain.RequestPeerTypeCreateBot || b.MaxQuantity != 1 ||
		b.RequestPeerFilter == nil || !b.RequestPeerFilter.BotManaged || b.RequestPeerFilter.SuggestedName != "Shop" ||
		b.RequestPeerFilter.SuggestedUsername != "shop_bot" {
		t.Fatalf("button = %+v filter = %+v", b, b.RequestPeerFilter)
	}
	if _, err := replyMarkupFromAPI(json.RawMessage(`{"keyboard":[[{"text":"Create","request_managed_bot":{}}]]}`)); err == nil {
		t.Fatal("request_managed_bot without request_id was accepted")
	}
	if _, err := replyMarkupFromAPI(json.RawMessage(`{"inline_keyboard":[[{"text":"Create","request_managed_bot":{"request_id":1}}]]}`)); err == nil {
		t.Fatal("request_managed_bot in an inline keyboard was accepted")
	}
}
