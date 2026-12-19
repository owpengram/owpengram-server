package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// Bot API wave 3 "money", phase 2: Stars subscriptions.
//
// Renewal idempotency: a period's charge id is "sub-<id>-<n>". The renewal
// locks the subscription row, checks it is still due and still at period n-1,
// and writes the charge, both ledger rows and the new until_date in one
// transaction, so a concurrent or repeated run either finds the row no longer
// due or trips the unique charge id; it never charges a period twice.

var _ store.StarsSubscriptions = (*MessageStore)(nil)

const starsSubscriptionColumns = `id,user_id,peer_type,peer_id,link_id,invite_hash,amount,period,title,payload,
	invoice_slug,photo_url,started_at,until_date,canceled,bot_canceled,missing_balance,ended,periods,updated_at`

func scanStarsSubscription(row pgx.Row) (domain.StarsSubscription, error) {
	var s domain.StarsSubscription
	var peerType string
	err := row.Scan(&s.ID, &s.UserID, &peerType, &s.Peer.ID, &s.LinkID, &s.InviteHash, &s.Amount, &s.Period, &s.Title, &s.Payload,
		&s.InvoiceSlug, &s.PhotoURL, &s.StartedAt, &s.UntilDate, &s.Canceled, &s.BotCanceled, &s.MissingBalance, &s.Ended, &s.Periods, &s.UpdatedAt)
	s.Peer.Type = domain.PeerType(peerType)
	return s, err
}

