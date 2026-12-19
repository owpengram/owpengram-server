package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// wave3-affiliate: the affiliate split of a user's payment to a bot.
//
// Every bot payment (sendInvoice, invoice links, subscription renewals, paid
// media bought from a bot) credits the bot through creditBotPaymentTx, inside
// the transaction that debits the payer. When the payer was referred to the
// bot and the referral is still in its term, the commission
//
//	C = floor(amount * commission_permille / 1000)
//
// goes to the affiliate and the bot gets amount - C: two ledger rows, keyed
// "<charge>" (bot) and "<charge>-aff" (affiliate), so the parts add up to the
// payer's debit exactly. A bot or a channel affiliate is credited to its
// wallet as pending (the usual earnings hold); a user affiliate's commission
// waits in star_ref_commissions until the hold ends and is then moved into
// the user's balance (ReleaseStarRefEarnings), because a personal balance has
// no pending part.
//
// A refund (refundBotPaymentTx) reverses both sides: the affiliate gives its
// commission back ("<charge>-aff-refund"; a user commission still on hold is
// simply cancelled) and the bot its share ("<charge>-refund"). If the
// affiliate has already spent the commission, it gives back what it has and
// the bot covers the rest, so the payer always gets the full amount back.

// starRefSplit is the affiliate part of one payment.
type starRefSplit struct {
	ConnectionID int64
	Affiliate    domain.StarRefAffiliate
	Permille     int
	Commission   int64
}

// starRefSplitForPaymentTx finds the referral of payer to bot active at date
// and the commission on amount.
func starRefSplitForPaymentTx(ctx context.Context, tx pgx.Tx, botID, payerID, amount int64, date int) (starRefSplit, bool, error) {
	if !StarRefEnabled() { // wave4-misc: no commission while programs are off
		return starRefSplit{}, false, nil
	}
	var (
		split    starRefSplit
		kind     string
		boundAt  int
		duration int
	)
	err := tx.QueryRow(ctx, `SELECT r.connection_id, r.date, c.affiliate_kind, c.affiliate_id, p.commission_permille, p.duration_months
FROM star_ref_referrals r
JOIN star_ref_connections c ON c.id = r.connection_id
JOIN star_ref_programs p ON p.id = c.program_id
WHERE r.bot_user_id=$1 AND r.user_id=$2`, botID, payerID).Scan(&split.ConnectionID, &boundAt, &kind, &split.Affiliate.ID, &split.Permille, &duration)
	if errors.Is(err, pgx.ErrNoRows) {
		return starRefSplit{}, false, nil
	}
	if err != nil {
		return starRefSplit{}, false, fmt.Errorf("star ref referral: %w", err)
	}
	split.Affiliate.Kind = domain.StarRefAffiliateKind(kind)
	if !split.Affiliate.Valid() || !domain.StarRefReferralActive(boundAt, duration, date) {
		return starRefSplit{}, false, nil
	}
	if split.Affiliate.Kind == domain.StarRefAffiliateUser && split.Affiliate.ID == payerID {
		return starRefSplit{}, false, nil
	}
	split.Commission = domain.StarRefCommission(amount, split.Permille)
	if split.Commission <= 0 || split.Commission >= amount {
		return starRefSplit{}, false, nil
	}
	return split, true, nil
}

// creditBotPaymentTx credits a user's payment to the bot wallet (credit is
// the full, positive amount keyed by the charge id), splitting off the
// affiliate commission when the payer was referred.
func creditBotPaymentTx(ctx context.Context, tx pgx.Tx, credit domain.BotStarsCredit) error {
	if credit.Amount <= 0 {
		return domain.ErrStarsInvalidAmount
	}
	split, ok, err := starRefSplitForPaymentTx(ctx, tx, credit.BotUserID, credit.PayerUserID, credit.Amount, credit.Date)
	if err != nil {
		return err
	}
	gross := credit.Amount
	if ok {
		credit.Amount = gross - split.Commission
	}
	lifecycle := &StarGiftLifecycleStore{db: tx}
	if _, err := lifecycle.applyBotStarsWalletTx(ctx, tx, credit); err != nil {
		return err
	}
	if !ok {
		return nil
	}
	return payStarRefCommissionTx(ctx, tx, split, credit.BotUserID, credit.PayerUserID, gross, credit.InvoiceKey, credit.Date)
}

