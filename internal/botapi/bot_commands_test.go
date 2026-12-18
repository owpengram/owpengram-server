package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

type fakeScopedBotAPIBots struct {
	fakeBotAPIBots
	scoped      map[domain.BotCommandBucket][]domain.BotCommand
	menuButtons map[int64]domain.BotMenuButton
	globalMenu  *domain.BotMenuButton
}

func newFakeScopedBotAPIBots() *fakeScopedBotAPIBots {
	return &fakeScopedBotAPIBots{
		fakeBotAPIBots: fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}},
		scoped:         map[domain.BotCommandBucket][]domain.BotCommand{},
		menuButtons:    map[int64]domain.BotMenuButton{},
	}
}

func (f *fakeScopedBotAPIBots) SetScopedBotCommands(_ context.Context, _ int64, scope domain.BotCommandScope, lang string, commands []domain.BotCommand) error {
	bucket := domain.BotCommandBucket{Scope: scope.Key(), LangCode: lang}
	if len(commands) == 0 {
		delete(f.scoped, bucket)
		return nil
	}
	f.scoped[bucket] = commands
	return nil
}

func (f *fakeScopedBotAPIBots) GetScopedBotCommands(_ context.Context, _ int64, scope domain.BotCommandScope, lang string) ([]domain.BotCommand, error) {
	return f.scoped[domain.BotCommandBucket{Scope: scope.Key(), LangCode: lang}], nil
}

func (f *fakeScopedBotAPIBots) SetBotUserMenuButton(_ context.Context, _ int64, userID int64, button domain.BotMenuButton) error {
	if button.Type == domain.BotMenuButtonDefault {
		delete(f.menuButtons, userID)
		return nil
	}
	f.menuButtons[userID] = button
	return nil
}

func (f *fakeScopedBotAPIBots) GetBotUserMenuButton(_ context.Context, _ int64, userID int64) (domain.BotMenuButton, bool, error) {
	button, ok := f.menuButtons[userID]
	return button, ok, nil
}

func (f *fakeScopedBotAPIBots) SetBotMenuButton(_ context.Context, _ int64, button domain.BotMenuButton) (int, error) {
	f.globalMenu = &button
	return 1, nil
}

func decodeCommandsResult(t *testing.T, raw json.RawMessage) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode commands %s: %v", raw, err)
	}
	return out
}

// P1-5: setMyCommands / getMyCommands / deleteMyCommands keep one list per
// scope and language_code; the default bucket stays the bot-wide list.
func TestMyCommandsPerScopeAndLanguage(t *testing.T) {
	bots := newFakeScopedBotAPIBots()
	h := (&handler{bots: bots}).routes()
	do := func(method, body string) apiResponse {
		t.Helper()
		rec := performBotAPIRequest(t, h, bots.profile, method, body)
		var resp apiResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s: decode %s: %v", method, rec.Body.String(), err)
		}
		return resp
	}
	if resp := do("setMyCommands", `{"commands":[{"command":"start","description":"Start"}]}`); !resp.OK {
		t.Fatalf("default setMyCommands = %+v", resp)
	}
	if resp := do("setMyCommands", `{"commands":[{"command":"help","description":"Help"}],"scope":{"type":"all_private_chats"}}`); !resp.OK {
		t.Fatalf("all_private_chats setMyCommands = %+v", resp)
	}
	if resp := do("setMyCommands", `{"commands":[{"command":"dopomoha","description":"Допомога"}],"scope":{"type":"all_private_chats"},"language_code":"uk"}`); !resp.OK {
		t.Fatalf("uk setMyCommands = %+v", resp)
	}
	if resp := do("setMyCommands", `{"commands":[{"command":"ban","description":"Ban"}],"scope":{"type":"chat_member","chat_id":-1000000000077,"user_id":42}}`); !resp.OK {
		t.Fatalf("chat_member setMyCommands = %+v", resp)
	}
	if resp := do("setMyCommands", `{"commands":[{"command":"mine","description":"Mine"}],"scope":{"type":"chat","chat_id":"2001"}}`); !resp.OK {
		t.Fatalf("private chat setMyCommands = %+v", resp)
	}
	if len(bots.commands) != 1 || bots.commands[0].Command != "start" {
		t.Fatalf("default commands overwritten: %#v", bots.commands)
	}
	wantBuckets := map[domain.BotCommandBucket]string{
		{Scope: "all_private_chats"}:                 "help",
		{Scope: "all_private_chats", LangCode: "uk"}: "dopomoha",
		{Scope: "chat_member:channel:77:42"}:         "ban",
		{Scope: "chat:user:2001"}:                    "mine",
	}
	for bucket, command := range wantBuckets {
		if got := bots.scoped[bucket]; len(got) != 1 || got[0].Command != command {
			t.Fatalf("bucket %+v = %#v, want %s", bucket, got, command)
		}
	}
	if got := decodeCommandsResult(t, do("getMyCommands", `{"scope":{"type":"all_private_chats"},"language_code":"uk"}`).Result); len(got) != 1 || got[0]["command"] != "dopomoha" {
		t.Fatalf("getMyCommands uk = %#v", got)
	}
	if got := decodeCommandsResult(t, do("getMyCommands", `{}`).Result); len(got) != 1 || got[0]["command"] != "start" {
		t.Fatalf("getMyCommands default = %#v", got)
	}
	// getMyCommands does not fall back: an unset bucket is an empty list.
	if got := decodeCommandsResult(t, do("getMyCommands", `{"scope":{"type":"all_group_chats"}}`).Result); len(got) != 0 {
		t.Fatalf("getMyCommands unset = %#v", got)
	}
	if resp := do("deleteMyCommands", `{"scope":{"type":"all_private_chats"},"language_code":"uk"}`); !resp.OK {
		t.Fatalf("deleteMyCommands = %+v", resp)
	}
	if _, ok := bots.scoped[domain.BotCommandBucket{Scope: "all_private_chats", LangCode: "uk"}]; ok {
		t.Fatal("uk bucket survived deleteMyCommands")
	}
}

