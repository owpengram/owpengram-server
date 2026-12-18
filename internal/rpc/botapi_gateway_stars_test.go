package rpc

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

type botLedgerGifts struct {
	botWalletGifts
	entries []domain.BotStarsLedgerEntry
	offset  int
	limit   int
}

func (g *botLedgerGifts) BotStarsLedger(_ context.Context, _ int64, offset, limit int) ([]domain.BotStarsLedgerEntry, error) {
	g.offset, g.limit = offset, limit
	return g.entries, nil
}

// wave2-profile: getMyStarBalance / getStarTransactions read the bot's own
// wallet and resolve the payers named in the history.
func TestBotAPIStarBalanceAndTransactions(t *testing.T) {
	r, ownerID, botID := botWalletFixture(t, 250, 300)
	ctx := context.Background()
	balance, err := r.BotAPIGetMyStarBalance(ctx, botID)
	if err != nil || balance != 250 {
		t.Fatalf("balance = %d err=%v", balance, err)
	}
	wallet := r.deps.Gifts.(*botWalletGifts)
	ledger := &botLedgerGifts{botWalletGifts: *wallet, entries: []domain.BotStarsLedgerEntry{
		{ID: 1, PeerUserID: ownerID, Amount: 300, Date: 100, Reason: domain.StarsReasonBotInvoice, ChargeID: "botinv-1", Payload: "p"},
		{ID: 2, PeerUserID: ownerID, Amount: -50, Date: 200, Reason: domain.StarsReasonBotRefund, ChargeID: "botinv-1", Payload: "p"},
	}}
	r.deps.Gifts = ledger
	entries, users, err := r.BotAPIGetStarTransactions(ctx, botID, 5, 10)
	if err != nil || len(entries) != 2 || ledger.offset != 5 || ledger.limit != 10 {
		t.Fatalf("entries=%+v err=%v offset=%d limit=%d", entries, err, ledger.offset, ledger.limit)
	}
	if len(users) != 1 || users[0].ID != ownerID {
		t.Fatalf("users = %+v", users)
	}
	// Without the wallet store a bot reads an empty history and zero balance.
	r.deps.Gifts = nil
	if balance, err := r.BotAPIGetMyStarBalance(ctx, botID); err != nil || balance != 0 {
		t.Fatalf("no store balance = %d err=%v", balance, err)
	}
	if entries, _, err := r.BotAPIGetStarTransactions(ctx, botID, 0, 100); err != nil || len(entries) != 0 {
		t.Fatalf("no store entries = %+v err=%v", entries, err)
	}
}