func lockStarsSubscriptionTx(ctx context.Context, tx pgx.Tx, id int64) (domain.StarsSubscription, error) {
	sub, err := scanStarsSubscription(tx.QueryRow(ctx, `SELECT `+starsSubscriptionColumns+` FROM stars_subscriptions WHERE id=$1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StarsSubscription{}, domain.ErrStarsSubscriptionNotFound
	}
	return sub, err
}

// claimLiveSubscriptionSlotTx makes room for a new subscription on the same
// user, peer and link/invite: a live one that still grants access refuses the
// purchase; one whose period already ran out is closed without a charge.
func claimLiveSubscriptionSlotTx(ctx context.Context, tx pgx.Tx, userID int64, peer domain.Peer, linkID int64, inviteHash string, now int) error {
	live, err := scanStarsSubscription(tx.QueryRow(ctx, `SELECT `+starsSubscriptionColumns+` FROM stars_subscriptions
WHERE user_id=$1 AND peer_type=$2 AND peer_id=$3 AND link_id=$4 AND invite_hash=$5 AND NOT ended FOR UPDATE`,
		userID, string(peer.Type), peer.ID, linkID, inviteHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if live.Active(now) {
		return domain.ErrStarsSubscriptionActive
	}
	_, err = tx.Exec(ctx, `UPDATE stars_subscriptions SET ended=true,updated_at=$2 WHERE id=$1`, live.ID, now)
	return err
}

func insertStarsSubscriptionTx(ctx context.Context, tx pgx.Tx, s domain.StarsSubscription) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO stars_subscriptions
(user_id,peer_type,peer_id,link_id,invite_hash,amount,period,title,payload,invoice_slug,photo_url,started_at,until_date,periods,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,1,$12) RETURNING id`,
		s.UserID, string(s.Peer.Type), s.Peer.ID, s.LinkID, s.InviteHash, s.Amount, s.Period, truncateRunes(s.Title, 255),
		s.Payload, s.InvoiceSlug, s.PhotoURL, s.StartedAt, s.UntilDate).Scan(&id)
	if isUniqueViolation(err) {
		return 0, domain.ErrStarsSubscriptionActive
	}
	return id, err
}

// startLinkSubscriptionTx starts the bot subscription a subscription invoice
// link payment buys; it runs inside the payment transaction.
func startLinkSubscriptionTx(ctx context.Context, tx pgx.Tx, link domain.BotInvoiceLink, charge domain.StarsCharge) (int64, error) {
	peer := domain.Peer{Type: domain.PeerTypeUser, ID: link.BotUserID}
	if err := claimLiveSubscriptionSlotTx(ctx, tx, charge.PayerUserID, peer, link.ID, "", charge.PaidAt); err != nil {
		return 0, err
	}
	return insertStarsSubscriptionTx(ctx, tx, domain.StarsSubscription{
		UserID: charge.PayerUserID, Peer: peer, LinkID: link.ID, Amount: charge.Amount, Period: link.SubscriptionPeriod,
		Title: link.Title, Payload: link.Payload, InvoiceSlug: link.Slug, PhotoURL: link.PhotoURL,
		StartedAt: charge.PaidAt, UntilDate: charge.SubscriptionUntil,
	})
}

// StarsSubscriptionByID loads one subscription.
func (s *MessageStore) StarsSubscriptionByID(ctx context.Context, id int64) (domain.StarsSubscription, bool, error) {
	sub, err := scanStarsSubscription(s.db.QueryRow(ctx, `SELECT `+starsSubscriptionColumns+` FROM stars_subscriptions WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StarsSubscription{}, false, nil
	}
	if err != nil {
		return domain.StarsSubscription{}, false, err
	}
	return sub, true, nil
}

// LiveStarsSubscription returns the user's not-ended subscription on a link
// (bot) or an invite (channel).
func (s *MessageStore) LiveStarsSubscription(ctx context.Context, userID int64, peer domain.Peer, linkID int64, inviteHash string) (domain.StarsSubscription, bool, error) {
	sub, err := scanStarsSubscription(s.db.QueryRow(ctx, `SELECT `+starsSubscriptionColumns+` FROM stars_subscriptions
WHERE user_id=$1 AND peer_type=$2 AND peer_id=$3 AND link_id=$4 AND invite_hash=$5 AND NOT ended`,
		userID, string(peer.Type), peer.ID, linkID, inviteHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StarsSubscription{}, false, nil
	}
	if err != nil {
		return domain.StarsSubscription{}, false, err
	}
	return sub, true, nil
}

// ActiveChannelStarsSubscription returns the user's subscription to a channel
// that still grants access at now, if any.
func (s *MessageStore) ActiveChannelStarsSubscription(ctx context.Context, userID, channelID int64, now int) (domain.StarsSubscription, bool, error) {
	sub, err := scanStarsSubscription(s.db.QueryRow(ctx, `SELECT `+starsSubscriptionColumns+` FROM stars_subscriptions
WHERE user_id=$1 AND peer_type='channel' AND peer_id=$2 AND NOT ended AND until_date>$3 ORDER BY until_date DESC LIMIT 1`,
		userID, channelID, now))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StarsSubscription{}, false, nil
	}
	if err != nil {
		return domain.StarsSubscription{}, false, err
	}
	return sub, true, nil
}

// ListStarsSubscriptions pages a user's subscriptions newest first: live ones
// and those that ended within the last 30 days. offsetID is the last id of the
// previous page (0 for the first).
func (s *MessageStore) ListStarsSubscriptions(ctx context.Context, userID, offsetID int64, limit int, onlyRenewing bool, now int) ([]domain.StarsSubscription, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	rows, err := s.db.Query(ctx, `SELECT `+starsSubscriptionColumns+` FROM stars_subscriptions
WHERE user_id=$1 AND ($2::bigint=0 OR id<$2)
  AND (NOT ended OR until_date > $3 - 2592000)
  AND (NOT $5::bool OR (NOT ended AND NOT canceled AND NOT bot_canceled))
ORDER BY id DESC LIMIT $4`, userID, offsetID, now, limit, onlyRenewing)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.StarsSubscription
	for rows.Next() {
		sub, err := scanStarsSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// StarsSubscriptionsMissingBalance is how many Stars the user lacks to renew
// the subscriptions that come up within the next week. With the
// purchased-only rule on, only purchased Stars count.
func (s *MessageStore) StarsSubscriptionsMissingBalance(ctx context.Context, userID int64, now int) (int64, error) {
	var needed, balance int64
	if err := s.db.QueryRow(ctx, `SELECT
  COALESCE((SELECT sum(amount) FROM stars_subscriptions WHERE user_id=$1 AND NOT ended AND NOT canceled AND NOT bot_canceled AND until_date <= $2 + 604800),0)::bigint,
  COALESCE((SELECT balance FROM stars_balances WHERE user_id=$1),0)`, userID, now).Scan(&needed, &balance); err != nil {
		return 0, err
	}
	if needed == 0 {
		return 0, nil
	}
	if currentStarsMoneyPolicy().PaidOnlyBotPayments {
		paid, err := paidStarsAvailable(ctx, s.db, userID, 0)
		if err != nil {
			return 0, err
		}
		if paid < balance {
			balance = paid
		}
	}
	if balance >= needed {
		return 0, nil
	}
	return needed - balance, nil
}

// SetStarsSubscriptionCanceledByUser implements payments.changeStarsSubscription.
// A subscription the bot cancelled cannot be re-enabled by the user.
func (s *MessageStore) SetStarsSubscriptionCanceledByUser(ctx context.Context, userID, subID int64, canceled bool, now int) (domain.StarsSubscription, error) {
	var out domain.StarsSubscription
	err := withTx(ctx, s.db, "change stars subscription", func(tx pgx.Tx) error {
		sub, err := lockStarsSubscriptionTx(ctx, tx, subID)
		if err != nil {
			return err
		}
		if sub.UserID != userID || sub.Ended {
			return domain.ErrStarsSubscriptionNotFound
		}
		if !canceled && sub.BotCanceled {
			return domain.ErrStarsSubscriptionBotCanceled
		}
		sub.Canceled = canceled
		sub.UpdatedAt = now
		out = sub
		_, err = tx.Exec(ctx, `UPDATE stars_subscriptions SET canceled=$2,updated_at=$3 WHERE id=$1`, subID, canceled, now)
		return err
	})
	return out, err
}

// SetStarsSubscriptionCanceledByBot implements editUserStarSubscription: the
// bot names the subscription by any of its charge ids.
func (s *MessageStore) SetStarsSubscriptionCanceledByBot(ctx context.Context, botID, userID int64, chargeID string, canceled bool, now int) (domain.StarsSubscription, error) {
	var out domain.StarsSubscription
	err := withTx(ctx, s.db, "bot change stars subscription", func(tx pgx.Tx) error {
		var subID int64
		err := tx.QueryRow(ctx, `SELECT subscription_id FROM stars_charges
WHERE charge_id=$1 AND payee_type='user' AND payee_id=$2 AND payer_user_id=$3 AND subscription_id<>0`, chargeID, botID, userID).Scan(&subID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrStarsSubscriptionNotFound
		}
		if err != nil {
			return err
		}
		sub, err := lockStarsSubscriptionTx(ctx, tx, subID)
		if err != nil {
			return err
		}
		if sub.Ended || sub.UntilDate <= now {
			return domain.ErrStarsSubscriptionNotFound
		}
		sub.BotCanceled = canceled
		sub.UpdatedAt = now
		out = sub
		_, err = tx.Exec(ctx, `UPDATE stars_subscriptions SET bot_canceled=$2,updated_at=$3 WHERE id=$1`, subID, canceled, now)
		return err
	})
	return out, err
}

// SetChannelInvitePricing stores a subscription invite's price.
func (s *MessageStore) SetChannelInvitePricing(ctx context.Context, p domain.ChannelInvitePricing, date int) error {
	if p.ChannelID <= 0 || p.Hash == "" || p.Period <= 0 || p.Amount <= 0 || date <= 0 {
		return domain.ErrStarsInvalidAmount
	}
	_, err := s.db.Exec(ctx, `INSERT INTO channel_invite_subscription_pricing(hash,channel_id,period,amount,date)
VALUES($1,$2,$3,$4,$5) ON CONFLICT (hash) DO NOTHING`, p.Hash, p.ChannelID, p.Period, p.Amount, date)
	return err
}

// ChannelInvitePricing returns a subscription invite's price and how many
// subscriptions bought through it have ended.
func (s *MessageStore) ChannelInvitePricing(ctx context.Context, hash string) (domain.ChannelInvitePricing, bool, error) {
	if hash == "" {
		return domain.ChannelInvitePricing{}, false, nil
	}
	var p domain.ChannelInvitePricing
	err := s.db.QueryRow(ctx, `SELECT p.hash,p.channel_id,p.period,p.amount,
  (SELECT count(*) FROM stars_subscriptions s WHERE s.invite_hash=p.hash AND s.peer_type='channel' AND s.peer_id=p.channel_id AND s.ended)::int
FROM channel_invite_subscription_pricing p WHERE p.hash=$1`, hash).Scan(&p.Hash, &p.ChannelID, &p.Period, &p.Amount, &p.Expired)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ChannelInvitePricing{}, false, nil
	}
	if err != nil {
		return domain.ChannelInvitePricing{}, false, err
	}
	return p, true, nil
}

// PayChannelSubscriptionForm pays the first period of a channel subscription
// from a form issued on a paid invite: the payer is debited, the channel
// wallet credited as pending and the subscription started, in one
// transaction. replayed reports a form that was already paid.
func (s *MessageStore) PayChannelSubscriptionForm(ctx context.Context, formID, payerID int64, date int) (charge domain.StarsCharge, sub domain.StarsSubscription, replayed bool, err error) {
	if formID <= 0 || payerID <= 0 || date <= 0 {
		return domain.StarsCharge{}, domain.StarsSubscription{}, false, domain.ErrStarsPaymentFormInvalid
	}
	err = withTx(ctx, s.db, "pay channel subscription", func(tx pgx.Tx) error {
		form, err := scanStarsPaymentForm(tx.QueryRow(ctx, `SELECT `+starsPaymentFormColumns+` FROM stars_payment_forms WHERE form_id=$1 FOR UPDATE`, formID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrStarsPaymentFormInvalid
		}
		if err != nil {
			return err
		}
		if form.UserID != payerID || form.Kind != domain.StarsFormChatInvite || form.ChannelID <= 0 {
			return domain.ErrStarsPaymentFormInvalid
		}
		if form.ChargeID != "" {
			stored, err := scanStarsCharge(tx.QueryRow(ctx, `SELECT `+starsChargeColumns+` FROM stars_charges WHERE charge_id=$1`, form.ChargeID))
			if err != nil {
				return err
			}
			charge, replayed = stored, true
			sub, err = scanStarsSubscription(tx.QueryRow(ctx, `SELECT `+starsSubscriptionColumns+` FROM stars_subscriptions WHERE id=$1`, stored.SubscriptionID))
			return err
		}
		if date > form.Date+domain.StarsPaymentFormTTL {
			return domain.ErrStarsPaymentFormExpired
		}
		var amount int64
		var period int
		err = tx.QueryRow(ctx, `SELECT amount,period FROM channel_invite_subscription_pricing WHERE hash=$1 AND channel_id=$2`,
			form.InviteHash, form.ChannelID).Scan(&amount, &period)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (amount != form.Amount || period != form.Period)) {
			return domain.ErrStarsPaymentFormInvalid
		}
		if err != nil {
			return err
		}
		peer := domain.Peer{Type: domain.PeerTypeChannel, ID: form.ChannelID}
		if err := claimLiveSubscriptionSlotTx(ctx, tx, payerID, peer, 0, form.InviteHash, date); err != nil {
			return err
		}
		var title string
		if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT title FROM channels WHERE id=$1),'')`, form.ChannelID).Scan(&title); err != nil {
			return err
		}
		sub = domain.StarsSubscription{UserID: payerID, Peer: peer, InviteHash: form.InviteHash, Amount: amount, Period: period,
			Title: title, StartedAt: date, UntilDate: date + period, Periods: 1, UpdatedAt: date}
		if sub.ID, err = insertStarsSubscriptionTx(ctx, tx, sub); err != nil {
			return err
		}
		charge = domain.StarsCharge{ChargeID: domain.StarsChargeIDForForm(formID), PayerUserID: payerID, Payee: peer, Amount: amount,
			Reason: domain.StarsReasonSubscription, FormID: formID, SubscriptionID: sub.ID, Title: title,
			SubscriptionUntil: sub.UntilDate, RecurringInit: true, PaidAt: date}
		if err := settleChannelChargeTx(ctx, tx, charge); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE stars_payment_forms SET charge_id=$2 WHERE form_id=$1`, formID, charge.ChargeID)
		return err
	})
	return charge, sub, replayed, err
}

// settleChannelChargeTx moves the Stars of a channel charge: payer debited
// (purchased-only when the policy says so), channel credited as pending, both
// keyed by the charge id, and the charge recorded.
func settleChannelChargeTx(ctx context.Context, tx pgx.Tx, c domain.StarsCharge) error {
	if _, err := debitUserStarsKeyedTx(ctx, tx, c.PayerUserID, c.Amount, c.Reason, c.Payee, c.PaidAt, c.Title, c.ChargeID); err != nil {
		return err
	}
	channelReason := domain.StarsReasonChannelSubscription
	if c.Reason == domain.StarsReasonPaidMedia { // wave3-paidmedia
		channelReason = domain.StarsReasonPaidMedia
	}
	if _, _, err := creditChannelStarsWalletTx(ctx, tx, c.Payee.ID, c.PayerUserID, c.Amount, channelReason, c.ChargeID, c.PaidAt); err != nil {
		return err
	}
	return insertStarsChargeTx(ctx, tx, c)
}

// RefundChannelStarsCharge reverses a channel charge exactly (used when the
// join that the payment bought fails) and ends its subscription.
func (s *MessageStore) RefundChannelStarsCharge(ctx context.Context, chargeID string, date int) error {
	return withTx(ctx, s.db, "refund channel stars charge", func(tx pgx.Tx) error {
		charge, err := scanStarsCharge(tx.QueryRow(ctx, `SELECT `+starsChargeColumns+` FROM stars_charges WHERE charge_id=$1 AND payee_type='channel' FOR UPDATE`, chargeID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrBotInvoiceNotFound
		}
		if err != nil {
			return err
		}
		if charge.Refunded {
			return nil
		}
		if _, err := debitChannelStarsWalletTx(ctx, tx, charge.Payee.ID, charge.PayerUserID, charge.Amount, domain.StarsReasonBotRefund,
			chargeID+"-refund", chargeID, date); err != nil {
			return err
		}
		if _, err := creditUserStarsKeyedTx(ctx, tx, charge.PayerUserID, charge.Amount, domain.StarsReasonBotRefund, charge.Payee, date,
			charge.Title, chargeID+"-refund"); err != nil {
			return err
		}
		if charge.SubscriptionID != 0 {
			if _, err := tx.Exec(ctx, `UPDATE stars_subscriptions SET ended=true,updated_at=$2 WHERE id=$1`, charge.SubscriptionID, date); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE stars_charges SET refunded=true,refunded_at=$2 WHERE id=$1`, charge.ID, date)
		return err
	})
}

