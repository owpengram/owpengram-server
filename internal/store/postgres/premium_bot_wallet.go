package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// Premium bought by a bot (Bot API giftPremiumSubscription) is paid from the
// bot's own Stars wallet (bot_stars_balances), where XTR invoice settlement
// credits it: the bot user identity has no personal stars_balances row, so the
// personal debit would always answer ErrStarsInsufficient. Ported from
// gramsrv f1d307c1.

// premiumBuyerIsBot reports whether the buyer is a bot account.
func premiumBuyerIsBot(ctx context.Context, tx pgx.Tx, buyerUserID int64) (bool, error) {
	var isBot bool
	err := tx.QueryRow(ctx, `SELECT is_bot FROM users WHERE id=$1`, buyerUserID).Scan(&isBot)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, domain.ErrStarsInsufficient
	}
	if err != nil {
		return false, fmt.Errorf("load premium buyer: %w", err)
	}
	return isBot, nil
}

// creditBotStarsWalletTx returns amount to a bot wallet inside tx and journals
// it. It is used for a Premium refund whose buyer was a bot: crediting the
// personal ledger instead would hand the bot Stars it can never spend.
func creditBotStarsWalletTx(ctx context.Context, tx pgx.Tx, botUserID, amount int64,
	reason domain.StarsTransactionReason, peer domain.Peer, date int) (int64, error) {
	if amount <= 0 {
		return 0, domain.ErrStarsInsufficient
	}
	balance, err := botStarsUpsertBalance(ctx, tx, botUserID, amount)
	if err != nil {
		return 0, err
	}
	peerType, peerID := "", int64(0)
	if validLifecyclePeer(peer) {
		peerType, peerID = string(peer.Type), peer.ID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bot_stars_transactions
(bot_user_id,actor_user_id,amount,reason,peer_type,peer_id,invoice_key,date)
VALUES($1,$2,$3,$4,$5,$6,NULL,$7)`,
		botUserID, botUserID, amount, string(reason), peerType, peerID, date); err != nil {
		return 0, err
	}
	return balance, nil
}

// premiumFormByIdempotency returns the form already issued under
// form.IdempotencyKey, so a Bot API retry with the same request_id reuses it
// (and PurchasePremium then replays the settled result) instead of tripping
// the unique key. A key reused for a different purchase is refused.
func (s *PremiumStore) premiumFormByIdempotency(ctx context.Context, form domain.PremiumPaymentForm) (domain.PremiumPaymentForm, bool, error) {
	key := strings.TrimSpace(form.IdempotencyKey)
	if key == "" {
		return domain.PremiumPaymentForm{}, false, nil
	}
	var formID int64
	err := s.db.QueryRow(ctx, `SELECT form_id FROM premium_payment_intents
WHERE buyer_user_id=$1 AND idempotency_key=$2`, form.BuyerUserID, key).Scan(&formID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.PremiumPaymentForm{}, false, nil
	}
	if err != nil {
		return domain.PremiumPaymentForm{}, false, fmt.Errorf("load premium form by idempotency key: %w", err)
	}
	stored, _, _, err := loadPremiumPaymentForm(ctx, s.db, form.BuyerUserID, formID, false)
	if err != nil {
		return domain.PremiumPaymentForm{}, false, err
	}
	if stored.Kind != form.Kind || stored.RecipientUserID != form.RecipientUserID ||
		stored.Months != form.Months || stored.DurationDays != form.DurationDays ||
		stored.AmountStars != form.AmountStars || stored.PlanVersion != form.PlanVersion ||
		stored.Message.Text != form.Message.Text ||
		len(stored.Message.Entities) != len(form.Message.Entities) {
		return domain.PremiumPaymentForm{}, false, domain.ErrPremiumFormInvalid
	}
	for i := range stored.Message.Entities {
		if stored.Message.Entities[i] != form.Message.Entities[i] {
			return domain.PremiumPaymentForm{}, false, domain.ErrPremiumFormInvalid
		}
	}
	stored.IdempotencyKey = key
	return stored, true, nil
}
