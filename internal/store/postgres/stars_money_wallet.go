package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// wave3-money phase 0: the money base shared by bot and channel wallets.
//
// The policy is process-wide configuration (TELESRV_STARS_PAID_ONLY_BOT_PAYMENTS,
// TELESRV_STARS_EARNINGS_HOLD_DAYS). It is read by several stores (messages,
// premium, star gifts, channels) that are built in different places, so it is
// set once at startup instead of threaded through every constructor. The zero
// value (no hold, purchased-only off) is the historical behaviour.

var starsMoneyPolicyValue atomic.Pointer[domain.StarsMoneyPolicy]

// SetStarsMoneyPolicy installs the money-base policy. Call it once at startup,
// before serving requests.
func SetStarsMoneyPolicy(p domain.StarsMoneyPolicy) {
	starsMoneyPolicyValue.Store(&p)
}

func currentStarsMoneyPolicy() domain.StarsMoneyPolicy {
	if p := starsMoneyPolicyValue.Load(); p != nil {
		return *p
	}
	return domain.StarsMoneyPolicy{}
}

// earningHoldUntil is the hold_until of a wallet credit: earnings from users
// are held, anything else (a refund coming back to a bot, a gift conversion)
// is available at once.
func earningHoldUntil(reason domain.StarsTransactionReason, date int) int {
	switch reason {
	case domain.StarsReasonBotInvoice, domain.StarsReasonBotSubscription,
		domain.StarsReasonChannelSubscription, domain.StarsReasonReaction,
		domain.StarsReasonPaidMedia,
		domain.StarsReasonStarRefCommission, // wave3-affiliate
		domain.StarsReasonBusinessTransfer,  // wave4-business
		domain.StarsReasonSuggestedPost:     // suggested-money: the channel's payout
		return currentStarsMoneyPolicy().HoldUntil(date)
	}
	return 0
}

// BotStarsWalletStatus reads a bot wallet split into available and pending.
func (s *StarGiftLifecycleStore) BotStarsWalletStatus(ctx context.Context, botUserID int64, now int) (domain.StarsWalletStatus, error) {
	if botUserID <= 0 {
		return domain.StarsWalletStatus{}, domain.ErrStarGiftOwnerInvalid
	}
	return starsWalletStatus(ctx, s.db, "bot_stars_balances", "bot_stars_transactions", "bot_user_id", botUserID, now)
}

// ChannelStarsWalletStatus reads a channel wallet split into available and
// pending.
func (s *StarGiftLifecycleStore) ChannelStarsWalletStatus(ctx context.Context, channelID int64, now int) (domain.StarsWalletStatus, error) {
	if channelID <= 0 {
		return domain.StarsWalletStatus{}, domain.ErrStarGiftOwnerInvalid
	}
	return starsWalletStatus(ctx, s.db, "channel_stars_balances", "channel_stars_transactions", "channel_id", channelID, now)
}

// starsWalletStatus: table and column names are package constants only.
func starsWalletStatus(ctx context.Context, db rowQuerier, balances, txns, ownerColumn string, ownerID int64, now int) (domain.StarsWalletStatus, error) {
	var balance, held, revenue int64
	var next int
	err := db.QueryRow(ctx, `SELECT
  COALESCE((SELECT balance FROM `+balances+` WHERE `+ownerColumn+`=$1),0),
  COALESCE((SELECT sum(amount) FROM `+txns+` WHERE `+ownerColumn+`=$1 AND amount>0 AND hold_until>$2),0)::bigint,
  COALESCE((SELECT sum(amount) FROM `+txns+` WHERE `+ownerColumn+`=$1 AND amount>0),0)::bigint,
  COALESCE((SELECT min(hold_until) FROM `+txns+` WHERE `+ownerColumn+`=$1 AND amount>0 AND hold_until>$2),0)`,
		ownerID, now).Scan(&balance, &held, &revenue, &next)
	if err != nil {
		return domain.StarsWalletStatus{}, fmt.Errorf("stars wallet status: %w", err)
	}
	available, pending := domain.SplitStarsWallet(balance, held)
	if pending == 0 {
		next = 0
	}
	return domain.StarsWalletStatus{Balance: balance, Available: available, Pending: pending, OverallRevenue: revenue, NextReleaseAt: next}, nil
}

