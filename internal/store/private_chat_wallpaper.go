package store

import (
	"context"

	"telesrv/internal/domain"
)

// PrivateChatWallpaperStore keeps the per-(owner, peer) wallpaper of private
// chats (messages.setChatWallPaper on a user peer). It is an optional
// DialogStore capability so lightweight DialogStore test doubles do not need
// it.
type PrivateChatWallpaperStore interface {
	// GetPrivateChatWallpaper returns ownerUserID's side of the chat with
	// peerUserID; the zero state when nothing is stored.
	GetPrivateChatWallpaper(ctx context.Context, ownerUserID, peerUserID int64) (domain.PrivateChatWallpaperState, error)
	// UpdatePrivateChatWallpapers loads both sides of the chat, lets mutate
	// rewrite them and persists the sides that changed, atomically with
	// respect to other calls for the same pair. For a self chat
	// (ownerUserID == peerUserID) only self is persisted.
	UpdatePrivateChatWallpapers(ctx context.Context, ownerUserID, peerUserID int64, mutate func(self, peer domain.PrivateChatWallpaperState) (domain.PrivateChatWallpaperState, domain.PrivateChatWallpaperState)) (domain.PrivateChatWallpaperUpdate, error)
}
