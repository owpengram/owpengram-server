package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// paidStarsAvailable is domain.StarsPaidAvailable over stars_transactions.
// Callers that decide a purchase run it inside the transaction that holds the
// buyer's stars_balances row lock.
func paidStarsAvailable(ctx context.Context, db rowQuerier, userID, merchantBotID int64) (int64, error) {
	paid := make([]string, 0, len(domain.StarsPaidReasons))
	for _, r := range domain.StarsPaidReasons {
		paid = append(paid, string(r))
	}
	var total int64
	err := db.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM stars_transactions
WHERE user_id=$1 AND (
  (reason = ANY($2::text[]) AND amount > 0)
  OR reason = $3
  OR (reason IN ($4,$5) AND peer_type='user' AND peer_id=$6))`,
		userID, paid, string(domain.StarsReasonPremium),
		string(domain.StarsReasonBotInvoice), string(domain.StarsReasonBotRefund), merchantBotID).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("paid stars budget: %w", err)
	}
	if total < 0 {
		total = 0
	}
	return total, nil
}

// PaidStarsAvailable reports the purchased Stars budget left for Premium and
// @PremiumBot usernames (display only; purchases re-check under lock).
func (s *StarsStore) PaidStarsAvailable(ctx context.Context, userID int64) (int64, error) {
	if userID <= 0 {
		return 0, nil
	}
	return paidStarsAvailable(ctx, s.db, userID, domain.PremiumBotUserID)
}

// checkPaidStars returns domain.ErrStarsPaidOnly when the budget is short.
func checkPaidStars(ctx context.Context, db rowQuerier, userID, merchantBotID, amount int64) error {
	avail, err := paidStarsAvailable(ctx, db, userID, merchantBotID)
	if err != nil {
		return err
	}
	if avail < amount {
		return domain.ErrStarsPaidOnly
	}
	return nil
}
