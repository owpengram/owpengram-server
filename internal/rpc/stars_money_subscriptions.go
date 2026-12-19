package rpc

import (
	"context"

	"telesrv/internal/domain"
)

// checkNoActiveLinkSubscription refuses a second live subscription on the same
// link. Stars subscriptions arrive in phase 2.
func (r *Router) checkNoActiveLinkSubscription(ctx context.Context, userID int64, link domain.BotInvoiceLink) error {
	return nil
}
