package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// suggested-money: the Stars side of paid suggested posts, on the wave-3
// money base (keyed ledger rows, purchased-only switch, earnings hold). The
// rules are in domain/suggested_post_money.go.
//
// The escrow itself is not a wallet: the payer's debit row is the
// reservation, suggested_post_approvals.escrow_stars records it, and exactly
// one of two keyed rows closes it: the payer's refund or the channel's
// payout. Every step runs in the transaction that holds the approval row
// lock and moves the approval to its next state, so a retried or concurrent
// worker finds the state already moved; the unique idempotency keys are the
// last line of defence.

// reserveSuggestedPostEscrowTx debits the price from the payer at approval.
// enough=false means the approval must fail with balance_too_low; nothing
// moved then. A TON price is never covered: this server has no TON economy.
func reserveSuggestedPostEscrowTx(ctx context.Context, tx pgx.Tx, monoforumID int64, messageID int, payerID, parentID int64,
	price *domain.SuggestedPostPrice, date int) (escrow int64, balance *int64, enough bool, err error) {
	if price == nil {
		return 0, nil, true, nil
	}
	switch price.Kind {
	case domain.SuggestedPostPriceStars:
		if price.Nanos != 0 || price.Amount <= 0 {
			return 0, nil, false, domain.ErrSuggestedPostInvalid
		}
		left, err := debitUserStarsKeyedTx(ctx, tx, payerID, price.Amount, domain.StarsReasonSuggestedPost,
			domain.Peer{Type: domain.PeerTypeChannel, ID: parentID}, date, domain.SuggestedPostStarsTitle,
			domain.SuggestedPostLedgerKey(monoforumID, messageID, "escrow"))
		if errors.Is(err, domain.ErrStarsInsufficient) || errors.Is(err, domain.ErrStarsPaidOnly) {
			return 0, nil, false, nil
		}
		if err != nil {
			return 0, nil, false, fmt.Errorf("reserve suggested post escrow: %w", err)
		}
		return price.Amount, &left, true, nil
	case domain.SuggestedPostPriceTON:
		return 0, nil, false, nil
	default:
		return 0, nil, false, domain.ErrSuggestedPostInvalid
	}
}

// refundSuggestedPostEscrowTx returns the exact escrow to the payer. It
// returns the payer's new balance, or nil when nothing was reserved (a row
// approved before escrow existed) or the refund row already exists.
func refundSuggestedPostEscrowTx(ctx context.Context, tx pgx.Tx, row persistedSuggestedPostApproval, date int) (*int64, error) {
	if row.escrowStars <= 0 {
		return nil, nil
	}
	key := domain.SuggestedPostLedgerKey(row.monoforumID, row.messageID, "refund")
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stars_transactions WHERE idempotency_key=$1)`, key).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, nil
	}
	balance, err := creditUserStarsKeyedTx(ctx, tx, row.payerID, row.escrowStars, domain.StarsReasonSuggestedPost,
		domain.Peer{Type: domain.PeerTypeChannel, ID: row.parentID}, date, domain.SuggestedPostStarsRefundTitle, key)
	if err != nil {
		return nil, fmt.Errorf("refund suggested post escrow: %w", err)
	}
	return &balance, nil
}

// payoutSuggestedPostEscrowTx credits the channel its share of the escrow.
// The rest is the commission and leaves circulation, as on Telegram. The
// credit is an earning: it is pending for TELESRV_STARS_EARNINGS_HOLD_DAYS.
func payoutSuggestedPostEscrowTx(ctx context.Context, tx pgx.Tx, row persistedSuggestedPostApproval, date int) (int64, error) {
	share := domain.SuggestedPostChannelShare(row.escrowStars)
	if share <= 0 {
		return 0, nil
	}
	if _, _, err := creditChannelStarsWalletTx(ctx, tx, row.parentID, row.payerID, share, domain.StarsReasonSuggestedPost,
		domain.SuggestedPostLedgerKey(row.monoforumID, row.messageID, "payout"), date); err != nil {
		return 0, fmt.Errorf("pay out suggested post: %w", err)
	}
	return share, nil
}

// suggestedPostDeletedByTx reports whether the payer deleted the suggestion
// themselves, from the delete event its tombstone points at. A pruned event
// or a deletion by anyone else (an admin, moderation) reads as false.
func suggestedPostDeletedByTx(ctx context.Context, tx pgx.Tx, monoforumID int64, original domain.ChannelMessage, payerID int64) (bool, error) {
	if !original.Deleted {
		return false, nil
	}
	var deleter int64
	err := tx.QueryRow(ctx, `SELECT e.sender_user_id
FROM channel_messages m
JOIN channel_update_events e ON e.channel_id=m.channel_id AND e.pts=m.delete_pts
WHERE m.channel_id=$1 AND m.id=$2 AND m.delete_pts>0 AND e.event_type=$3
LIMIT 1`, monoforumID, original.ID, string(domain.ChannelUpdateDeleteMessages)).Scan(&deleter)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load suggested post deleter: %w", err)
	}
	return deleter == payerID, nil
}

// markPublished moves a just-published approval on: a post with an escrow
// waits SuggestedPostAgeMin before the payout, a free one is done.
func (r *persistedSuggestedPostApproval) markPublished(date int) {
	if r.escrowStars > 0 {
		r.state = domain.SuggestedPostStatePublished
		r.settlementDue = date + suggestedPostSettlementAge
		return
	}
	r.state = domain.SuggestedPostStateCompleted
}
