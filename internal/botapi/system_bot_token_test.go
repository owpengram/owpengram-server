package botapi

import (
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

// Built-in bots get a token secret only to sign their Mini App launch data
// (internal/miniapps); it must never open the Bot API.
func TestSystemBotTokenIsNotABotAPILogin(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: domain.BotFatherUserID, TokenSecret: "builtin-webapp-secret"}}
	gateway := &fakeBotAPIGateway{self: domain.User{ID: domain.BotFatherUserID, FirstName: "BotFather", Username: "BotFather", Bot: true}}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "getMe", `{}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("getMe with @BotFather's secret: status %d body %s", rec.Code, rec.Body.String())
	}
}
