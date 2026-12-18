package botapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"telesrv/internal/domain"
)

func TestFloodLimiterBuckets(t *testing.T) {
	now := time.Unix(1700000000, 0)
	limiter := newFloodLimiter()
	limiter.now = func() time.Time { return now }

	// A private chat takes a short burst, then about one message a second.
	for i := 0; i < int(floodRulePrivate.burst); i++ {
		if ok, _ := limiter.allow(1, "2001"); !ok {
			t.Fatalf("private message %d refused", i)
		}
	}
	ok, wait := limiter.allow(1, "2001")
	if ok || wait <= 0 || wait > time.Second {
		t.Fatalf("over the private limit: ok=%v wait=%v", ok, wait)
	}
	if ok, _ := limiter.allow(1, "2002"); !ok {
		t.Fatal("another chat was limited by the first one")
	}
	now = now.Add(time.Second)
	if ok, _ := limiter.allow(1, "2001"); !ok {
		t.Fatal("private chat did not refill after a second")
	}

	// A group takes 20 messages a minute.
	for i := 0; i < 20; i++ {
		if ok, _ := limiter.allow(2, "-1000000000077"); !ok {
			t.Fatalf("group message %d refused", i)
		}
	}
	if ok, wait := limiter.allow(2, "-1000000000077"); ok || wait < 2*time.Second || wait > 3*time.Second {
		t.Fatalf("over the group limit: ok=%v wait=%v", ok, wait)
	}

	// The whole bot takes about 30 messages a second across chats.
	sent := 0
	for i := 0; i < 100; i++ {
		if ok, _ := limiter.allow(3, fmt.Sprint(5000+i)); ok {
			sent++
		}
	}
	if sent != int(floodRuleBot.burst) {
		t.Fatalf("bot-wide burst = %d, want %d", sent, int(floodRuleBot.burst))
	}

	// Full buckets are forgotten.
	now = now.Add(2 * floodSweepInterval)
	limiter.allow(4, "")
	if len(limiter.buckets) != 1 {
		t.Fatalf("buckets after sweep = %d", len(limiter.buckets))
	}
}

func TestFloodLimitAnswers429WithRetryAfterAndKeepsBodiesReadable(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeBotAPIGateway{}
	hs := &handler{bots: bots, gateway: gateway}
	WithFloodLimits(true)(hs)
	h := hs.routes()

	for i := 0; i < int(floodRulePrivate.burst); i++ {
		gateway.sendCalled = false
		rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", fmt.Sprintf(`{"chat_id":2001,"text":"m%d"}`, i))
		if rec.Code != http.StatusOK || !gateway.sendCalled || gateway.sendText != fmt.Sprintf("m%d", i) {
			t.Fatalf("message %d status=%d body=%s text=%q", i, rec.Code, rec.Body.String(), gateway.sendText)
		}
	}
	gateway.sendCalled = false
	rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":"2001","text":"too many"}`)
	var resp struct {
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusTooManyRequests || resp.ErrorCode != 429 || resp.Description != "Too Many Requests: retry after 1" ||
		resp.Parameters.RetryAfter != 1 || gateway.sendCalled {
		t.Fatalf("limited status=%d body=%s sent=%v", rec.Code, rec.Body.String(), gateway.sendCalled)
	}
	// Chat actions are not messages.
	if rec := performBotAPIRequest(t, h, bots.profile, "sendChatAction", `{"chat_id":2001,"action":"typing"}`); rec.Code == http.StatusTooManyRequests {
		t.Fatalf("sendChatAction was flood limited: %s", rec.Body.String())
	}

	// Multipart and form bodies are still parsed by the handler after the
	// limiter read chat_id from them.
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("chat_id", "3001")
	_ = writer.WriteField("text", "multipart")
	_ = writer.Close()
	token := domain.FormatBotToken(1001, "secret")
	req := httptest.NewRequest(http.MethodPost, "/bot"+token+"/sendMessage", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	mrec := httptest.NewRecorder()
	h.ServeHTTP(mrec, req)
	if mrec.Code != http.StatusOK || gateway.sendChatID != 3001 || gateway.sendText != "multipart" {
		t.Fatalf("multipart status=%d body=%s chat=%d text=%q", mrec.Code, mrec.Body.String(), gateway.sendChatID, gateway.sendText)
	}
	req = httptest.NewRequest(http.MethodPost, "/bot"+token+"/sendMessage", bytes.NewBufferString("chat_id=3002&text=form"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	frec := httptest.NewRecorder()
	h.ServeHTTP(frec, req)
	if frec.Code != http.StatusOK || gateway.sendChatID != 3002 || gateway.sendText != "form" {
		t.Fatalf("form status=%d body=%s chat=%d text=%q", frec.Code, frec.Body.String(), gateway.sendChatID, gateway.sendText)
	}
}

func TestFloodLimitKeepsOversizedUploadError(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	hs := &handler{bots: bots, gateway: &fakeBotAPIGateway{}}
	WithFloodLimits(true)(hs)
	h := hs.routes()
	token := domain.FormatBotToken(1001, "secret")
	req := httptest.NewRequest(http.MethodPost, "/bot"+token+"/sendDocument", bytes.NewBufferString("--x\r\nbroken"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("broken multipart status=%d body=%s", rec.Code, rec.Body.String())
	}
}