// payStarRefCommissionTx credits the affiliate and records the split.
func payStarRefCommissionTx(ctx context.Context, tx pgx.Tx, split starRefSplit, botID, payerID, gross int64, chargeKey string, date int) error {
	key := chargeKey + domain.StarRefCreditKeySuffix
	holdUntil := currentStarsMoneyPolicy().HoldUntil(date)
	released := false
	switch split.Affiliate.Kind {
	case domain.StarRefAffiliateBot:
		lifecycle := &StarGiftLifecycleStore{db: tx}
		if _, err := lifecycle.applyBotStarsWalletTx(ctx, tx, domain.BotStarsCredit{
			BotUserID: split.Affiliate.ID, PayerUserID: botID, Amount: split.Commission,
			Reason: domain.StarsReasonStarRefCommission, InvoiceKey: key, Date: date,
		}); err != nil {
			return fmt.Errorf("credit affiliate bot: %w", err)
		}
	case domain.StarRefAffiliateChannel:
		if _, _, err := creditChannelStarsWalletTx(ctx, tx, split.Affiliate.ID, botID, split.Commission,
			domain.StarsReasonStarRefCommission, key, date); err != nil {
			return fmt.Errorf("credit affiliate channel: %w", err)
		}
	case domain.StarRefAffiliateUser:
		if holdUntil <= date {
			// No hold configured: straight into the user's balance.
			if _, err := creditUserStarsKeyedTx(ctx, tx, split.Affiliate.ID, split.Commission, domain.StarsReasonStarRefCommission,
				domain.Peer{Type: domain.PeerTypeUser, ID: botID}, date, "", key); err != nil {
				return fmt.Errorf("credit affiliate user: %w", err)
			}
			released = true
			holdUntil = 0
		}
	default:
		return domain.ErrStarRefAffiliateInvalid
	}
	if _, err := tx.Exec(ctx, `INSERT INTO star_ref_commissions
(charge_key,bot_user_id,payer_user_id,connection_id,affiliate_kind,affiliate_id,commission_permille,
 gross_amount,commission_amount,date,hold_until,released)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		chargeKey, botID, payerID, split.ConnectionID, string(split.Affiliate.Kind), split.Affiliate.ID, split.Permille,
		gross, split.Commission, date, holdUntil, released); err != nil {
		return fmt.Errorf("record star ref commission: %w", err)
	}
	return nil
}

// refundBotPaymentTx takes a refunded payment back from the bot wallet (and
// the affiliate's part from the affiliate), keyed "<charge>-refund". The
// caller credits the payer with the full amount.
func refundBotPaymentTx(ctx context.Context, tx pgx.Tx, botID, payerID, amount int64, chargeKey string, date int) error {
	fromAffiliate, err := reverseStarRefCommissionTx(ctx, tx, chargeKey, date)
	if err != nil {
		return err
	}
	botShare := amount - fromAffiliate
	if botShare <= 0 {
		return releaseBotStarsHold(ctx, tx, botID, chargeKey)
	}
	lifecycle := &StarGiftLifecycleStore{db: tx}
	_, err = lifecycle.applyBotStarsWalletTx(ctx, tx, domain.BotStarsCredit{
		BotUserID: botID, PayerUserID: payerID, Amount: -botShare, Reason: domain.StarsReasonBotRefund,
		InvoiceKey: chargeKey + "-refund", Date: date, ReversesKey: chargeKey,
	})
	return err
}

// reverseStarRefCommissionTx reverses the affiliate side of chargeKey and
// returns how many Stars the affiliate gave back (0 when the payment had no
// split).
func reverseStarRefCommissionTx(ctx context.Context, tx pgx.Tx, chargeKey string, date int) (int64, error) {
	info, err := scanStarRefLedgerInfo(tx.QueryRow(ctx, `SELECT `+starRefLedgerColumns+`
FROM star_ref_commissions WHERE charge_key=$1 FOR UPDATE`, chargeKey))
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if info.Refunded {
		return info.ReversedAmount, nil
	}
	creditKey := chargeKey + domain.StarRefCreditKeySuffix
	refundKey := chargeKey + domain.StarRefRefundKeySuffix
	sponsor := domain.Peer{Type: domain.PeerTypeUser, ID: info.BotUserID}
	commission := info.CommissionAmount
	var take int64
	switch info.Affiliate.Kind {
	case domain.StarRefAffiliateUser:
		if !info.Released {
			// Still on hold: it never reached the user's balance.
			take = commission
			break
		}
		var balance int64
		err := tx.QueryRow(ctx, `SELECT balance FROM stars_balances WHERE user_id=$1 FOR UPDATE`, info.Affiliate.ID).Scan(&balance)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
		take = min(commission, max(balance, 0))
		if take > 0 {
			if _, err := tx.Exec(ctx, `UPDATE stars_balances SET balance=balance-$2,updated_at=now() WHERE user_id=$1`, info.Affiliate.ID, take); err != nil {
				return 0, err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO stars_transactions (user_id, peer_type, peer_id, amount, reason, title, description, date, idempotency_key)
VALUES ($1,$2,$3,$4,$5,'','',$6,$7)`, info.Affiliate.ID, string(sponsor.Type), sponsor.ID, -take,
				string(domain.StarsReasonStarRefCommission), date, refundKey); err != nil {
				return 0, err
			}
		}
	case domain.StarRefAffiliateBot:
		var balance int64
		err := tx.QueryRow(ctx, `SELECT balance FROM bot_stars_balances WHERE bot_user_id=$1 FOR UPDATE`, info.Affiliate.ID).Scan(&balance)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
		take = min(commission, max(balance, 0))
		if take > 0 {
			lifecycle := &StarGiftLifecycleStore{db: tx}
			if _, err := lifecycle.applyBotStarsWalletTx(ctx, tx, domain.BotStarsCredit{
				BotUserID: info.Affiliate.ID, PayerUserID: info.BotUserID, Amount: -take,
				Reason: domain.StarsReasonStarRefCommission, InvoiceKey: refundKey, Date: date, ReversesKey: creditKey,
			}); err != nil {
				return 0, err
			}
		} else if err := releaseBotStarsHold(ctx, tx, info.Affiliate.ID, creditKey); err != nil {
			return 0, err
		}
	case domain.StarRefAffiliateChannel:
		var balance int64
		err := tx.QueryRow(ctx, `SELECT balance FROM channel_stars_balances WHERE channel_id=$1 FOR UPDATE`, info.Affiliate.ID).Scan(&balance)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
		take = min(commission, max(balance, 0))
		if take > 0 {
			if _, err := debitChannelStarsWalletTx(ctx, tx, info.Affiliate.ID, info.BotUserID, take,
				domain.StarsReasonStarRefCommission, refundKey, creditKey, date); err != nil {
				return 0, err
			}
		} else if err := releaseChannelStarsHold(ctx, tx, info.Affiliate.ID, creditKey); err != nil {
			return 0, err
		}
	default:
		return 0, domain.ErrStarRefAffiliateInvalid
	}
	if _, err := tx.Exec(ctx, `UPDATE star_ref_commissions SET refunded=true,reversed_amount=$2,refunded_at=$3 WHERE charge_key=$1`,
		chargeKey, take, date); err != nil {
		return 0, err
	}
	return take, nil
}

