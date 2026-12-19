package rpc

import (
	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave3-money: invoice-link and subscription fields of the payment service
// messages.

func applyPaymentSentExtras(sent *tg.MessageActionPaymentSent, payment *domain.MessagePaymentAction) {
	if payment.InvoiceSlug != "" {
		sent.SetInvoiceSlug(payment.InvoiceSlug)
	}
	if payment.SubscriptionUntilDate > 0 {
		sent.SetSubscriptionUntilDate(payment.SubscriptionUntilDate)
	}
	sent.SetRecurringInit(payment.RecurringInit)
	sent.SetRecurringUsed(payment.RecurringUsed)
}

func applyPaymentSentMeExtras(sent *tg.MessageActionPaymentSentMe, payment *domain.MessagePaymentAction) {
	if payment.SubscriptionUntilDate > 0 {
		sent.SetSubscriptionUntilDate(payment.SubscriptionUntilDate)
	}
	sent.SetRecurringInit(payment.RecurringInit)
	sent.SetRecurringUsed(payment.RecurringUsed)
}
