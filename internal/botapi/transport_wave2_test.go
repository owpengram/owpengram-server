package botapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// The fixtures of the older transport tests use tiny message dates and call
// setWebhook / getUpdates back to back, so the wave2 timers are off by
// default in this package's tests; the tests below switch each one on.
func init() {
	botAPISetWebhookInterval = 0
	botAPIConflictDelay = 0
	botAPIUpdateMaxAge = 0
}

func withTransportTimers(t *testing.T, now *time.Time) {
	t.Helper()
	interval, delay, age, clock := botAPISetWebhookInterval, botAPIConflictDelay, botAPIUpdateMaxAge, botAPITransportNow
	botAPISetWebhookInterval, botAPIConflictDelay, botAPIUpdateMaxAge = time.Second, 50*time.Millisecond, 24*time.Hour
	botAPITransportNow = func() time.Time { return *now }
	t.Cleanup(func() {
		botAPISetWebhookInterval, botAPIConflictDelay, botAPIUpdateMaxAge, botAPITransportNow = interval, delay, age, clock
	})
}

func TestSetWebhookRateLimitedOncePerSecond(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	withTransportTimers(t, &now)
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeBotAPIGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	if rec := performBotAPIRequest(t, h, bots.profile, "setWebhook", `{"url":"https://bot.example.test/a"}`); rec.Code != http.StatusOK {
		t.Fatalf("first setWebhook status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Even an invalid url counts: the limit is checked before validation.
	rec := performBotAPIRequest(t, h, bots.profile, "setWebhook", `{"url":"https://bot.example.test/b"}`)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), `"retry_after":1`) {
		t.Fatalf("second setWebhook status=%d body=%s", rec.Code, rec.Body.String())
	}
	// deleteWebhook and setWebhook with an empty url are not limited.
	if rec := performBotAPIRequest(t, h, bots.profile, "deleteWebhook", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("deleteWebhook status=%d", rec.Code)
	}
	if rec := performBotAPIRequest(t, h, bots.profile, "setWebhook", `{"url":""}`); rec.Code != http.StatusOK {
		t.Fatalf("empty setWebhook status=%d", rec.Code)
	}
	now = now.Add(time.Second)
	if rec := performBotAPIRequest(t, h, bots.profile, "setWebhook", `{"url":"https://bot.example.test/c"}`); rec.Code != http.StatusOK {
		t.Fatalf("setWebhook after a second status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestGetUpdatesConflictIsDelayedWhenRepeated(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	withTransportTimers(t, &now)
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeBotAPIGateway{webhookFound: true, webhook: domain.BotAPIWebhook{BotUserID: 1001, URL: "https://bot.example.test/hook"}}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	started := time.Now()
	if rec := performBotAPIRequest(t, h, bots.profile, "getUpdates", `{}`); rec.Code != http.StatusConflict {
		t.Fatalf("first conflict status=%d", rec.Code)
	}
	if time.Since(started) >= botAPIConflictDelay {
		t.Fatal("first conflict was delayed")
	}
	started = time.Now()
	if rec := performBotAPIRequest(t, h, bots.profile, "getUpdates", `{}`); rec.Code != http.StatusConflict {
		t.Fatalf("second conflict status=%d", rec.Code)
	}
	if time.Since(started) < botAPIConflictDelay {
		t.Fatal("repeated conflict was not delayed")
	}
	// After the window the next conflict is immediate again.
	now = now.Add(time.Minute)
	started = time.Now()
	performBotAPIRequest(t, h, bots.profile, "getUpdates", `{}`)
	if time.Since(started) >= botAPIConflictDelay {
		t.Fatal("conflict after the window was delayed")
	}
}

func TestGetUpdatesDropsMessagesOlderThanADay(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	withTransportTimers(t, &now)
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	message := func(id, date int) domain.UpdateEvent {
		return domain.UpdateEvent{
			Type: domain.UpdateEventNewMessage, BotAPIUpdateID: int64(id), Pts: id,
			Message: domain.Message{ID: id, Date: date, Body: "hi", Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}, From: domain.Peer{Type: domain.PeerTypeUser, ID: 2001}},
			Users:   []domain.User{{ID: 2001, FirstName: "Ann"}},
		}
	}
	old := int(now.Add(-25 * time.Hour).Unix())
	fresh := int(now.Add(-time.Hour).Unix())
	gateway := &fakeBotAPIGateway{updates: []domain.UpdateEvent{message(1, old), message(2, fresh)}}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "getUpdates", `{}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"update_id":1,`) || !strings.Contains(rec.Body.String(), `"update_id":2`) {
		t.Fatalf("getUpdates status=%d body=%s", rec.Code, rec.Body.String())
	}
	// An edit counts from its edit date.
	edited := message(3, old)
	edited.Type = domain.UpdateEventEditMessage
	edited.Message.EditDate = fresh
	if botAPIUpdateExpired(edited, now) {
		t.Fatal("recent edit of an old message expired")
	}
	if !botAPIUpdateExpired(message(4, old), now) || botAPIUpdateExpired(message(5, fresh), now) {
		t.Fatal("expiry boundary")
	}
}

