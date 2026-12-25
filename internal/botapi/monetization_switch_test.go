package botapi

import (
	"net/http"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

// TELESRV_MONETIZATION_ENABLED=false refuses the Bot API money methods
// before they reach the gateway; other methods are unaffected.
func TestMonetizationDisabledRefusesMoneyMethods(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeBotAPIGateway{}
	h := &handler{bots: bots, gateway: gateway}
	WithMonetizationEnabled(false)(h)
	routes := h.routes()
	for _, method := range []string{"sendInvoice", "createInvoiceLink", "sendGift", "sendPaidMedia", "giftPremiumSubscription", "transferGift"} {
		rec := performBotAPIRequest(t, routes, bots.profile, method, `{"chat_id":2001}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "MONETIZATION_DISABLED") {
			t.Fatalf("%s: status %d body %s", method, rec.Code, rec.Body.String())
		}
	}
	rec := performBotAPIRequest(t, routes, bots.profile, "sendMessage", `{"chat_id":2001,"text":"hi"}`)
	if rec.Code != http.StatusOK || gateway.sendText != "hi" {
		t.Fatalf("sendMessage: status %d body %s", rec.Code, rec.Body.String())
	}

	// On by default: the same method reaches its handler.
	on := (&handler{bots: bots, gateway: gateway}).routes()
	rec = performBotAPIRequest(t, on, bots.profile, "sendGift", `{"chat_id":2001}`)
	if strings.Contains(rec.Body.String(), "MONETIZATION_DISABLED") {
		t.Fatalf("sendGift refused with monetization on: %s", rec.Body.String())
	}
}