// lockedBotStarsAvailable locks the bot wallet row and returns its balance and
// the spendable part. A wallet that was never credited is empty.
func lockedBotStarsAvailable(ctx context.Context, tx pgx.Tx, botUserID int64, now int) (balance, available int64, err error) {
	if err = tx.QueryRow(ctx, `SELECT balance FROM bot_stars_balances WHERE bot_user_id=$1 FOR UPDATE`, botUserID).Scan(&balance); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	var held int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(amount),0)::bigint FROM bot_stars_transactions
WHERE bot_user_id=$1 AND amount>0 AND hold_until>$2`, botUserID, now).Scan(&held); err != nil {
		return 0, 0, err
	}
	available, _ = domain.SplitStarsWallet(balance, held)
	return balance, available, nil
}

// releaseBotStarsHold ends the hold of a refunded payment: its Stars left the
// wallet, so they must stop counting as pending.
func releaseBotStarsHold(ctx context.Context, tx pgx.Tx, botUserID int64, paymentKey string) error {
	if paymentKey == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE bot_stars_transactions SET hold_until=0
WHERE bot_user_id=$1 AND invoice_key=$2 AND amount>0 AND hold_until>0`, botUserID, paymentKey)
	return err
}

// releaseChannelStarsHold is releaseBotStarsHold for a channel wallet.
func releaseChannelStarsHold(ctx context.Context, tx pgx.Tx, channelID int64, paymentKey string) error {
	if paymentKey == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE channel_stars_transactions SET hold_until=0
WHERE channel_id=$1 AND idempotency_key=$2 AND amount>0 AND hold_until>0`, channelID, paymentKey)
	return err
}

// creditChannelStarsWalletTx credits a channel wallet inside tx with one
// keyed journal row. A replayed key is answered from the stored row and
// credits nothing (credited=false).
//
// Extension point (phase 3 paid media, phase 7 affiliate): a paid-media
// purchase credits the channel through this with reason paid_media; an
// affiliate split calls it (or applyBotStarsWalletTx for a bot) twice with
// two keys derived from one charge, e.g. "<charge>" and "<charge>-aff".
func creditChannelStarsWalletTx(ctx context.Context, tx pgx.Tx, channelID, actorUserID, amount int64,
	reason domain.StarsTransactionReason, key string, date int) (balance int64, credited bool, err error) {
	if channelID <= 0 || actorUserID <= 0 || amount <= 0 || key == "" || date <= 0 {
		return 0, false, domain.ErrStarsInvalidAmount
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM channel_stars_transactions WHERE idempotency_key=$1)`, key).Scan(&exists); err != nil {
		return 0, false, err
	}
	if exists {
		err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance FROM channel_stars_balances WHERE channel_id=$1),0)`, channelID).Scan(&balance)
		return balance, false, err
	}
	if err := tx.QueryRow(ctx, `INSERT INTO channel_stars_balances(channel_id,balance) VALUES($1,$2)
ON CONFLICT(channel_id) DO UPDATE SET balance=channel_stars_balances.balance+EXCLUDED.balance,updated_at=now()
RETURNING balance`, channelID, amount).Scan(&balance); err != nil {
		return 0, false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO channel_stars_transactions
(channel_id,actor_user_id,amount,reason,peer_type,peer_id,date,hold_until,idempotency_key)
VALUES($1,$2,$3,$4,'user',$2,$5,$6,$7)`, channelID, actorUserID, amount, string(reason), date,
		earningHoldUntil(reason, date), key); err != nil {
		return 0, false, err
	}
	return balance, true, nil
}

// debitChannelStarsWalletTx takes amount back from a channel wallet (a
// refund: either part may cover it) with one keyed journal row, and releases
// the hold of the payment it reverses.
func debitChannelStarsWalletTx(ctx context.Context, tx pgx.Tx, channelID, actorUserID, amount int64,
	reason domain.StarsTransactionReason, key, reversesKey string, date int) (int64, error) {
	var balance int64
	if err := tx.QueryRow(ctx, `SELECT balance FROM channel_stars_balances WHERE channel_id=$1 FOR UPDATE`, channelID).Scan(&balance); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrStarsInsufficient
		}
		return 0, err
	}
	if balance < amount {
		return 0, domain.ErrStarsInsufficient
	}
	balance -= amount
	if _, err := tx.Exec(ctx, `UPDATE channel_stars_balances SET balance=$2,updated_at=now() WHERE channel_id=$1`, channelID, balance); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO channel_stars_transactions
