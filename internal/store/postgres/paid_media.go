package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// wave3-paidmedia: paid media purchases. The Stars move through the money
// layer (settleBotChargeTx / settleChannelChargeTx), keyed by the charge id;
// paid_media_purchases only remembers what was bought with that charge.

// PaidMediaPurchasedIDs reports which of mediaIDs userID owns: a purchase
// whose charge is not refunded.
func (s *MessageStore) PaidMediaPurchasedIDs(ctx context.Context, userID int64, mediaIDs []int64) (map[int64]bool, error) {
	out := make(map[int64]bool, len(mediaIDs))
	if userID <= 0 || len(mediaIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT DISTINCT p.media_id FROM paid_media_purchases p
JOIN stars_charges c ON c.charge_id = p.charge_id
WHERE p.user_id = $1 AND p.media_id = ANY($2) AND NOT c.refunded`, userID, mediaIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// PayPaidMedia settles one purchase. The buyer is locked first, so two
// purchases by the same user run one after the other: the second sees the
// first and fails with ErrPaidMediaAlreadyPurchased, without a debit.
func (s *MessageStore) PayPaidMedia(ctx context.Context, p domain.PaidMediaPurchase) (domain.StarsCharge, bool, error) {
	if p.ChargeID == "" || len(p.ChargeID) > 64 || p.UserID <= 0 || p.MediaID == 0 || p.Amount <= 0 || p.Date <= 0 ||
		p.Payee.ID <= 0 || (p.Payee.Type != domain.PeerTypeUser && p.Payee.Type != domain.PeerTypeChannel) ||
		p.Peer.ID <= 0 || (p.Peer.Type != domain.PeerTypeUser && p.Peer.Type != domain.PeerTypeChannel) ||
		p.MsgID <= 0 || p.Media == nil || len(p.Payload) > domain.PaidMediaMaxPayload {
		return domain.StarsCharge{}, false, domain.ErrStarsPaymentFormInvalid
	}
	snapshot, err := json.Marshal(p.Media)
	if err != nil {
		return domain.StarsCharge{}, false, err
	}
	var charge domain.StarsCharge
	replayed := false
	err = withTx(ctx, s.db, "pay paid media", func(tx pgx.Tx) error {
		if err := lockUsersForUpdate(ctx, tx, p.UserID); err != nil {
			return err
		}
		stored, err := scanStarsCharge(tx.QueryRow(ctx, `SELECT `+starsChargeColumns+` FROM stars_charges WHERE charge_id=$1`, p.ChargeID))
		switch {
		case err == nil:
			var mediaID int64
			if err := tx.QueryRow(ctx, `SELECT media_id FROM paid_media_purchases WHERE charge_id=$1`, p.ChargeID).Scan(&mediaID); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return domain.ErrStarsPaymentFormInvalid
				}
				return err
			}
			if stored.PayerUserID != p.UserID || mediaID != p.MediaID {
				return domain.ErrStarsPaymentFormInvalid
			}
			charge, replayed = stored, true
			return nil
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		var owned bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM paid_media_purchases p
JOIN stars_charges c ON c.charge_id = p.charge_id
WHERE p.user_id = $1 AND p.media_id = $2 AND NOT c.refunded)`, p.UserID, p.MediaID).Scan(&owned); err != nil {
			return err
		}
		if owned {
			return domain.ErrPaidMediaAlreadyPurchased
		}
		charge = domain.StarsCharge{
			ChargeID: p.ChargeID, PayerUserID: p.UserID, Payee: p.Payee, Amount: p.Amount,
			Reason: domain.StarsReasonPaidMedia, Payload: p.Payload, PaidAt: p.Date,
		}
		if p.Payee.Type == domain.PeerTypeUser {
			err = settleBotChargeTx(ctx, tx, charge, domain.StarsReasonPaidMedia)
		} else {
			err = settleChannelChargeTx(ctx, tx, charge)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO paid_media_purchases
(charge_id,user_id,media_id,payee_type,payee_id,amount,peer_type,peer_id,msg_id,media,date)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			p.ChargeID, p.UserID, p.MediaID, string(p.Payee.Type), p.Payee.ID, p.Amount,
			string(p.Peer.Type), p.Peer.ID, p.MsgID, snapshot, p.Date)
		return err
	})
	if err != nil {
		return domain.StarsCharge{}, false, err
	}
	if !replayed {
		if stored, ok, err := s.StarsChargeByChargeID(ctx, charge.ChargeID); err == nil && ok {
			charge = stored
		}
	}
	return charge, replayed, nil
}

// PaidMediaByCharges returns the media sold under each charge id.
func (s *MessageStore) PaidMediaByCharges(ctx context.Context, chargeIDs []string) (map[string]domain.MessagePaidMedia, error) {
	out := make(map[string]domain.MessagePaidMedia, len(chargeIDs))
	if len(chargeIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT charge_id, media FROM paid_media_purchases WHERE charge_id = ANY($1)`, chargeIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var chargeID string
		var raw []byte
		if err := rows.Scan(&chargeID, &raw); err != nil {
			return nil, err
		}
		var media domain.MessagePaidMedia
		if json.Unmarshal(raw, &media) != nil {
			continue
		}
		out[chargeID] = media
	}
	return out, rows.Err()
}
