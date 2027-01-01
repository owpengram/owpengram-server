package rpc

import (
	"context"
	"errors"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// setPrivateChatWallpaper is messages.setChatWallPaper on a user peer. The
// mode follows the official client contract:
//
//   - revert flag: undo the other side's for_both override on our side;
//   - id: apply the wallpaper of an earlier messageActionSetChatWallPaper
//     (settings may customise it), answered with a "same" service message;
//   - wallpaper: install it for us (for_both: for both, Premium only);
//   - neither: remove our wallpaper (tdesktop's "reset", and what it sends
//     before every chat theme change).
//
// The reply carries the service message (if any) and an updatePeerWallpaper
// with the caller's resulting side; the caller's other sessions and, for
// for_both, the peer get updatePeerWallpaper pushed as well, because Android
// only learns about a forced or reverted wallpaper from that update.
func (r *Router) setPrivateChatWallpaper(ctx context.Context, userID, peerUserID int64, req *tg.MessagesSetChatWallPaperRequest, wallpaper *domain.Wallpaper) (tg.UpdatesClass, error) {
	svc, ok := r.deps.Messages.(PrivateChatWallpaperService)
	if !ok || r.deps.Messages == nil {
		return tgEmptyUpdates(int(r.clock.Now().Unix())), nil
	}
	now := int(r.clock.Now().Unix())
	sessionID, _ := SessionIDFrom(ctx)
	call := domain.SetPrivateChatWallpaperRequest{
		OwnerUserID:     userID,
		PeerUserID:      peerUserID,
		Date:            now,
		OriginAuthKeyID: rawAuthKeyIDForOrigin(ctx),
		OriginSessionID: sessionID,
	}
	msgID, hasMsgID := req.GetID()
	switch {
	case req.Revert:
		call.Mode = domain.PrivateChatWallpaperRevert
	case hasMsgID && msgID != 0:
		call.Mode = domain.PrivateChatWallpaperSet
		call.FromMessageID = msgID
		if settings, ok := req.GetSettings(); ok {
			converted := domainWallpaperSettings(settings)
			call.Settings = &converted
		}
	case wallpaper != nil:
		call.Mode = domain.PrivateChatWallpaperSet
		call.Wallpaper = wallpaper
	default:
		call.Mode = domain.PrivateChatWallpaperRemove
	}
	if call.Mode == domain.PrivateChatWallpaperSet && req.ForBoth && peerUserID != userID {
		if !r.userIsPremium(ctx, userID) {
			return nil, premiumAccountRequiredErr()
		}
		call.ForBoth = true
	}
	if call.Mode == domain.PrivateChatWallpaperSet {
		blocked, err := r.peerBlocksUser(ctx, userID, peerUserID)
		if err != nil {
			return nil, err
		}
		call.RecipientBlocked = blocked
	}
	res, err := svc.SetPrivateChatWallpaper(ctx, userID, call)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrMessageIDInvalid) && call.FromMessageID != 0:
			return nil, messageIDInvalidErr()
		case errors.Is(err, domain.ErrMessageIDInvalid):
			return nil, peerIDInvalidErr()
		default:
			return nil, messageSendErr(err)
		}
	}
	callerPeer := domain.Peer{Type: domain.PeerTypeUser, ID: userID}
	if res.SelfChanged {
		r.invalidateRPCProjectionForPeer(userID, domain.Peer{Type: domain.PeerTypeUser, ID: peerUserID})
		r.invalidatePresenceCandidateCache(userID, peerUserID)
		r.pushUserUpdates(ctx, userID, &tg.Updates{
			Updates: []tg.UpdateClass{tgUpdatePrivatePeerWallpaper(peerUserID, res.Self)},
			Users:   r.tgUsersForIDs(ctx, userID, []int64{peerUserID}),
			Chats:   []tg.ChatClass{},
			Date:    now,
		})
	}
	if res.PeerChanged && peerUserID != userID {
		r.invalidateRPCProjectionForPeer(peerUserID, callerPeer)
		r.invalidatePresenceCandidateCache(userID, peerUserID)
		r.pushUserUpdates(ctx, peerUserID, &tg.Updates{
			Updates: []tg.UpdateClass{tgUpdatePrivatePeerWallpaper(userID, res.Peer)},
			Users:   r.tgUsersForIDs(ctx, peerUserID, []int64{userID}),
			Chats:   []tg.ChatClass{},
			Date:    now,
		})
	}
	var updates *tg.Updates
	if res.HasMessage && res.Send.SenderMessage.ID != 0 {
		updates = tgPrivateMessageUpdates(
			res.Send.SenderEvent,
			res.Send.SenderMessage,
			0,
			false,
			r.usersForMessageUpdate(ctx, userID, res.Send.SenderMessage),
			[]tg.ChatClass{},
		)
	} else {
		updates = &tg.Updates{
			Updates: []tg.UpdateClass{},
			Users:   r.tgUsersForIDs(ctx, userID, []int64{peerUserID}),
			Chats:   []tg.ChatClass{},
			Date:    now,
		}
	}
	if updates.Users == nil {
		updates.Users = []tg.UserClass{}
	}
	updates.Updates = append(updates.Updates, tgUpdatePrivatePeerWallpaper(peerUserID, res.Self))
	return updates, nil
}

// fillUserFullWallpaper projects the viewer's side of the private chat with
// peerUserID onto userFull.wallpaper / wallpaper_overridden.
func (r *Router) fillUserFullWallpaper(ctx context.Context, viewerUserID, peerUserID int64, full *tg.UserFull) error {
	svc, ok := r.deps.Messages.(PrivateChatWallpaperService)
	if !ok || r.deps.Messages == nil {
		return nil
	}
	state, err := svc.GetPrivateChatWallpaper(ctx, viewerUserID, peerUserID)
	if err != nil {
		return internalErr()
	}
	if wp := tgWallpaper(state.Wallpaper); wp != nil {
		full.SetWallpaper(wp)
		if state.Overridden {
			full.SetWallpaperOverridden(true)
		}
	}
	return nil
}
