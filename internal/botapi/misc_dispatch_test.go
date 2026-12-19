package botapi

import (
	"context"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

type fakeMiscGateway struct {
	fakeBotAPIGateway
	calls []string
	args  []any
}

func (g *fakeMiscGateway) BotAPIDeleteMessageReaction(_ context.Context, _, chatID int64, messageID int, userID, actorChatID int64) (bool, error) {
	g.calls = append(g.calls, "deleteMessageReaction")
	g.args = append(g.args, []any{chatID, messageID, userID, actorChatID})
	return true, nil
}

func (g *fakeMiscGateway) BotAPIDeleteAllMessageReactions(_ context.Context, _, chatID, userID, actorChatID int64) (bool, error) {
	g.calls = append(g.calls, "deleteAllMessageReactions")
	g.args = append(g.args, []any{chatID, userID, actorChatID})
	return true, nil
}

func (g *fakeMiscGateway) BotAPISetChatMemberTag(_ context.Context, _, chatID, userID int64, tag string) (bool, error) {
	g.calls = append(g.calls, "setChatMemberTag")
	g.args = append(g.args, []any{chatID, userID, tag})
	return true, nil
}

func (g *fakeMiscGateway) BotAPISetVerification(_ context.Context, _, chatID int64, verify bool, description string) (bool, error) {
	g.calls = append(g.calls, "verification")
	g.args = append(g.args, []any{chatID, verify, description})
	return true, nil
}

func miscTestHandler() (http.Handler, *fakeBotAPIBots, *fakeMiscGateway) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeMiscGateway{}
	return (&handler{bots: bots, gateway: gateway}).routes(), bots, gateway
}

// wave4-misc: the chat moderation and verification methods parse their
// parameters like Client.cpp and reach the gateway.
func TestMiscChatAndVerificationMethods(t *testing.T) {
	h, bots, gateway := miscTestHandler()
	ok := func(method, body string) {
		t.Helper()
		rec := performBotAPIRequest(t, h, bots.profile, method, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", method, rec.Code, rec.Body.String())
		}
	}
	fail := func(method, body, want string) {
		t.Helper()
		rec := performBotAPIRequest(t, h, bots.profile, method, body)
		if code, desc := decodeAPIError(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || code != 400 || desc != want {
			t.Fatalf("%s %s = %d %q, want %q", method, body, rec.Code, desc, want)
		}
	}
	ok("deleteMessageReaction", `{"chat_id":-1002000000001,"message_id":5,"user_id":42}`)
	ok("deleteAllMessageReactions", `{"chat_id":-1002000000001,"actor_chat_id":-1003000000001}`)
	ok("setChatMemberTag", `{"chat_id":-1002000000001,"user_id":42,"tag":"helper"}`)
	ok("verifyUser", `{"user_id":42,"custom_description":"<b>Org</b> member","custom_description_parse_mode":"HTML"}`)
	ok("verifyChat", `{"chat_id":-1002000000001}`)
	ok("removeUserVerification", `{"user_id":42}`)
	ok("removeChatVerification", `{"chat_id":-1002000000001}`)
	fail("deleteMessageReaction", `{"chat_id":-1002000000001,"message_id":5}`, "Bad Request: user_id or actor_chat_id must be specified")
	fail("deleteMessageReaction", `{"chat_id":-1002000000001,"user_id":42}`, "Bad Request: message not found")
	fail("deleteAllMessageReactions", `{"user_id":42}`, "Bad Request: chat_id is empty")
	fail("setChatMemberTag", `{"chat_id":-1002000000001,"tag":"x"}`, "Bad Request: invalid user_id specified")
	fail("verifyUser", `{}`, "Bad Request: invalid user_id specified")

	want := []string{"deleteMessageReaction", "deleteAllMessageReactions", "setChatMemberTag", "verification", "verification", "verification", "verification"}
	if len(gateway.calls) != len(want) {
		t.Fatalf("calls = %v", gateway.calls)
	}
	if got := gateway.args[1].([]any); got[1].(int64) != 0 || got[2].(int64) != -1003000000001 {
		t.Fatalf("deleteAll args = %v", got)
	}
	if got := gateway.args[3].([]any); got[0].(int64) != 42 || got[1] != true || got[2] != "Org member" {
		t.Fatalf("verifyUser args = %v", got)
	}
	if got := gateway.args[5].([]any); got[1] != false || got[2] != "" {
		t.Fatalf("removeUserVerification args = %v", got)
	}
}

type fakeChatStickerSetGateway struct {
	fakeBotAPIGateway
	names []string
}

func (g *fakeChatStickerSetGateway) BotAPISetChatStickerSet(_ context.Context, _, _ int64, name string) (bool, error) {
	g.names = append(g.names, name)
	return true, nil
}

// wave4-misc: setChatStickerSet needs a name; deleteChatStickerSet clears it.
func TestChatStickerSetMethods(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeChatStickerSetGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	for _, tc := range []struct{ method, body string }{
		{"setChatStickerSet", `{"chat_id":-1002000000001,"sticker_set_name":"cats"}`},
		{"deleteChatStickerSet", `{"chat_id":-1002000000001}`},
	} {
		if rec := performBotAPIRequest(t, h, bots.profile, tc.method, tc.body); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", tc.method, rec.Code, rec.Body.String())
		}
	}
	rec := performBotAPIRequest(t, h, bots.profile, "setChatStickerSet", `{"chat_id":-1002000000001}`)
	if _, desc := decodeAPIError(t, rec.Body.Bytes()); desc != "Bad Request: STICKERSET_INVALID" {
		t.Fatalf("empty name = %q", desc)
	}
	if len(gateway.names) != 2 || gateway.names[0] != "cats" || gateway.names[1] != "" {
		t.Fatalf("names = %q", gateway.names)
	}
}
