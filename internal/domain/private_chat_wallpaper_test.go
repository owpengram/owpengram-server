package domain

import "testing"

func TestApplyPrivateChatWallpaperStateMachine(t *testing.T) {
	own := &Wallpaper{ID: 1, NoFile: true}
	forced := &Wallpaper{ID: 2, NoFile: true}
	forced2 := &Wallpaper{ID: 3, NoFile: true}

	// Plain set touches only the caller.
	self, peer := ApplyPrivateChatWallpaper(PrivateChatWallpaperSet, own, false, false, PrivateChatWallpaperState{}, PrivateChatWallpaperState{Wallpaper: forced})
	if !WallpaperEqual(self.Wallpaper, own) || self.Overridden || self.Previous != nil {
		t.Fatalf("plain set self = %#v", self)
	}
	if !WallpaperEqual(peer.Wallpaper, forced) || peer.Overridden {
		t.Fatalf("plain set peer = %#v, want untouched", peer)
	}

	// for_both overrides the peer and remembers its own wallpaper once.
	peer = PrivateChatWallpaperState{Wallpaper: own}
	_, peer = ApplyPrivateChatWallpaper(PrivateChatWallpaperSet, forced, true, true, PrivateChatWallpaperState{}, peer)
	if !WallpaperEqual(peer.Wallpaper, forced) || !peer.Overridden || !WallpaperEqual(peer.Previous, own) {
		t.Fatalf("for_both peer = %#v", peer)
	}
	_, peer = ApplyPrivateChatWallpaper(PrivateChatWallpaperSet, forced2, true, true, PrivateChatWallpaperState{}, peer)
	if !WallpaperEqual(peer.Wallpaper, forced2) || !WallpaperEqual(peer.Previous, own) {
		t.Fatalf("second for_both peer = %#v, want previous kept", peer)
	}

	// for_both on an unwritable peer (blocked) leaves it alone.
	_, blocked := ApplyPrivateChatWallpaper(PrivateChatWallpaperSet, forced, true, false, PrivateChatWallpaperState{}, PrivateChatWallpaperState{})
	if !blocked.IsZero() {
		t.Fatalf("blocked peer = %#v, want zero", blocked)
	}

	// Revert restores the previous wallpaper, only when overridden.
	reverted, _ := ApplyPrivateChatWallpaper(PrivateChatWallpaperRevert, nil, false, false, peer, PrivateChatWallpaperState{})
	if !WallpaperEqual(reverted.Wallpaper, own) || reverted.Overridden || reverted.Previous != nil {
		t.Fatalf("revert = %#v", reverted)
	}
	same, _ := ApplyPrivateChatWallpaper(PrivateChatWallpaperRevert, nil, false, false, reverted, PrivateChatWallpaperState{})
	if !same.Equal(reverted) {
		t.Fatalf("revert without override changed state: %#v", same)
	}

	// Remove clears the caller only, including a pending override.
	removed, untouched := ApplyPrivateChatWallpaper(PrivateChatWallpaperRemove, nil, true, true, peer, PrivateChatWallpaperState{Wallpaper: own})
	if !removed.IsZero() || !WallpaperEqual(untouched.Wallpaper, own) {
		t.Fatalf("remove self=%#v peer=%#v", removed, untouched)
	}

	// The caller's own set drops an override forced on them.
	replaced, _ := ApplyPrivateChatWallpaper(PrivateChatWallpaperSet, own, false, false, peer, PrivateChatWallpaperState{})
	if replaced.Overridden || replaced.Previous != nil {
		t.Fatalf("own set over override = %#v", replaced)
	}

	// Results are detached from the input wallpaper.
	in := &Wallpaper{ID: 9}
	detached, _ := ApplyPrivateChatWallpaper(PrivateChatWallpaperSet, in, false, false, PrivateChatWallpaperState{}, PrivateChatWallpaperState{})
	in.ID = 10
	if detached.Wallpaper.ID != 9 {
		t.Fatalf("state aliases the input wallpaper")
	}
}