type fakeScopeResolverBots struct {
	fakeScopedBotAPIBots
}

type fakeScopeResolverGateway struct {
	fakeBotAPIGateway
}

func (f *fakeScopeResolverGateway) BotAPIResolveChatUsername(_ context.Context, _ int64, username string) (int64, error) {
	if strings.EqualFold(username, "groupone") {
		return -1000000000077, nil
	}
	return 0, errors.New("CHAT_ID_INVALID")
}

func TestCommandScopeAcceptsChatUsername(t *testing.T) {
	bots := newFakeScopedBotAPIBots()
	h := (&handler{bots: bots, gateway: &fakeScopeResolverGateway{}}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "setMyCommands", `{"commands":[{"command":"ban","description":"Ban"}],"scope":{"type":"chat_administrators","chat_id":"@groupone"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("setMyCommands status=%d body=%s", rec.Code, rec.Body.String())
	}
	scope := domain.BotCommandScope{Type: domain.BotCommandScopeChatAdministrators, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}}
	if got := bots.scoped[domain.BotCommandBucket{Scope: scope.Key()}]; len(got) != 1 || got[0].Command != "ban" {
		t.Fatalf("scoped = %#v", bots.scoped)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getMyCommands", `{"scope":{"type":"chat_administrators","chat_id":"@nosuchgroup"}}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "chat not found") {
		t.Fatalf("unknown username status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHTMLParseErrorsUseTelegramWording(t *testing.T) {
	cases := map[string]string{
		"<b>bold":                 `can't parse entities: Can't find end tag corresponding to start tag "b"`,
		"<b>x</i>":                `can't parse entities: Unmatched end tag at byte offset 4, expected "</b>", found "</i>"`,
		"x</b>":                   "can't parse entities: Unexpected end tag at byte offset 1",
		"<foo>x</foo>":            `can't parse entities: Unsupported start tag "foo" at byte offset 0`,
		"<span>x</span>":          `can't parse entities: Tag "span" must have class "tg-spoiler" at byte offset 0`,
		`<a href="x`:              `can't parse entities: Unclosed start tag "a" at byte offset 0`,
		`<tg-emoji emoji-id="z">`: "can't parse entities: Invalid custom emoji identifier specified",
	}
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	h := (&handler{bots: bots, gateway: &fakeBotAPIGateway{}}).routes()
	for text, want := range cases {
		body := `{"chat_id":2001,"parse_mode":"HTML","text":` + jsonQuote(text) + `}`
		rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), jsonQuoteInner("Bad Request: "+want)) {
			t.Errorf("%q: status=%d body=%s want %q", text, rec.Code, rec.Body.String(), want)
		}
	}
}

func jsonQuote(s string) string {
	return `"` + jsonQuoteInner(s) + `"`
}

func jsonQuoteInner(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "<", `\u003c`, ">", `\u003e`, "&", `\u0026`)
	return r.Replace(s)
}
