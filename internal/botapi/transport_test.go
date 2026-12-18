package botapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"telesrv/internal/domain"
)

func TestAPIBoolFollowsTelegramToBool(t *testing.T) {
	for _, raw := range []string{"true", "TRUE", "True", "yes", "YES", "1", " true "} {
		if !apiBool(raw) {
			t.Fatalf("apiBool(%q) = false", raw)
		}
	}
	for _, raw := range []string{"", "false", "0", "no", "t", "T", "on", "y", "2"} {
		if apiBool(raw) {
			t.Fatalf("apiBool(%q) = true", raw)
		}
	}
}

func TestTDIntegerParsesLikeGetIntegerArg(t *testing.T) {
	tests := []struct {
		raw      string
		fallback int64
		lo, hi   int64
		want     int64
	}{
		{"", 100, 1, 100, 100},
		{"0", 100, 1, 100, 1},
		{"abc", 100, 1, 100, 1},
		{"12abc", 100, 1, 100, 12},
		{"500", 100, 1, 100, 100},
		{"-5", 0, 0, 50, 0},
		{"-20", 0, -1 << 31, 1<<31 - 1, -20},
	}
	for _, tt := range tests {
		if got := tdInteger(tt.raw, tt.fallback, tt.lo, tt.hi); got != tt.want {
			t.Fatalf("tdInteger(%q) = %d, want %d", tt.raw, got, tt.want)
		}
	}
}

func TestQueryStringParametersMergeWithJSONAndMultipartBodies(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeBotAPIGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	token := domain.FormatBotToken(1001, "secret")

	req := httptest.NewRequest(http.MethodPost, "/bot"+token+"/sendMessage?chat_id=2001", strings.NewReader(`{"text":"from json"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || gateway.sendChatID != 2001 || gateway.sendText != "from json" {
		t.Fatalf("json+query status=%d body=%s chat=%d text=%q", rec.Code, rec.Body.String(), gateway.sendChatID, gateway.sendText)
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("text", "from multipart")
	_ = writer.Close()
	req = httptest.NewRequest(http.MethodPost, "/bot"+token+"/sendMessage?chat_id=2002&disable_notification=yes", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || gateway.sendChatID != 2002 || gateway.sendText != "from multipart" || !gateway.sendSilent {
		t.Fatalf("multipart+query status=%d body=%s chat=%d text=%q silent=%v", rec.Code, rec.Body.String(), gateway.sendChatID, gateway.sendText, gateway.sendSilent)
	}

	// An empty JSON body is a call without parameters, not a parse error.
	req = httptest.NewRequest(http.MethodGet, "/bot"+token+"/getWebhookInfo", nil)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty json body status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestGetUpdatesClampsParametersInsteadOfFailing(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeBotAPIGateway{updates: webhookEvents(5, 6, 7)}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	rec := performBotAPIRequest(t, h, bots.profile, "getUpdates", `{"offset":"garbage","limit":0}`)
	var resp struct {
		OK     bool              `json:"ok"`
		Result []json.RawMessage `json:"result"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || !resp.OK || len(resp.Result) != 1 {
		t.Fatalf("limit=0 status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gateway.updateOffset != 0 {
		t.Fatalf("garbage offset reached gateway as %d", gateway.updateOffset)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getUpdates", `{"offset":-50000,"limit":1000}`)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || len(resp.Result) != 3 {
		t.Fatalf("huge negative offset status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gateway.updateOffset != -botAPIMaxNegativeOffset {
		t.Fatalf("offset = %d, want %d", gateway.updateOffset, -botAPIMaxNegativeOffset)
	}
}

// pollTestGateway serves no updates, wakes long polls quickly and keeps a
// shared poll lease, so two handlers behave like two gateway instances.
type pollTestGateway struct {
	*fakeBotAPIGateway
	mu    sync.Mutex
	owner string
	calls int
}

func (g *pollTestGateway) BotAPIUpdates(context.Context, int64, int64) ([]domain.UpdateEvent, error) {
	g.mu.Lock()
	g.calls++
	g.mu.Unlock()
	return nil, nil
}

func (g *pollTestGateway) BotAPIUpdateWaitVersion(int64) uint64 { return 0 }

func (g *pollTestGateway) WaitBotAPIUpdate(ctx context.Context, _ int64, _ uint64, timeout time.Duration) bool {
	timer := time.NewTimer(min(timeout, 20*time.Millisecond))
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
	return false
}

func (g *pollTestGateway) AcquireBotAPIPollLease(_ context.Context, _ int64, owner string, _ time.Duration) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.owner != "" && g.owner != owner {
		return false, nil
	}
	g.owner = owner
	return true, nil
}

func (g *pollTestGateway) ReleaseBotAPIPollLease(_ context.Context, _ int64, owner string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.owner == owner {
		g.owner = ""
	}
	return nil
}

func (g *pollTestGateway) RenewBotAPIPollLease(_ context.Context, _ int64, owner string, _ time.Duration) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.owner == owner, nil
}

func (g *pollTestGateway) TakeOverBotAPIPollLease(_ context.Context, _ int64, owner string, _ time.Duration) error {
	g.mu.Lock()
	g.owner = owner
	g.mu.Unlock()
	return nil
}

func startLongPoll(t *testing.T, h http.Handler, profile domain.BotProfile) <-chan *httptest.ResponseRecorder {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- performBotAPIRequest(t, h, profile, "getUpdates", `{"timeout":30}`)
	}()
	return done
}

func waitPollStarted(t *testing.T, gateway *pollTestGateway) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		gateway.mu.Lock()
		calls := gateway.calls
		gateway.mu.Unlock()
		if calls > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("long poll did not start")
}

