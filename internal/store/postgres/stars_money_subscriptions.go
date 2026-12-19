package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// startLinkSubscriptionTx starts the subscription a subscription invoice link
// payment buys. Stars subscriptions arrive in phase 2.
func startLinkSubscriptionTx(ctx context.Context, tx pgx.Tx, link domain.BotInvoiceLink, charge domain.StarsCharge) (int64, error) {
	return 0, domain.ErrBotInvoiceInvalid
}
