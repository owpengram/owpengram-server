package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave3-small: a user whose client language has a dedicated bot name sees
// it; others see the default; setMyName drops the cache at once.
func TestLocalizedBotNameByViewerLanguage(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	if err := f.router.BotAPISetMyInfo(f.ctx, f.bot.ID, "uk", domain.BotInfoUpdate{SetName: true, Name: "Тетріс"}); err != nil {
		t.Fatalf("setMyName uk: %v", err)
	}
	input := []tg.InputUserClass{&tg.InputUser{UserID: f.bot.ID, AccessHash: f.bot.AccessHash}}
	nameFor := func(lang string) string {
		t.Helper()
		ctx := WithUserID(f.ctx, f.owner.ID)
		if lang != "" {
			ctx = WithClientInfo(ctx, ClientInfo{LangCode: lang})
		}
		users, err := f.router.onUsersGetUsers(ctx, input)
		if err != nil || len(users) != 1 {
			t.Fatalf("getUsers = %v, %v", users, err)
		}
		f.router.localizeBotUsers(ctx, users)
		u, ok := users[0].(*tg.User)
		if !ok {
			t.Fatalf("user = %T", users[0])
		}
		return u.FirstName
	}
	if got := nameFor("uk"); got != "Тетріс" {
		t.Fatalf("uk name = %q", got)
	}
	if got := nameFor("en"); got != "TetrisBot" {
		t.Fatalf("en name = %q", got)
	}
	if got := nameFor(""); got != "TetrisBot" {
		t.Fatalf("no-language name = %q", got)
	}
	if err := f.router.BotAPISetMyInfo(f.ctx, f.bot.ID, "uk", domain.BotInfoUpdate{SetName: true, Name: "Тетріс 2"}); err != nil {
		t.Fatalf("setMyName uk again: %v", err)
	}
	if got := nameFor("uk"); got != "Тетріс 2" {
		t.Fatalf("uk name after change = %q", got)
	}
}