func TestMyCommandsRejectsBadScopes(t *testing.T) {
	bots := newFakeScopedBotAPIBots()
	h := (&handler{bots: bots}).routes()
	for _, tt := range []struct{ body, want string }{
		{`{"commands":[],"scope":{"type":"everyone"}}`, "BOT_COMMAND_SCOPE_INVALID"},
		{`{"commands":[],"scope":{"type":"chat"}}`, "BOT_COMMAND_SCOPE_INVALID"},
		{`{"commands":[],"scope":{"type":"chat_administrators","chat_id":2001}}`, "CHAT_ID_INVALID"},
		{`{"commands":[],"scope":{"type":"chat_member","chat_id":-1000000000077,"user_id":0}}`, "USER_ID_INVALID"},
		{`{"commands":[],"language_code":"english"}`, "LANG_CODE_INVALID"},
	} {
		rec := performBotAPIRequest(t, h, bots.profile, "setMyCommands", tt.body)
		var resp apiResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if rec.Code != http.StatusBadRequest || resp.Description != wantAPIDesc(400, tt.want) {
			t.Fatalf("%s -> %d %s, want %s", tt.body, rec.Code, rec.Body.String(), tt.want)
		}
	}
}

// P1-12: setChatMenuButton with chat_id changes only that private chat.
func TestChatMenuButtonPerChat(t *testing.T) {
	bots := newFakeScopedBotAPIBots()
	h := (&handler{bots: bots}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "setChatMenuButton", `{"chat_id":2001,"menu_button":{"type":"web_app","text":"Shop","web_app":{"url":"https://example.com/app"}}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("setChatMenuButton = %d %s", rec.Code, rec.Body.String())
	}
	if bots.globalMenu != nil {
		t.Fatalf("per-chat button changed the bot-wide one: %#v", bots.globalMenu)
	}
	if got := bots.menuButtons[2001]; got.Type != domain.BotMenuButtonWebView || got.URL != "https://example.com/app" {
		t.Fatalf("per-chat button = %#v", got)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getChatMenuButton", `{"chat_id":2001}`)
	if rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("getChatMenuButton = %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Result map[string]any `json:"result"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Result["type"] != "web_app" || resp.Result["text"] != "Shop" {
		t.Fatalf("getChatMenuButton chat = %s", rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getChatMenuButton", `{"chat_id":3003}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Result["type"] != "default" {
		t.Fatalf("getChatMenuButton other chat = %s", rec.Body.String())
	}
	// Without chat_id: the bot-wide button.
	rec = performBotAPIRequest(t, h, bots.profile, "setChatMenuButton", `{"menu_button":{"type":"commands"}}`)
	if rec.Code != http.StatusOK || bots.globalMenu == nil || bots.globalMenu.Type != domain.BotMenuButtonCommands {
		t.Fatalf("bot-wide setChatMenuButton = %d %s %#v", rec.Code, rec.Body.String(), bots.globalMenu)
	}
	// Resetting the chat to default removes its own button.
	rec = performBotAPIRequest(t, h, bots.profile, "setChatMenuButton", `{"chat_id":2001}`)
	if _, ok := bots.menuButtons[2001]; rec.Code != http.StatusOK || ok {
		t.Fatalf("reset per-chat button = %d %s", rec.Code, rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "setChatMenuButton", `{"chat_id":-1000000000077,"menu_button":{"type":"commands"}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("group chat_id accepted: %d %s", rec.Code, rec.Body.String())
	}
}
