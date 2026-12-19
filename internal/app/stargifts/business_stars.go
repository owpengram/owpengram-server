package stargifts

import (
	"context"

	"telesrv/internal/domain"
)

// wave4-business: transferBusinessAccountStars on the wave-3 ledger.

type businessStarsTransferer interface {
	TransferBusinessStars(ctx context.Context, req domain.BusinessStarsTransfer) (domain.BusinessStarsTransferResult, error)
}

// BusinessStarsTransferAvailable reports whether the ledger can move Stars
// from a business account to its bot atomically.
func (s *Service) BusinessStarsTransferAvailable() bool {
	if s == nil || s.lifecycle == nil {
		return false
	}
	_, ok := s.lifecycle.(businessStarsTransferer)
	return ok
}

// TransferBusinessStars moves Stars from a business account to its bot.
func (s *Service) TransferBusinessStars(ctx context.Context, req domain.BusinessStarsTransfer) (domain.BusinessStarsTransferResult, error) {
	if s == nil || s.lifecycle == nil {
		return domain.BusinessStarsTransferResult{}, domain.ErrStarsInvalidAmount
	}
	ledger, ok := s.lifecycle.(businessStarsTransferer)
	if !ok {
		return domain.BusinessStarsTransferResult{}, domain.ErrStarsInvalidAmount
	}
	return ledger.TransferBusinessStars(ctx, req)
}
