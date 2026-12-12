package memory

import (
	"context"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

var _ store.PrivateChatWallpaperStore = (*DialogStore)(nil)

type privateChatWallpaperKey struct {
	ownerUserID int64
	peerUserID  int64
}

// GetPrivateChatWallpaper implements store.PrivateChatWallpaperStore.
func (s *DialogStore) GetPrivateChatWallpaper(_ context.Context, ownerUserID, peerUserID int64) (domain.PrivateChatWallpaperState, error) {
	if ownerUserID == 0 || peerUserID == 0 {
		return domain.PrivateChatWallpaperState{}, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.wallpapers[privateChatWallpaperKey{ownerUserID, peerUserID}].Clone(), nil
}

// UpdatePrivateChatWallpapers implements store.PrivateChatWallpaperStore.
func (s *DialogStore) UpdatePrivateChatWallpapers(_ context.Context, ownerUserID, peerUserID int64, mutate func(self, peer domain.PrivateChatWallpaperState) (domain.PrivateChatWallpaperState, domain.PrivateChatWallpaperState)) (domain.PrivateChatWallpaperUpdate, error) {
	if ownerUserID == 0 || peerUserID == 0 || mutate == nil {
		return domain.PrivateChatWallpaperUpdate{}, nil
	}
	selfKey := privateChatWallpaperKey{ownerUserID, peerUserID}
	peerKey := privateChatWallpaperKey{peerUserID, ownerUserID}
	selfChat := ownerUserID == peerUserID
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wallpapers == nil {
		s.wallpapers = make(map[privateChatWallpaperKey]domain.PrivateChatWallpaperState)
	}
	oldSelf := s.wallpapers[selfKey].Clone()
	oldPeer := s.wallpapers[peerKey].Clone()
	newSelf, newPeer := mutate(oldSelf.Clone(), oldPeer.Clone())
	out := domain.PrivateChatWallpaperUpdate{Self: newSelf.Clone(), Peer: oldPeer}
	if !newSelf.Equal(oldSelf) {
		out.SelfChanged = true
		s.putPrivateChatWallpaperLocked(selfKey, newSelf)
	}
	if selfChat {
		out.Peer = out.Self
		return out, nil
	}
	out.Peer = newPeer.Clone()
	if !newPeer.Equal(oldPeer) {
		out.PeerChanged = true
		s.putPrivateChatWallpaperLocked(peerKey, newPeer)
	}
	return out, nil
}

func (s *DialogStore) putPrivateChatWallpaperLocked(key privateChatWallpaperKey, state domain.PrivateChatWallpaperState) {
	if state.IsZero() {
		delete(s.wallpapers, key)
		return
	}
	s.wallpapers[key] = state.Clone()
}
