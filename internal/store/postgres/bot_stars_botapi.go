package postgres

import (
	"context"
	"strings"

	"telesrv/internal/domain"
)

// BotStarsLedger returns a bot's wallet entries oldest first, skipping offset
// entries (Bot API getStarTransactions), each with the charge id and payload
// of its invoice. A refund entry carries the charge id of the payment it
// reverses.
func (s *StarGiftLifecycleStore) BotStarsLedger(ctx context.Context, botUserID int64, offset, limit int) ([]domain.BotStarsLedgerEntry, error) {
	if botUserID <= 0 {
		return nil, domain.ErrStarGiftOwnerInvalid
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > domain.MaxStarsTransactionsLimit {
		limit = domain.MaxStarsTransactionsLimit
	}
	rows, err := s.db.Query(ctx, `
SELECT t.id, t.peer_id, t.amount, t.date, t.reason, COALESCE(t.invoice_key, ''), COALESCE(i.payload, c.payload, '')
FROM bot_stars_transactions t
LEFT JOIN bot_invoices i ON i.bot_user_id = t.bot_user_id
    AND i.charge_id <> '' AND i.charge_id = regexp_replace(COALESCE(t.invoice_key, ''), '-refund$', '')
LEFT JOIN stars_charges c ON c.payee_type = 'user' AND c.payee_id = t.bot_user_id -- wave3-money
    AND c.charge_id = regexp_replace(COALESCE(t.invoice_key, ''), '-refund$', '')
WHERE t.bot_user_id = $1
ORDER BY t.id ASC
OFFSET $2 LIMIT $3`, botUserID, offset, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.BotStarsLedgerEntry, 0, limit)
	for rows.Next() {
		var entry domain.BotStarsLedgerEntry
		if err := rows.Scan(&entry.ID, &entry.PeerUserID, &entry.Amount, &entry.Date, &entry.Reason, &entry.ChargeID, &entry.Payload); err != nil {
			return nil, err
		}
		entry.ChargeID = strings.TrimSuffix(entry.ChargeID, "-refund")
		out = append(out, entry)
	}
	return out, rows.Err()
}
