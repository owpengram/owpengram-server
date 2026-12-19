package botapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

// wave3-money handler tests.

type fakeStarsMoneyGateway struct {
	fakeBotAPIGateway
	link   domain.BotInvoiceLink
	edited string
	calls  int
	err    error
}

func (f *fakeStarsMoneyGateway) BotAPIEditUserStarSubscription(_ context.Context, _, userID int64, chargeID string, canceled bool) (bool, error) {
	f.calls++
	f.edited = fmt.Sprintf("%d/%s/%v", userID, chargeID, canceled)
	return f.err == nil, f.err
}

func (f *fakeStarsMoneyGateway) BotAPICreateInvoiceLink(_ context.Context, _ int64, link domain.BotInvoiceLink) (string, error) {
	f.calls++
	f.link = link
	if f.err != nil {
		return "", f.err
	}
	return "https://owpen.test/$abc", nil
}

func TestCreateInvoiceLinkHandler(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeStarsMoneyGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	refused := []struct{ body, want string }{
		{`{"title":"T","description":"D","payload":"p","currency":"USD","prices":[{"label":"x","amount":5}]}`, "CURRENCY_INVALID"},
		{`{"title":"T","description":"D","payload":"p","provider_token":"tok","currency":"XTR","prices":[{"label":"x","amount":5}]}`, "payment provider token"},
		{`{"title":"T","description":"D","payload":"p","currency":"XTR","prices":[{"label":"x","amount":5}],"max_tip_amount":3}`, "tips are not supported"},
		{`{"title":"T","description":"D","payload":"p","currency":"XTR","prices":[{"label":"x","amount":5},{"label":"y","amount":1}]}`, "INVOICE_AMOUNT_INVALID"},
		{`{"title":"T","description":"D","payload":"p","currency":"XTR"}`, "INVOICE_AMOUNT_INVALID"},
		{`{"title":"T","description":"D","payload":"p","currency":"XTR","prices":[{"label":"x","amount":5}],"subscription_period":"x"}`, "invalid subscription period"},
	}
	for _, tc := range refused {
		rec := performBotAPIRequest(t, h, bots.profile, "createInvoiceLink", tc.body)
		if rec.Code != http.StatusBadRequest || !bytes.Contains(rec.Body.Bytes(), []byte(tc.want)) {
			t.Fatalf("%s: status=%d body=%s", tc.want, rec.Code, rec.Body.String())
		}
	}
	if gateway.calls != 0 {
		t.Fatalf("gateway called for refused requests")
	}

	rec := performBotAPIRequest(t, h, bots.profile, "createInvoiceLink",
		`{"title":"Coffee","description":"Cup","payload":"cup","currency":"XTR","prices":[{"label":"Cup","amount":25}],"subscription_period":2592000,"photo_url":"https://img/x.jpg","photo_width":64,"photo_height":32,"need_name":true}`)
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"ok\":true,\"result\":\"https://owpen.test/$abc\"}\n" {
		t.Fatalf("create: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if l := gateway.link; l.Title != "Coffee" || l.Amount != 25 || l.SubscriptionPeriod != 2592000 || l.PhotoWidth != 64 || l.PhotoHeight != 32 || l.Payload != "cup" {
		t.Fatalf("link = %+v", l)
	}

	gateway.err = errors.New("TITLE_INVALID")
	rec = performBotAPIRequest(t, h, bots.profile, "createInvoiceLink", `{"title":"","currency":"XTR","prices":[{"label":"x","amount":5}]}`)
	if rec.Code != http.StatusBadRequest || !bytes.Contains(rec.Body.Bytes(), []byte("TITLE_INVALID")) {
		t.Fatalf("gateway error: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSuccessfulPaymentSubscriptionFields(t *testing.T) {
	media := &domain.MessageMedia{Kind: domain.MessageMediaKindService, ServiceAction: &domain.MessageServiceAction{
		Kind: domain.MessageServiceActionPayment, Payment: &domain.MessagePaymentAction{
			Currency: "XTR", TotalAmount: 10, Payload: "p", ChargeID: "stf-1", ProviderChargeID: "stf-1",
			RecurringInit: true, SubscriptionUntilDate: 1234,
		}}}
	out := apiSuccessfulPayment(media)
	if out["subscription_expiration_date"] != 1234 || out["is_recurring"] != true || out["is_first_recurring"] != true {
		t.Fatalf("first period = %+v", out)
	}
	media.ServiceAction.Payment.RecurringInit, media.ServiceAction.Payment.RecurringUsed = false, true
	out = apiSuccessfulPayment(media)
	if out["is_recurring"] != true || out["is_first_recurring"] != nil {
		t.Fatalf("renewal = %+v", out)
	}
	media.ServiceAction.Payment.RecurringUsed, media.ServiceAction.Payment.SubscriptionUntilDate = false, 0
	out = apiSuccessfulPayment(media)
	if _, ok := out["is_recurring"]; ok {
		t.Fatalf("one-off = %+v", out)
	}
}

func TestEditUserStarSubscriptionHandler(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeStarsMoneyGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "editUserStarSubscription", `{"user_id":5,"telegram_payment_charge_id":"stf-1","is_canceled":true}`)
	if rec.Code != http.StatusOK || gateway.edited != "5/stf-1/true" {
		t.Fatalf("edit: %d %s %q", rec.Code, rec.Body.String(), gateway.edited)
	}
	for _, body := range []string{`{"telegram_payment_charge_id":"x","is_canceled":true}`, `{"user_id":5,"is_canceled":true}`, `{"user_id":5,"telegram_payment_charge_id":"x"}`} {
		if rec := performBotAPIRequest(t, h, bots.profile, "editUserStarSubscription", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, rec.Code)
		}
	}
	gateway.err = errors.New("CHARGE_ID_INVALID")
	rec = performBotAPIRequest(t, h, bots.profile, "editUserStarSubscription", `{"user_id":5,"telegram_payment_charge_id":"nope","is_canceled":false}`)
	if rec.Code != http.StatusBadRequest || !bytes.Contains(rec.Body.Bytes(), []byte("CHARGE_ID_INVALID")) {
		t.Fatalf("unknown charge: %d %s", rec.Code, rec.Body.String())
	}
}
