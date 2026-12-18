package stargifts

import (
	"context"

	"telesrv/internal/domain"
)

// botStarsLedgerStore is the optional ledger read of the lifecycle store.
type botStarsLedgerStore interface {
	BotStarsLedger(ctx context.Context, botUserID int64, offset, limit int) ([]domain.BotStarsLedgerEntry, error)
}

// BotStarsLedger returns the bot wallet history for the Bot API
// getStarTransactions, oldest first. Without the store it is empty.
func (s *Service) BotStarsLedger(ctx context.Context, botUserID int64, offset, limit int) ([]domain.BotStarsLedgerEntry, error) {
	if s == nil || s.lifecycle == nil {
		return nil, nil
	}
	ledger, ok := s.lifecycle.(botStarsLedgerStore)
	if !ok {
		return nil, nil
	}
	return ledger.BotStarsLedger(ctx, botUserID, offset, limit)
}
