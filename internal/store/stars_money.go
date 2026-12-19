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
	// DeleteUnpaidStarsPaymentForms removes forms older than before that were
	// never paid (paid ones stay: they make a resubmit replay).
	DeleteUnpaidStarsPaymentForms(ctx context.Context, before int) (int64, error)
	PayBotInvoiceLinkForm(ctx context.Context, formID, payerID int64, date int) (domain.SendPrivateTextResult, domain.StarsCharge, error)
	StarsChargeByChargeID(ctx context.Context, chargeID string) (domain.StarsCharge, bool, error)
	RefundBotStarsCharge(ctx context.Context, botID, payerID int64, chargeID string, date int) error
}

// StarsSubscriptions stores Stars subscriptions to bots and channels, paid
// channel invite prices and the renewal steps (wave3-money phase 2).
type StarsSubscriptions interface {
	StarsSubscriptionByID(ctx context.Context, id int64) (domain.StarsSubscription, bool, error)
	LiveStarsSubscription(ctx context.Context, userID int64, peer domain.Peer, linkID int64, inviteHash string) (domain.StarsSubscription, bool, error)
	ActiveChannelStarsSubscription(ctx context.Context, userID, channelID int64, now int) (domain.StarsSubscription, bool, error)
	ListStarsSubscriptions(ctx context.Context, userID, offsetID int64, limit int, onlyRenewing bool, now int) ([]domain.StarsSubscription, error)
	StarsSubscriptionsMissingBalance(ctx context.Context, userID int64, now int) (int64, error)
	SetStarsSubscriptionCanceledByUser(ctx context.Context, userID, subID int64, canceled bool, now int) (domain.StarsSubscription, error)
	SetStarsSubscriptionCanceledByBot(ctx context.Context, botID, userID int64, chargeID string, canceled bool, now int) (domain.StarsSubscription, error)
	SetChannelInvitePricing(ctx context.Context, pricing domain.ChannelInvitePricing, date int) error
	ChannelInvitePricing(ctx context.Context, hash string) (domain.ChannelInvitePricing, bool, error)
	PayChannelSubscriptionForm(ctx context.Context, formID, payerID int64, date int) (domain.StarsCharge, domain.StarsSubscription, bool, error)
	RefundChannelStarsCharge(ctx context.Context, chargeID string, date int) error
	DueStarsSubscriptions(ctx context.Context, now, limit int) ([]domain.StarsSubscription, error)
	RenewStarsSubscription(ctx context.Context, subID int64, now int) (domain.StarsRenewalResult, error)
	StarsSubscriptionTransactions(ctx context.Context, userID, subID int64, limit int) ([]domain.StarsTransaction, error)
}
