package store

import (
	"context"

	"telesrv/internal/domain"
)

// StarsInvoiceLinks stores Bot API invoice links (createInvoiceLink), the
// payment forms issued on them and the charges they settle (wave3-money).
// Settling commits the form, both ledgers, the payment service message and the
// bot's update together.
type StarsInvoiceLinks interface {
	CreateBotInvoiceLink(ctx context.Context, link domain.BotInvoiceLink) (domain.BotInvoiceLink, error)
	BotInvoiceLinkBySlug(ctx context.Context, slug string) (domain.BotInvoiceLink, bool, error)
	CreateStarsPaymentForm(ctx context.Context, form domain.StarsPaymentForm) error
	StarsPaymentForm(ctx context.Context, formID int64) (domain.StarsPaymentForm, bool, error)
	PayBotInvoiceLinkForm(ctx context.Context, formID, payerID int64, date int) (domain.SendPrivateTextResult, domain.StarsCharge, error)
	StarsChargeByChargeID(ctx context.Context, chargeID string) (domain.StarsCharge, bool, error)
	RefundBotStarsCharge(ctx context.Context, botID, payerID int64, chargeID string, date int) error
}
