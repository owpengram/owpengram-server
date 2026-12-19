package botapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"telesrv/internal/domain"
)

func TestCloseRefusedInFirstTenMinutesOfALateInstance(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	now := time.Unix(1_800_000_000, 0)
	hd := &handler{bots: bots, gateway: &fakeBotAPIGateway{}}
	hd.lifecycle.now = func() time.Time { return now }
	h := hd.routes()

	// The gateway starts serving (another bot) at t=0.
	hd.lifecycle.noteServed(42)

	// A bot whose first request comes within 10 minutes of the server start
	// may close at once, as telegram-bot-api allows after a restart.
	now = now.Add(5 * time.Minute)
	if rec := performBotAPIRequest(t, h, bots.profile, "close", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("early instance close status=%d body=%s", rec.Code, rec.Body.String())
	}

	// A bot first served 20 minutes after the start must wait 10 minutes.
	late := domain.BotProfile{BotUserID: 1002, TokenSecret: "secret"}
	bots.profile = late
	now = now.Add(15 * time.Minute)
	if rec := performBotAPIRequest(t, h, late, "getMe", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("getMe status=%d", rec.Code)
	}
	now = now.Add(4 * time.Minute)
	rec := performBotAPIRequest(t, h, late, "close", `{}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("close status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Description != "Too Many Requests: retry after 360" || resp.Parameters.RetryAfter != 360 {
		t.Fatalf("close body=%s", rec.Body.String())
	}
	// logOut has no time rule.
	if rec := performBotAPIRequest(t, h, late, "logOut", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("logOut status=%d", rec.Code)
	}
	now = now.Add(6*time.Minute + time.Second)
	rec = performBotAPIRequest(t, h, late, "close", `{}`)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"result":true`)) {
		t.Fatalf("close after the window status=%d body=%s", rec.Code, rec.Body.String())
	}
}
