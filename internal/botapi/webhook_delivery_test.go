package botapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"sync"
	"testing"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

func preCheckoutEvent(updateID int64) domain.UpdateEvent {
	return domain.UpdateEvent{
		UserID: 1001, Type: domain.UpdateEventBotPreCheckoutQuery, BotAPIUpdateID: updateID,
		BotPreCheckout: &domain.BotPreCheckoutQuery{
			ID: 77, BotUserID: 1001, UserID: 2001, Currency: "XTR", TotalAmount: 5, Payload: "order-1",
		},
	}
}

func newTestDispatcher(gateway *recordingWebhookGateway, client *http.Client) *webhookDispatcher {
	return &webhookDispatcher{
		control: gateway, gateway: gateway, client: client, logger: zap.NewNop(),
		botSem: make(chan struct{}, 1), httpSem: make(chan struct{}, 8),
	}
}

// P0-6: the batch is confirmed by update_id, so a batch that ends with an
// update without pts (pre_checkout_query, ephemeral message) is acknowledged.
func TestWebhookConfirmsBatchByBotAPIUpdateID(t *testing.T) {
	var mu sync.Mutex
	var received []int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var update struct {
			UpdateID int64 `json:"update_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&update)
		mu.Lock()
		received = append(received, update.UpdateID)
		mu.Unlock()
	}))
	defer server.Close()

	events := webhookEvents(31, 32)
	events[0].BotAPIUpdateID, events[1].BotAPIUpdateID = 31, 32
	events = append(events, preCheckoutEvent(33))
	base := &fakeBotAPIGateway{
		updates:      events,
		webhook:      domain.BotAPIWebhook{BotUserID: 1001, URL: server.URL, MaxConnections: 3},
		webhookFound: true,
	}
	gateway := &recordingWebhookGateway{fakeBotAPIGateway: base}
	newTestDispatcher(gateway, server.Client()).deliver(context.Background(), base.webhook)
	mu.Lock()
	defer mu.Unlock()
	if len(received) != 3 || base.webhookConfirmed != 33 || gateway.failure != "" {
		t.Fatalf("received=%v confirmed=%d failure=%q", received, base.webhookConfirmed, gateway.failure)
	}
}

// P2-11: an update that cannot be projected is skipped like getUpdates does,
// instead of failing the delivery forever.
func TestWebhookSkipsUnprojectableUpdate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer server.Close()
	events := webhookEvents(41, 42, 43)
	events[1] = domain.UpdateEvent{UserID: 1001, Type: domain.UpdateEventBotPreCheckoutQuery, Pts: 42} // no query
	base := &fakeBotAPIGateway{
		updates:      events,
		webhook:      domain.BotAPIWebhook{BotUserID: 1001, URL: server.URL, MaxConnections: 3},
		webhookFound: true,
	}
	gateway := &recordingWebhookGateway{fakeBotAPIGateway: base}
	newTestDispatcher(gateway, server.Client()).deliver(context.Background(), base.webhook)
	if base.webhookConfirmed != 43 || gateway.failure != "" {
		t.Fatalf("confirmed=%d failure=%q", base.webhookConfirmed, gateway.failure)
	}
}

// P0-11: a method call in the webhook response body is executed.
func TestWebhookReplyMethodIsExecuted(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		wantText    string
	}{
		{"json", "application/json", `{"method":"sendMessage","chat_id":2001,"text":"json reply"}`, "json reply"},
		{"json without content type", "", `{"method":"SendMessage","chat_id":2001,"text":"bare reply"}`, "bare reply"},
		{"form", "application/x-www-form-urlencoded", "method=sendMessage&chat_id=2001&text=form+reply", "form reply"},
		{"get methods are refused", "application/json", `{"method":"getMe"}`, ""},
		{"setWebhook is refused", "application/json", `{"method":"setWebhook","url":"https://evil.example/"}`, ""},
		{"no method", "application/json", `{"ok":true}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.contentType != "" {
					w.Header().Set("Content-Type", tt.contentType)
				} else {
					w.Header()["Content-Type"] = nil
				}
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			base := &fakeBotAPIGateway{
				updates:      webhookEvents(51),
				webhook:      domain.BotAPIWebhook{BotUserID: 1001, URL: server.URL, MaxConnections: 1},
				webhookFound: true,
			}
			gateway := &recordingWebhookGateway{fakeBotAPIGateway: base}
			bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
			d := newTestDispatcher(gateway, server.Client())
			d.replies = &handler{bots: bots, gateway: gateway}
			d.deliver(context.Background(), base.webhook)
			if base.webhookConfirmed != 51 {
				t.Fatalf("update not confirmed: %d", base.webhookConfirmed)
			}
			if tt.wantText == "" {
				if base.sendCalled || base.webhookFound != true || base.webhook.URL != server.URL {
					t.Fatalf("refused reply ran: send=%v webhook=%+v", base.sendCalled, base.webhook)
				}
				return
			}
			if !base.sendCalled || base.sendChatID != 2001 || base.sendText != tt.wantText || base.sendBotID != 1001 {
				t.Fatalf("reply send=%v chat=%d text=%q bot=%d", base.sendCalled, base.sendChatID, base.sendText, base.sendBotID)
			}
		})
	}
}

func deliverOnce(t *testing.T, config domain.BotAPIWebhook, allowPrivate bool) error {
	t.Helper()
	d := &webhookDispatcher{client: newWebhookHTTPClient(), allowPrivate: allowPrivate}
	return d.post(context.Background(), config, []byte(`{"update_id":1}`))
}

// P1-11: setWebhook's certificate is trusted for that webhook and ip_address
// is dialled instead of the URL host.
func TestWebhookCustomCertificateAndIPAddress(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer server.Close()
	u, _ := neturl.Parse(server.URL)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	// httptest's certificate is valid for example.com; the URL names that host
	// and ip_address points it at the test server.
	config := domain.BotAPIWebhook{
		BotUserID: 1001, URL: "https://example.com:" + u.Port() + "/hook",
		Certificate: certPEM, IPAddress: "127.0.0.1",
	}
	if err := deliverOnce(t, config, true); err != nil {
		t.Fatalf("custom certificate delivery: %v", err)
	}
	withoutCert := config
	withoutCert.Certificate = nil
	if err := deliverOnce(t, withoutCert, true); err == nil {
		t.Fatal("self-signed webhook accepted without the uploaded certificate")
	}
	wrongHost := config
	wrongHost.URL = "https://other.example:" + u.Port() + "/hook"
	if err := deliverOnce(t, wrongHost, true); err == nil {
		t.Fatal("certificate accepted for a host it does not name")
	}
	// ip_address must not bypass the public-address check.
	if err := deliverOnce(t, config, false); err == nil {
		t.Fatal("ip_address reached a loopback webhook without the private-network opt-in")
	}
}

func TestWebhookCustomCertificateWithLegacyCommonName(t *testing.T) {
	certPEM, key := selfSignedCertificatePEM(t, "bot.example.test")
	block, _ := pem.Decode(certPEM)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{block.Bytes}, PrivateKey: key}}}
	server.StartTLS()
	defer server.Close()
	u, _ := neturl.Parse(server.URL)
	config := domain.BotAPIWebhook{
		BotUserID: 1001, URL: "https://bot.example.test:" + u.Port() + "/hook",
		Certificate: certPEM, IPAddress: "127.0.0.1",
	}
	if err := deliverOnce(t, config, true); err != nil {
		t.Fatalf("CN-only self-signed certificate: %v", err)
	}
}