// DueStarsSubscriptions lists not-ended subscriptions whose paid period is
// over at now, oldest first.
func (s *MessageStore) DueStarsSubscriptions(ctx context.Context, now, limit int) ([]domain.StarsSubscription, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	rows, err := s.db.Query(ctx, `SELECT `+starsSubscriptionColumns+` FROM stars_subscriptions
WHERE NOT ended AND until_date <= $1 ORDER BY until_date, id LIMIT $2`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.StarsSubscription
	for rows.Next() {
		sub, err := scanStarsSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

func nextSubscriptionUntil(sub domain.StarsSubscription, now int) int {
	until := sub.UntilDate + sub.Period
	if until <= now {
		until = now + sub.Period
	}
	return until
}

func isStarsFundsError(err error) bool {
	return errors.Is(err, domain.ErrStarsInsufficient) || errors.Is(err, domain.ErrStarsPaidOnly)
}

// endStarsSubscriptionIfDue closes a subscription that is still due at the
// expected period; missing marks an ended-for-funds subscription.
func (s *MessageStore) endStarsSubscriptionIfDue(ctx context.Context, subID int64, periods int, missing bool, now int) (domain.StarsRenewalResult, error) {
	var res domain.StarsRenewalResult
	err := withTx(ctx, s.db, "end stars subscription", func(tx pgx.Tx) error {
		sub, err := lockStarsSubscriptionTx(ctx, tx, subID)
		if err != nil {
			return err
		}
		if sub.Ended || sub.UntilDate > now || sub.Periods != periods {
			res = domain.StarsRenewalResult{Outcome: domain.StarsRenewalNotDue, Subscription: sub}
			return nil
		}
		sub.Ended, sub.MissingBalance, sub.UpdatedAt = true, missing, now
		res = domain.StarsRenewalResult{Outcome: domain.StarsRenewalEnded, Subscription: sub}
		_, err = tx.Exec(ctx, `UPDATE stars_subscriptions SET ended=true,missing_balance=$2,updated_at=$3 WHERE id=$1`, subID, missing, now)
		return err
	})
	return res, err
}

var errStarsRenewalRaced = errors.New("stars subscription renewal raced")

// RenewStarsSubscription charges the next period of a due subscription, or
// ends it when it was cancelled or cannot be paid.
func (s *MessageStore) RenewStarsSubscription(ctx context.Context, subID int64, now int) (domain.StarsRenewalResult, error) {
	sub, found, err := s.StarsSubscriptionByID(ctx, subID)
	if err != nil {
		return domain.StarsRenewalResult{}, err
	}
	if !found {
		return domain.StarsRenewalResult{}, domain.ErrStarsSubscriptionNotFound
	}
	if sub.Ended || sub.UntilDate > now {
		return domain.StarsRenewalResult{Outcome: domain.StarsRenewalNotDue, Subscription: sub}, nil
	}
	if !sub.Renews() {
		return s.endStarsSubscriptionIfDue(ctx, subID, sub.Periods, false, now)
	}
	newUntil := nextSubscriptionUntil(sub, now)
	charge := domain.StarsCharge{
		ChargeID: domain.StarsSubscriptionChargeID(sub.ID, sub.Periods+1), PayerUserID: sub.UserID, Payee: sub.Peer, Amount: sub.Amount,
		Reason: domain.StarsReasonSubscription, LinkID: sub.LinkID, SubscriptionID: sub.ID, Title: sub.Title, Payload: sub.Payload,
		InvoiceSlug: sub.InvoiceSlug, SubscriptionUntil: newUntil, RecurringUsed: true, PaidAt: now,
	}
	advance := func(ctx context.Context, tx pgx.Tx) error {
		locked, err := lockStarsSubscriptionTx(ctx, tx, subID)
		if err != nil {
			return err
		}
		if locked.Ended || locked.UntilDate > now || locked.Periods != sub.Periods || !locked.Renews() {
			return errStarsRenewalRaced
		}
		_, err = tx.Exec(ctx, `UPDATE stars_subscriptions SET until_date=$2,periods=periods+1,updated_at=$3 WHERE id=$1`, subID, newUntil, now)
		return err
	}
	var result domain.StarsRenewalResult
	switch sub.Peer.Type {
	case domain.PeerTypeChannel:
		err = withTx(ctx, s.db, "renew channel subscription", func(tx pgx.Tx) error {
			if err := advance(ctx, tx); err != nil {
				return err
			}
			return settleChannelChargeTx(ctx, tx, charge)
		})
	case domain.PeerTypeUser:
		var sent domain.SendPrivateTextResult
		sent, err = s.sendPrivateTextWithHooks(ctx, botLinkChargeMessage(charge, now), privateSendTxHooks{
			before: func(ctx context.Context, tx pgx.Tx, _ *domain.SendPrivateTextRequest) error {
				if err := advance(ctx, tx); err != nil {
					return err
				}
				return settleBotChargeTx(ctx, tx, charge, domain.StarsReasonBotSubscription)
			},
			after: func(ctx context.Context, tx pgx.Tx, sent domain.SendPrivateTextResult) error {
				_, _, err := NewBotAPIUpdateStore(tx).EnqueueBotAPIUpdate(ctx, domain.EnqueueBotAPIUpdateRequest{
					BotUserID: sub.Peer.ID, Kind: domain.BotAPIUpdateMessage, Peer: sent.RecipientMessage.Peer,
					MessageID: sent.RecipientMessage.ID, SourcePts: sent.RecipientEvent.Pts, Date: now,
				})
				return err
			},
		})
		result.Message = sent
		if err == nil && sent.Duplicate {
			// Another run already charged this period.
			fresh, _, _ := s.StarsSubscriptionByID(ctx, subID)
			return domain.StarsRenewalResult{Outcome: domain.StarsRenewalNotDue, Subscription: fresh}, nil
		}
	default:
		return domain.StarsRenewalResult{}, fmt.Errorf("stars subscription %d: unknown peer type %q", subID, sub.Peer.Type)
	}
	switch {
	case err == nil:
		sub.UntilDate, sub.Periods, sub.UpdatedAt = newUntil, sub.Periods+1, now
		result.Outcome, result.Subscription, result.Charge = domain.StarsRenewalRenewed, sub, charge
		return result, nil
	case errors.Is(err, errStarsRenewalRaced), isUniqueViolation(err):
		fresh, _, _ := s.StarsSubscriptionByID(ctx, subID)
		return domain.StarsRenewalResult{Outcome: domain.StarsRenewalNotDue, Subscription: fresh}, nil
	case isStarsFundsError(err):
		return s.endStarsSubscriptionIfDue(ctx, subID, sub.Periods, true, now)
	default:
		return domain.StarsRenewalResult{}, err
	}
}

// StarsSubscriptionTransactions lists the user's ledger rows of one
// subscription (payments and refunds), newest first.
func (s *MessageStore) StarsSubscriptionTransactions(ctx context.Context, userID, subID int64, limit int) ([]domain.StarsTransaction, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	rows, err := s.db.Query(ctx, `SELECT t.id,t.user_id,COALESCE(t.peer_type,''),COALESCE(t.peer_id,0),t.amount,t.date,t.reason,t.title,t.description
FROM stars_transactions t
JOIN stars_charges c ON t.idempotency_key IN (c.charge_id, c.charge_id || '-refund')
WHERE t.user_id=$1 AND c.payer_user_id=$1 AND c.subscription_id=$2
ORDER BY t.id DESC LIMIT $3`, userID, subID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.StarsTransaction
	for rows.Next() {
		var t domain.StarsTransaction
		var peerType, reason string
		if err := rows.Scan(&t.ID, &t.UserID, &peerType, &t.Peer.ID, &t.Amount, &t.Date, &reason, &t.Title, &t.Description); err != nil {
			return nil, err
		}
		t.Peer.Type = domain.PeerType(peerType)
		t.Reason = domain.StarsTransactionReason(reason)
		out = append(out, t)
	}
	return out, rows.Err()
}
