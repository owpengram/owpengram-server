package bots

import (
	"testing"

	"telesrv/internal/domain"
)

// The Premium page's Subscribe button opens @premiumbot; every invoice it posts
// must be a valid Premium invoice with a valid Buy button.
func TestPremiumBotInvoiceIsPayable(t *testing.T) {
	plan := domain.PremiumPlan{Months: 3, DurationDays: 90, AmountStars: 1200, Enabled: true, Label: "3 months", Version: 2}
	reply := premiumBotInvoice(plan)
	if reply.Media == nil || reply.Media.Kind != domain.MessageMediaKindInvoice || reply.Media.ProductInvoice != nil {
		t.Fatalf("media = %+v", reply.Media)
	}
	inv := reply.Media.PremiumInvoice
	if inv == nil || !inv.Valid() || inv.Kind != domain.PremiumPurchaseSelf || inv.Months != 3 || inv.AmountStars != 1200 || inv.StartParam != "buy_3" {
		t.Fatalf("invoice = %+v", inv)
	}
	if err := domain.ValidateReplyMarkup(reply.ReplyMarkup); err != nil {
		t.Fatalf("markup: %v", err)
	}
	if got := premiumBotCommandArgument("/buy@premiumbot  12 "); got != "12" {
		t.Fatalf("argument = %q", got)
	}
}
