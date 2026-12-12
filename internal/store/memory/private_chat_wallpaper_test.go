package memory

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

func TestDialogStorePrivateChatWallpaperPairUpdate(t *testing.T) {
	ctx := context.Background()
	s := NewDialogStore()
	own := &domain.Wallpaper{ID: 1, NoFile: true}
	forced := &domain.Wallpaper{ID: 2, NoFile: true}
	apply := func(mode domain.PrivateChatWallpaperMode, wp *domain.Wallpaper, forBoth bool, owner, peer int64) domain.PrivateChatWallpaperUpdate {
		t.Helper()
		out, err := s.UpdatePrivateChatWallpapers(ctx, owner, peer, func(self, other domain.PrivateChatWallpaperState) (domain.PrivateChatWallpaperState, domain.PrivateChatWallpaperState) {
			return domain.ApplyPrivateChatWallpaper(mode, wp, forBoth, forBoth && owner != peer, self, other)
		})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		return out
	}

	if got := apply(domain.PrivateChatWallpaperSet, own, false, 20, 10); !got.SelfChanged || got.PeerChanged {
		t.Fatalf("bob own set = %#v", got)
	}
	got := apply(domain.PrivateChatWallpaperSet, forced, true, 10, 20)
	if !got.SelfChanged || !got.PeerChanged || !got.Peer.Overridden {
		t.Fatalf("alice for_both = %#v", got)
	}
	bob, _ := s.GetPrivateChatWallpaper(ctx, 20, 10)
	if !domain.WallpaperEqual(bob.Wallpaper, forced) || !bob.Overridden || !domain.WallpaperEqual(bob.Previous, own) {
		t.Fatalf("stored bob = %#v", bob)
	}
	// Mutating the returned state must not leak into the store.
	bob.Wallpaper.ID = 99
	if again, _ := s.GetPrivateChatWallpaper(ctx, 20, 10); again.Wallpaper.ID != forced.ID {
		t.Fatalf("store aliases returned state")
	}
	if got := apply(domain.PrivateChatWallpaperRevert, nil, false, 20, 10); !got.SelfChanged || got.PeerChanged {
		t.Fatalf("bob revert = %#v", got)
	}
	if got := apply(domain.PrivateChatWallpaperRevert, nil, false, 20, 10); got.SelfChanged {
		t.Fatalf("second revert changed state: %#v", got)
	}
	apply(domain.PrivateChatWallpaperRemove, nil, false, 20, 10)
	apply(domain.PrivateChatWallpaperRemove, nil, false, 10, 20)
	if len(s.wallpapers) != 0 {
		t.Fatalf("empty states kept rows: %#v", s.wallpapers)
	}

	// Self chat: one row, peer mirrors self.
	got = apply(domain.PrivateChatWallpaperSet, own, true, 10, 10)
	if !got.SelfChanged || got.PeerChanged || !got.Peer.Equal(got.Self) || got.Self.Overridden {
		t.Fatalf("self chat = %#v", got)
	}
}
