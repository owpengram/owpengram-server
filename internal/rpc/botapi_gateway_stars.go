package rpc

import (
	"context"
	"errors"

	"telesrv/internal/domain"
)

// Bot API wave 2 "profile": the bot's own Stars wallet (getMyStarBalance,
// getStarTransactions). Read-only: Stars move only through the existing
// invoice settlement and refundStarPayment paths.

// botStarsLedgerReader is the optional ledger read of app/stargifts.Service.
type botStarsLedgerReader interface {
	BotStarsLedger(ctx context.Context, botUserID int64, offset, limit int) ([]domain.BotStarsLedgerEntry, error)
}

// BotAPIGetMyStarBalance returns the bot's wallet balance (Bot API
// getMyStarBalance). A server without the wallet store reads zero, like a bot
// that was never paid.
func (r *Router) BotAPIGetMyStarBalance(ctx context.Context, botID int64) (int64, error) {
	if r == nil || botID <= 0 {
		return 0, errors.New("BOT_INVALID")
	}
	if _, ok := r.deps.Gifts.(botStarsWalletReader); !ok {
		return 0, nil
	}
	// wave3-money: what the bot can spend now; earnings still on hold
	// (TELESRV_STARS_EARNINGS_HOLD_DAYS) are not part of it.
	status, err := r.botStarsWalletSplit(ctx, botID)
	if err != nil {
		return 0, err
	}
	return status.Available, nil
}

// BotAPIGetStarTransactions returns the bot's wallet history oldest first
// (Bot API getStarTransactions: offset = entries to skip, limit 1..100) with
// the users the entries name.
func (r *Router) BotAPIGetStarTransactions(ctx context.Context, botID int64, offset, limit int) ([]domain.BotStarsLedgerEntry, []domain.User, error) {
	if r == nil || botID <= 0 {
		return nil, nil, errors.New("BOT_INVALID")
	}
	ledger, ok := r.deps.Gifts.(botStarsLedgerReader)
	if !ok {
		return nil, nil, nil
	}
	entries, err := ledger.BotStarsLedger(ctx, botID, offset, limit)
	if err != nil {
		return nil, nil, err
	}
	r.attachPaidMediaToLedger(ctx, entries) // wave3-paidmedia
	// wave3-affiliate: AffiliateInfo / affiliate_program partners.
	affiliates := r.attachStarRefToLedger(ctx, botID, entries)
	ids := make([]int64, 0, len(entries))
	seen := make(map[int64]struct{}, len(entries))
	for _, entry := range entries {
		if entry.PeerUserID <= 0 {
			continue
		}
		if _, dup := seen[entry.PeerUserID]; dup {
			continue
		}
		seen[entry.PeerUserID] = struct{}{}
		ids = append(ids, entry.PeerUserID)
	}
	for _, id := range affiliates { // wave3-affiliate
		if _, dup := seen[id]; !dup && id > 0 {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	var users []domain.User
	if len(ids) > 0 {
		users = r.domainUsersForIDs(ctx, botID, ids)
	}
	return entries, users, nil
}