func awaitResponse(t *testing.T, done <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case rec := <-done:
		return rec
	case <-time.After(10 * time.Second):
		t.Fatal("long poll was not terminated")
		return nil
	}
}

func TestNewGetUpdatesTerminatesThePendingOne(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &pollTestGateway{fakeBotAPIGateway: &fakeBotAPIGateway{}}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	first := startLongPoll(t, h, bots.profile)
	waitPollStarted(t, gateway)
	second := performBotAPIRequest(t, h, bots.profile, "getUpdates", `{"timeout":0}`)
	if second.Code != http.StatusOK {
		t.Fatalf("new getUpdates status=%d body=%s", second.Code, second.Body.String())
	}
	old := awaitResponse(t, first)
	if old.Code != http.StatusConflict || !strings.Contains(old.Body.String(), "Conflict: terminated by other getUpdates request; make sure that only one bot instance is running") {
		t.Fatalf("old getUpdates status=%d body=%s", old.Code, old.Body.String())
	}
}

func TestGetUpdatesOnAnotherInstanceTakesTheStreamOver(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &pollTestGateway{fakeBotAPIGateway: &fakeBotAPIGateway{}}
	instanceA := (&handler{bots: bots, gateway: gateway}).routes()
	instanceB := (&handler{bots: bots, gateway: gateway}).routes()

	first := startLongPoll(t, instanceA, bots.profile)
	waitPollStarted(t, gateway)
	second := performBotAPIRequest(t, instanceB, bots.profile, "getUpdates", `{"timeout":0}`)
	if second.Code != http.StatusOK {
		t.Fatalf("new getUpdates status=%d body=%s", second.Code, second.Body.String())
	}
	old := awaitResponse(t, first)
	if old.Code != http.StatusConflict || !strings.Contains(old.Body.String(), "terminated by other getUpdates request") {
		t.Fatalf("old getUpdates status=%d body=%s", old.Code, old.Body.String())
	}
}

func TestSetWebhookTerminatesLongPoll(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &pollTestGateway{fakeBotAPIGateway: &fakeBotAPIGateway{}}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	first := startLongPoll(t, h, bots.profile)
	waitPollStarted(t, gateway)
	set := performBotAPIRequest(t, h, bots.profile, "setWebhook", `{"url":"https://bot.example.test/hook"}`)
	if set.Code != http.StatusOK || !gateway.webhookFound {
		t.Fatalf("setWebhook status=%d body=%s", set.Code, set.Body.String())
	}
	old := awaitResponse(t, first)
	if old.Code != http.StatusConflict || !strings.Contains(old.Body.String(), `"description":"Conflict: terminated by setWebhook request"`) {
		t.Fatalf("old getUpdates status=%d body=%s", old.Code, old.Body.String())
	}
	poll := performBotAPIRequest(t, h, bots.profile, "getUpdates", `{}`)
	if poll.Code != http.StatusConflict || !strings.Contains(poll.Body.String(),
		"Conflict: can't use getUpdates method while webhook is active; use deleteWebhook to delete the webhook first") {
		t.Fatalf("getUpdates with webhook status=%d body=%s", poll.Code, poll.Body.String())
	}
}

func selfSignedCertificatePEM(t *testing.T, commonName string) ([]byte, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), key
}

func TestSetWebhookAcceptsCertificateIPAddressAndClampsMaxConnections(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeBotAPIGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	certPEM, _ := selfSignedCertificatePEM(t, "bot.example.test")

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("url", "https://bot.example.test:8443/hook")
	_ = writer.WriteField("ip_address", "203.0.113.7")
	_ = writer.WriteField("max_connections", "1000")
	part, _ := writer.CreateFormFile("certificate", "public.pem")
	_, _ = part.Write(certPEM)
	_ = writer.Close()
	token := domain.FormatBotToken(1001, "secret")
	req := httptest.NewRequest(http.MethodPost, "/bot"+token+"/setWebhook", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(gateway.webhook.Certificate, certPEM) ||
		gateway.webhook.IPAddress != "203.0.113.7" || gateway.webhook.MaxConnections != 100 {
		t.Fatalf("setWebhook status=%d body=%s config=%+v", rec.Code, rec.Body.String(), gateway.webhook)
	}
	info := performBotAPIRequest(t, h, bots.profile, "getWebhookInfo", `{}`)
	if !strings.Contains(info.Body.String(), `"has_custom_certificate":true`) || !strings.Contains(info.Body.String(), `"ip_address":"203.0.113.7"`) {
		t.Fatalf("getWebhookInfo = %s", info.Body.String())
	}

	body.Reset()
	writer = multipart.NewWriter(&body)
	_ = writer.WriteField("url", "https://bot.example.test/hook")
	part, _ = writer.CreateFormFile("certificate", "public.pem")
	_, _ = part.Write([]byte("not a certificate"))
	_ = writer.Close()
	req = httptest.NewRequest(http.MethodPost, "/bot"+token+"/setWebhook", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Bad Request: bad webhook") {
		t.Fatalf("garbage certificate status=%d body=%s", rec.Code, rec.Body.String())
	}
}
