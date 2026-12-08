package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// A Premium bot invoice projects to messageMediaInvoice in Stars.
func TestPremiumInvoiceMediaProjection(t *testing.T) {
	inv := &domain.PremiumInvoice{Kind: domain.PremiumPurchaseSelf, Months: 1, DurationDays: 30, AmountStars: 500,
		PlanVersion: 1, Title: "Premium", Description: "30 days", StartParam: "buy_1"}
	got, ok := tgMessageMedia(&domain.MessageMedia{Kind: domain.MessageMediaKindInvoice, PremiumInvoice: inv}).(*tg.MessageMediaInvoice)
	if !ok || got.Currency != domain.PremiumCurrencyStars || got.TotalAmount != 500 || got.StartParam != "buy_1" {
		t.Fatalf("projection = %#v", got)
	}
}
