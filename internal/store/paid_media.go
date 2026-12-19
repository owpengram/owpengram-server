package store

import (
	"context"

	"telesrv/internal/domain"
)

// PaidMedia stores paid media purchases (wave3-paidmedia). A purchase is a
// Stars charge with reason paid_media plus the bought media; it counts while
// its charge is not refunded.
type PaidMedia interface {
	// PaidMediaPurchasedIDs reports which of mediaIDs userID owns.
	PaidMediaPurchasedIDs(ctx context.Context, userID int64, mediaIDs []int64) (map[int64]bool, error)
	// PayPaidMedia settles a purchase: the buyer is debited (purchased-only
	// when the policy says so), the seller credited as pending, the charge
	// and the purchase recorded, all in one transaction keyed by ChargeID.
	// A replay of the same charge id answers replayed=true without moving
	// Stars; buying media the user already owns fails with
	// domain.ErrPaidMediaAlreadyPurchased.
	PayPaidMedia(ctx context.Context, purchase domain.PaidMediaPurchase) (charge domain.StarsCharge, replayed bool, err error)
	// PaidMediaByCharges returns the media sold under each charge id.
	PaidMediaByCharges(ctx context.Context, chargeIDs []string) (map[string]domain.MessagePaidMedia, error)
}
