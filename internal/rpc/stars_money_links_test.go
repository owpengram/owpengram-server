package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

func TestPaymentSentProjectionCarriesLinkAndSubscription(t *testing.T) {
	payment := &domain.MessagePaymentAction{Currency: "XTR", TotalAmount: 5, ChargeID: "stf-9", InvoiceSlug: "abc",
		RecurringInit: true, SubscriptionUntilDate: 4242}
	sent := &tg.MessageActionPaymentSent{Currency: "XTR", TotalAmount: 5}
	applyPaymentSentExtras(sent, payment)
	if slug, ok := sent.GetInvoiceSlug(); !ok || slug != "abc" || !sent.RecurringInit || sent.SubscriptionUntilDate != 4242 {
		t.Fatalf("payer copy = %+v", sent)
	}
	me := &tg.MessageActionPaymentSentMe{Currency: "XTR", TotalAmount: 5}
	applyPaymentSentMeExtras(me, payment)
	if !me.RecurringInit || me.SubscriptionUntilDate != 4242 {
		t.Fatalf("bot copy = %+v", me)
	}
	if slug, err := newStarsSlug(); err != nil || len(slug) < 16 {
		t.Fatalf("slug = %q %v", slug, err)
	}
}
