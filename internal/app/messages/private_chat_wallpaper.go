package messages

import (
	"context"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// GetPrivateChatWallpaper returns userID's side of the private chat with
// peerUserID (userFull.wallpaper / wallpaper_overridden).
func (s *Service) GetPrivateChatWallpaper(ctx context.Context, userID, peerUserID int64) (domain.PrivateChatWallpaperState, error) {
	if s == nil || userID == 0 || peerUserID == 0 {
		return domain.PrivateChatWallpaperState{}, nil
	}
	backend, ok := s.dialogs.(store.PrivateChatWallpaperStore)
	if !ok {
		return domain.PrivateChatWallpaperState{}, nil
	}
	return backend.GetPrivateChatWallpaper(ctx, userID, peerUserID)
}

// SetPrivateChatWallpaper applies messages.setChatWallPaper on a user peer.
//
//   - set: the caller's side gets the wallpaper; with ForBoth (Premium, checked
//     by the RPC edge) the peer's side too, marked overridden so the peer can
//     revert. A messageActionSetChatWallPaper goes to both sides when anything
//     changed: the peer sees an invitation (or, for for_both, the forced
//     wallpaper). FromMessageID reuses the wallpaper of an earlier such
//     message in this chat and marks the new one "same".
//   - remove: only the caller's side is cleared; no service message.
//   - revert: only the caller's side, and only if the peer had overridden it;
//     the caller's previous wallpaper comes back; no service message.
//
// The self chat keeps a wallpaper but never gets a service message.
func (s *Service) SetPrivateChatWallpaper(ctx context.Context, userID int64, req domain.SetPrivateChatWallpaperRequest) (domain.SetPrivateChatWallpaperResult, error) {
	var out domain.SetPrivateChatWallpaperResult
	if s == nil || userID == 0 {
		return out, nil
	}
	if req.OwnerUserID == 0 {
		req.OwnerUserID = userID
	}
	if req.OwnerUserID != userID || req.PeerUserID == 0 {
		return out, domain.ErrMessageIDInvalid
	}
	backend, ok := s.dialogs.(store.PrivateChatWallpaperStore)
	if !ok {
		return out, nil
	}
	selfChat := req.PeerUserID == userID
	var (
		wallpaper *domain.Wallpaper
		same      bool
	)
	switch req.Mode {
	case domain.PrivateChatWallpaperSet:
		if req.FromMessageID != 0 {
			found, err := s.privateChatWallpaperFromMessage(ctx, userID, req.PeerUserID, req.FromMessageID)
			if err != nil {
				return out, err
			}
			if req.Settings != nil {
				found.Settings = *req.Settings
			}
			wallpaper, same = &found, true
		} else {
			wallpaper = domain.CloneWallpaperPtr(req.Wallpaper)
		}
		if wallpaper == nil {
			return out, domain.ErrMessageIDInvalid
		}
		if !selfChat {
			if err := s.ensureCanSend(ctx, userID); err != nil {
				return out, err
			}
			if err := s.ensureCanSendRecipient(ctx, req.PeerUserID); err != nil {
				return out, err
			}
		}
	case domain.PrivateChatWallpaperRemove, domain.PrivateChatWallpaperRevert:
	default:
		return out, domain.ErrMessageIDInvalid
	}
	forBoth := req.Mode == domain.PrivateChatWallpaperSet && req.ForBoth && !selfChat
	peerWritable := forBoth && !req.RecipientBlocked
	update, err := backend.UpdatePrivateChatWallpapers(ctx, userID, req.PeerUserID,
		func(self, peer domain.PrivateChatWallpaperState) (domain.PrivateChatWallpaperState, domain.PrivateChatWallpaperState) {
			return domain.ApplyPrivateChatWallpaper(req.Mode, wallpaper, forBoth, peerWritable, self, peer)
		})
	if err != nil {
		return out, err
	}
	out.Self, out.Peer = update.Self, update.Peer
	out.SelfChanged, out.PeerChanged = update.SelfChanged, update.PeerChanged
	if req.Mode != domain.PrivateChatWallpaperSet || selfChat || (!out.SelfChanged && !out.PeerChanged) || s.messages == nil {
		return out, nil
	}
	action := &domain.MessageChatWallpaperAction{Wallpaper: *wallpaper, Same: same, ForBoth: forBoth}
	send, err := s.SendPrivateText(ctx, userID, domain.SendPrivateTextRequest{
		SenderUserID:     userID,
		RecipientUserID:  req.PeerUserID,
		RandomID:         chatWallpaperServiceMessageRandomID(userID, req.PeerUserID, action, req.Date),
		Media:            chatWallpaperServiceMedia(action),
		Silent:           true,
		Date:             req.Date,
		OriginAuthKeyID:  req.OriginAuthKeyID,
		OriginSessionID:  req.OriginSessionID,
		RecipientBlocked: req.RecipientBlocked,
	})
	if err != nil {
		return out, err
	}
	out.HasMessage = true
	out.Send = send
	return out, nil
}

// privateChatWallpaperFromMessage resolves messages.setChatWallPaper id=: it
// must name a messageActionSetChatWallPaper in the caller's box of this chat.
func (s *Service) privateChatWallpaperFromMessage(ctx context.Context, userID, peerUserID int64, msgID int) (domain.Wallpaper, error) {
	if s.messages == nil || msgID <= 0 || msgID > domain.MaxMessageBoxID {
		return domain.Wallpaper{}, domain.ErrMessageIDInvalid
	}
	list, err := s.messages.GetByIDs(ctx, userID, []int{msgID})
	if err != nil {
		return domain.Wallpaper{}, err
	}
	peer := domain.Peer{Type: domain.PeerTypeUser, ID: peerUserID}
	for _, msg := range list.Messages {
		if msg.ID != msgID || msg.Peer != peer || msg.Media == nil || msg.Media.ServiceAction == nil {
			continue
		}
		action := msg.Media.ServiceAction
		if action.Kind != domain.MessageServiceActionSetChatWallpaper || action.ChatWallpaper == nil {
			continue
		}
		return action.ChatWallpaper.Wallpaper, nil
	}
	return domain.Wallpaper{}, domain.ErrMessageIDInvalid
}

func chatWallpaperServiceMedia(action *domain.MessageChatWallpaperAction) *domain.MessageMedia {
	return &domain.MessageMedia{
		Kind: domain.MessageMediaKindService,
		ServiceAction: &domain.MessageServiceAction{
			Kind:          domain.MessageServiceActionSetChatWallpaper,
			ChatWallpaper: action,
		},
	}
}

func chatWallpaperServiceMessageRandomID(userID, peerUserID int64, action *domain.MessageChatWallpaperAction, date int) int64 {
	var id int64 = 0x57414c4c50415052
	id ^= userID << 21
	id ^= peerUserID << 7
	id ^= int64(date) << 33
	id = id*31 + action.Wallpaper.ID
	id = id*31 + action.Wallpaper.AccessHash
	for _, r := range action.Wallpaper.Slug {
		id = id*31 + int64(r)
	}
	if action.Same {
		id ^= 0x5341
	}
	if action.ForBoth {
		id ^= 0x424f5448
	}
	if id == 0 {
		return 0x57414c01
	}
	return id
}