(channel_id,actor_user_id,amount,reason,peer_type,peer_id,date,hold_until,idempotency_key)
VALUES($1,$2,$3,$4,'user',$2,$5,0,$6)`, channelID, actorUserID, -amount, string(reason), date, key); err != nil {
		return 0, err
	}
	return balance, releaseChannelStarsHold(ctx, tx, channelID, reversesKey)
}

// debitUserStarsKeyedTx debits a user's personal balance for a payment to a
// bot or a channel, with the purchased-only check when the policy asks for it.
// The balance row is locked first, so two concurrent payments cannot both
// spend the same purchased Stars.
func debitUserStarsKeyedTx(ctx context.Context, tx pgx.Tx, userID, amount int64, reason domain.StarsTransactionReason,
	peer domain.Peer, date int, title, key string) (int64, error) {
	if userID <= 0 || amount <= 0 || key == "" {
		return 0, domain.ErrStarsInvalidAmount
	}
	var balance int64
	err := tx.QueryRow(ctx, `SELECT balance FROM stars_balances WHERE user_id=$1 FOR UPDATE`, userID).Scan(&balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrStarsInsufficient
	}
	if err != nil {
		return 0, fmt.Errorf("lock payer stars balance: %w", err)
	}
	if currentStarsMoneyPolicy().PaidOnlyBotPayments {
		if err := checkPaidStars(ctx, tx, userID, 0, amount); err != nil {
			return 0, err
		}
	}
	if balance < amount {
		return 0, domain.ErrStarsInsufficient
	}
	if err := tx.QueryRow(ctx, `UPDATE stars_balances SET balance=balance-$2,updated_at=now() WHERE user_id=$1 RETURNING balance`,
		userID, amount).Scan(&balance); err != nil {
		return 0, fmt.Errorf("debit payer stars: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO stars_transactions (user_id, peer_type, peer_id, amount, reason, title, description, date, idempotency_key)
VALUES ($1,$2,$3,$4,$5,$6,'',$7,$8)`, userID, string(peer.Type), peer.ID, -amount, string(reason), title, date, key); err != nil {
		return 0, fmt.Errorf("insert payer stars transaction: %w", err)
	}
	return balance, nil
}

// creditUserStarsKeyedTx returns Stars to a user (a refund) with one keyed
// journal row.
func creditUserStarsKeyedTx(ctx context.Context, tx pgx.Tx, userID, amount int64, reason domain.StarsTransactionReason,
	peer domain.Peer, date int, title, key string) (int64, error) {
	if userID <= 0 || amount <= 0 || key == "" {
		return 0, domain.ErrStarsInvalidAmount
	}
	var balance int64
	if err := tx.QueryRow(ctx, `
INSERT INTO stars_balances (user_id, balance, updated_at) VALUES ($1, $2, now())
ON CONFLICT (user_id) DO UPDATE SET balance = stars_balances.balance + EXCLUDED.balance, updated_at = now()
RETURNING balance`, userID, amount).Scan(&balance); err != nil {
		return 0, fmt.Errorf("credit stars refund: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO stars_transactions (user_id, peer_type, peer_id, amount, reason, title, description, date, idempotency_key)
VALUES ($1,$2,$3,$4,$5,$6,'',$7,$8)`, userID, string(peer.Type), peer.ID, amount, string(reason), title, date, key); err != nil {
		return 0, fmt.Errorf("insert refund stars transaction: %w", err)
	}
	return balance, nil
}

// ChannelStarsRevenueSeries is BotStarsRevenueSeries for a channel wallet.
func (s *StarGiftLifecycleStore) ChannelStarsRevenueSeries(ctx context.Context, channelID int64, fromUnix, toUnix int) ([]domain.BotStarsRevenuePoint, error) {
	if channelID <= 0 {
		return nil, domain.ErrStarGiftOwnerInvalid
	}
	if fromUnix <= 0 || toUnix < fromUnix {
		return nil, domain.ErrStarGiftLifecycleInvalid
	}
	rows, err := s.db.Query(ctx, `SELECT (date/86400)*86400 AS day_start,
		COALESCE(sum(amount) FILTER (WHERE amount>0),0) AS earned,
		COALESCE(-sum(amount) FILTER (WHERE amount<0),0) AS spent
FROM channel_stars_transactions
WHERE channel_id=$1 AND date>=$2 AND date<=$3
GROUP BY day_start ORDER BY day_start`, channelID, fromUnix, toUnix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := make([]domain.BotStarsRevenuePoint, 0, 32)
	for rows.Next() {
		var point domain.BotStarsRevenuePoint
		if err := rows.Scan(&point.DayStart, &point.Amount, &point.Spent); err != nil {
			return nil, err
		}
		if point.Valid() {
			points = append(points, point)
		}
	}
	return points, rows.Err()
}
