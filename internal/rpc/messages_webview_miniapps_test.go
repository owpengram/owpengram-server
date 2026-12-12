package rpc

import (
	"net/url"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/miniapps"
)

// The launch data messages.requestWebView signs must pass the built-in mini
// apps' verifier unchanged: both sides implement the same WebAppData HMAC.
func TestWebViewInitDataValidatesWithMiniAppsVerifier(t *testing.T) {
	profile := domain.BotProfile{BotUserID: domain.BotFatherUserID, TokenSecret: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}
	user := domain.User{ID: 4242, FirstName: "Ann", LastName: "Lee", Username: "ann"}
	now := time.Unix(1_800_000_000, 0)
	raw, err := webViewURLWithInitData("https://me.example.org/miniapps/botfather/", "q1", profile, user, "bot_7", "android", now)
	if err != nil {
		t.Fatalf("webViewURLWithInitData: %v", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	data := u.Query().Get("tgWebAppData")
	if data == "" {
		data = fragmentValue(u.EscapedFragment(), "tgWebAppData")
	}
	token := domain.FormatBotToken(profile.BotUserID, profile.TokenSecret)
	got, err := miniapps.ValidateInitData(data, token, now.Add(time.Minute), time.Hour)
	if err != nil {
		t.Fatalf("ValidateInitData(%q): %v", data, err)
	}
	if got.User.ID != user.ID || got.StartParam != "bot_7" {
		t.Fatalf("launch = %+v", got)
	}
	if _, err := miniapps.ValidateInitData(data, "1250000017:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB", now, time.Hour); err == nil {
		t.Fatal("launch data of @BotFather validated with another bot's token")
	}
}

func fragmentValue(fragment, key string) string {
	values, _ := url.ParseQuery(fragment)
	return values.Get(key)
}