const starRefLedgerColumns = `charge_key,bot_user_id,payer_user_id,affiliate_kind,affiliate_id,commission_permille,
	gross_amount,commission_amount,reversed_amount,refunded,hold_until,released`

func scanStarRefLedgerInfo(row pgx.Row) (domain.StarRefLedgerInfo, error) {
	var info domain.StarRefLedgerInfo
	var kind string
	err := row.Scan(&info.ChargeKey, &info.BotUserID, &info.PayerUserID, &kind, &info.Affiliate.ID, &info.CommissionPermille,
		&info.GrossAmount, &info.CommissionAmount, &info.ReversedAmount, &info.Refunded, &info.HoldUntil, &info.Released)
	info.Affiliate.Kind = domain.StarRefAffiliateKind(kind)
	return info, err
}

// StarRefLedgerInfo returns the split payments behind chargeKeys.
func (s *MessageStore) StarRefLedgerInfo(ctx context.Context, chargeKeys []string) (map[string]domain.StarRefLedgerInfo, error) {
	out := make(map[string]domain.StarRefLedgerInfo, len(chargeKeys))
	if len(chargeKeys) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT `+starRefLedgerColumns+` FROM star_ref_commissions WHERE charge_key = ANY($1)`, chargeKeys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		info, err := scanStarRefLedgerInfo(rows)
		if err != nil {
			return nil, err
		}
		out[info.ChargeKey] = info
	}
	return out, rows.Err()
}

// ReleaseStarRefEarnings moves user affiliates' commissions whose hold ended
// into their balances, one keyed ledger row each ("<charge>-aff"), dated
// with the payment. A refund racing the release waits on the row lock and
// then sees it released (or the release skips a row the refund holds).
func (s *MessageStore) ReleaseStarRefEarnings(ctx context.Context, now, limit int) (int, error) {
	if now <= 0 {
		return 0, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	released := 0
	err := withTx(ctx, s.db, "release star ref earnings", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+starRefLedgerColumns+`, date FROM star_ref_commissions
WHERE affiliate_kind='user' AND NOT released AND NOT refunded AND hold_until<=$1
ORDER BY hold_until, charge_key LIMIT $2 FOR UPDATE SKIP LOCKED`, now, limit)
		if err != nil {
			return err
		}
		type due struct {
			info domain.StarRefLedgerInfo
			date int
		}
		var list []due
		for rows.Next() {
			var d due
			var kind string
			if err := rows.Scan(&d.info.ChargeKey, &d.info.BotUserID, &d.info.PayerUserID, &kind, &d.info.Affiliate.ID,
				&d.info.CommissionPermille, &d.info.GrossAmount, &d.info.CommissionAmount, &d.info.ReversedAmount,
				&d.info.Refunded, &d.info.HoldUntil, &d.info.Released, &d.date); err != nil {
				rows.Close()
				return err
			}
			list = append(list, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, d := range list {
			if _, err := creditUserStarsKeyedTx(ctx, tx, d.info.Affiliate.ID, d.info.CommissionAmount, domain.StarsReasonStarRefCommission,
				domain.Peer{Type: domain.PeerTypeUser, ID: d.info.BotUserID}, d.date, "", d.info.ChargeKey+domain.StarRefCreditKeySuffix); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE star_ref_commissions SET released=true WHERE charge_key=$1`, d.info.ChargeKey); err != nil {
				return err
			}
			released++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return released, nil
}

// StarRefPendingEarnings sums a user affiliate's commissions still on hold.
func (s *MessageStore) StarRefPendingEarnings(ctx context.Context, userID int64) (int64, error) {
	if userID <= 0 {
		return 0, nil
	}
	var pending int64
	err := s.db.QueryRow(ctx, `SELECT COALESCE(sum(commission_amount),0)::bigint FROM star_ref_commissions
WHERE affiliate_kind='user' AND affiliate_id=$1 AND NOT released AND NOT refunded`, userID).Scan(&pending)
	return pending, err
}
