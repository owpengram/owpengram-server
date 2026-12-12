package rpc

import (
	"context"
	"errors"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
)

func yourPrivacyRestrictedErr() error { return tgerr.New(403, "YOUR_PRIVACY_RESTRICTED") }

func messageTooOldErr() error { return tgerr400("MESSAGE_TOO_OLD") }

// readDatesHiddenFrom reports whether ownerUserID hides its read dates from
// viewerUserID: the owner turned on hide_read_marks and its last-seen
// (StatusTimestamp) privacy doesn't let the viewer see its exact status
// (Telegram globalPrivacySettings.hide_read_marks).
func (r *Router) readDatesHiddenFrom(ctx context.Context, ownerUserID, viewerUserID int64) (bool, error) {
	if ownerUserID == 0 || viewerUserID == 0 || ownerUserID == viewerUserID {
		return false, nil
	}
	settings, err := r.cachedAccountSettings(ctx, ownerUserID)
	if err != nil {
		return false, err
	}
	if !settings.GlobalPrivacy.HideReadMarks {
		return false, nil
	}
	return !r.statusTimestampAllowedToViewer(ctx, []int64{ownerUserID}, viewerUserID)[ownerUserID], nil
}

// onMessagesGetOutboxReadDate implements messages.getOutboxReadDate with
// Telegram's rules:
//   - private chats with another user only (PEER_ID_INVALID otherwise);
//   - only for messages sent less than pm_read_date_expire_period (7 days)
//     ago (MESSAGE_TOO_OLD);
//   - 403 USER_PRIVACY_RESTRICTED when the peer hides read dates from us
//     (hide_read_marks + their last seen hidden from us);
//   - 403 YOUR_PRIVACY_RESTRICTED when we hide our own read dates from the
//     peer and have no Premium (Premium lifts only our own restriction).
func (r *Router) onMessagesGetOutboxReadDate(ctx context.Context, req *tg.MessagesGetOutboxReadDateRequest) (*tg.OutboxReadDate, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if userID == 0 || r.deps.Messages == nil {
		return nil, messageIDInvalidErr()
	}
	peer, err := r.checkedDomainPeerFromInputPeer(ctx, userID, req.Peer)
	if err != nil {
		return nil, err
	}
	if peer.Type != domain.PeerTypeUser || peer.ID == 0 || peer.ID == userID {
		return nil, peerIDInvalidErr()
	}
	if hidden, err := r.readDatesHiddenFrom(ctx, peer.ID, userID); err != nil {
		return nil, internalErr()
	} else if hidden {
		return nil, userPrivacyRestrictedErr()
	}
	if hidden, err := r.readDatesHiddenFrom(ctx, userID, peer.ID); err != nil {
		return nil, internalErr()
	} else if hidden && !r.userIsPremium(ctx, userID) {
		return nil, yourPrivacyRestrictedErr()
	}
	now := int(r.clock.Now().Unix())
	date, err := r.deps.Messages.GetOutboxReadDate(ctx, userID, domain.OutboxReadDateRequest{
		OwnerUserID:    userID,
		Peer:           peer,
		ID:             req.MsgID,
		MinMessageDate: now - domain.PMReadDateExpirePeriod,
	})
	if err != nil {
		return nil, messageReadDateErr(err)
	}
	return &tg.OutboxReadDate{Date: date}, nil
}

// applyReadDatesPrivateToUserFull sets userFull.read_dates_private when the
// user hides read dates from the viewer, so clients don't offer the read time
// (Telegram sets it for users with hide_read_marks on). Kept out of the
// per-(viewer,target) cache like the other volatile overlays.
func (r *Router) applyReadDatesPrivateToUserFull(ctx context.Context, viewerUserID int64, u domain.User, full *tg.UserFull) {
	if full == nil || u.Bot || u.ID == viewerUserID {
		return
	}
	hidden, err := r.readDatesHiddenFrom(ctx, u.ID, viewerUserID)
	if err != nil {
		return
	}
	full.ReadDatesPrivate = hidden
}

func isMessageTooOld(err error) bool { return errors.Is(err, domain.ErrMessageTooOld) }
