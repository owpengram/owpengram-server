package postgres

import (
	"context"
	"strconv"
	"sync"
	"testing"

	"telesrv/internal/domain"
)

func TestDialogStorePrivateChatWallpaperRoundTrip(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix, err := strconv.ParseInt(randomSuffix(t), 16, 64)
	if err != nil {
		t.Fatalf("suffix: %v", err)
	}
	alice := int64(8_100_000_000) + suffix*10
	bob := alice + 1
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM private_chat_wallpapers WHERE user_id = ANY($1::bigint[])`, []int64{alice, bob})
	})
	s := NewDialogStore(pool)
	own := &domain.Wallpaper{ID: 11, AccessHash: 12, Slug: "own", Pattern: true,
		Settings: domain.WallpaperSettings{HasIntensity: true, Intensity: -40, HasBackgroundColor: true, BackgroundColor: 0}}
	forced := &domain.Wallpaper{ID: 21, NoFile: true,
		Settings: domain.WallpaperSettings{HasBackgroundColor: true, BackgroundColor: 0x00aa00, HasRotation: true, Rotation: 45}}
	apply := func(mode domain.PrivateChatWallpaperMode, wp *domain.Wallpaper, forBoth bool, owner, peer int64) domain.PrivateChatWallpaperUpdate {
		t.Helper()
		out, err := s.UpdatePrivateChatWallpapers(ctx, owner, peer, func(self, other domain.PrivateChatWallpaperState) (domain.PrivateChatWallpaperState, domain.PrivateChatWallpaperState) {
			return domain.ApplyPrivateChatWallpaper(mode, wp, forBoth, forBoth && owner != peer, self, other)
		})
		if err != nil {
			t.Fatalf("update %s: %v", mode, err)
		}
		return out
	}

	if got, err := s.GetPrivateChatWallpaper(ctx, alice, bob); err != nil || !got.IsZero() {
		t.Fatalf("initial state = %#v err=%v, want zero", got, err)
	}
	if got := apply(domain.PrivateChatWallpaperSet, own, false, bob, alice); !got.SelfChanged || got.PeerChanged {
		t.Fatalf("bob own set = %#v", got)
	}
	got := apply(domain.PrivateChatWallpaperSet, forced, true, alice, bob)
	if !got.SelfChanged || !got.PeerChanged {
		t.Fatalf("alice for_both = %#v", got)
	}
	bobState, err := NewDialogStore(pool).GetPrivateChatWallpaper(ctx, bob, alice)
	if err != nil {
		t.Fatalf("get bob: %v", err)
	}
	if !domain.WallpaperEqual(bobState.Wallpaper, forced) || !bobState.Overridden || !domain.WallpaperEqual(bobState.Previous, own) {
		t.Fatalf("bob after for_both = %#v, want forced over own", bobState)
	}
	aliceState, _ := s.GetPrivateChatWallpaper(ctx, alice, bob)
	if !domain.WallpaperEqual(aliceState.Wallpaper, forced) || aliceState.Overridden || aliceState.Previous != nil {
		t.Fatalf("alice after for_both = %#v", aliceState)
	}

	if got := apply(domain.PrivateChatWallpaperRevert, nil, false, bob, alice); !got.SelfChanged || got.PeerChanged {
		t.Fatalf("bob revert = %#v", got)
	}
	bobState, _ = s.GetPrivateChatWallpaper(ctx, bob, alice)
	if !domain.WallpaperEqual(bobState.Wallpaper, own) || bobState.Overridden || bobState.Previous != nil {
		t.Fatalf("bob after revert = %#v, want own restored", bobState)
	}
	if got := apply(domain.PrivateChatWallpaperRevert, nil, false, bob, alice); got.SelfChanged {
		t.Fatalf("second revert changed state: %#v", got)
	}

	apply(domain.PrivateChatWallpaperRemove, nil, false, bob, alice)
	apply(domain.PrivateChatWallpaperRemove, nil, false, alice, bob)
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM private_chat_wallpapers WHERE user_id = ANY($1::bigint[])`, []int64{alice, bob}).Scan(&rows); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if rows != 0 {
		t.Fatalf("rows after remove = %d, want 0", rows)
	}

	// Self chat keeps exactly one row.
	if got := apply(domain.PrivateChatWallpaperSet, own, true, alice, alice); !got.SelfChanged || got.PeerChanged || !got.Peer.Equal(got.Self) {
		t.Fatalf("self chat = %#v", got)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM private_chat_wallpapers WHERE user_id = $1`, alice).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("self chat rows = %d err=%v, want 1", rows, err)
	}
	apply(domain.PrivateChatWallpaperRemove, nil, false, alice, alice)
}

// Both sides forcing a wallpaper on each other at once must serialize: every
// call sees the other's committed row, so no override is lost or deadlocks.
func TestDialogStorePrivateChatWallpaperConcurrentForBoth(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix, err := strconv.ParseInt(randomSuffix(t), 16, 64)
	if err != nil {
		t.Fatalf("suffix: %v", err)
	}
	alice := int64(8_200_000_000) + suffix*10
	bob := alice + 1
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM private_chat_wallpapers WHERE user_id = ANY($1::bigint[])`, []int64{alice, bob})
	})
	s := NewDialogStore(pool)
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 10; i++ {
		for _, pair := range [][2]int64{{alice, bob}, {bob, alice}} {
			wg.Add(1)
			go func(owner, peer int64, id int64) {
				defer wg.Done()
				wp := &domain.Wallpaper{ID: id, NoFile: true}
				_, err := s.UpdatePrivateChatWallpapers(ctx, owner, peer, func(self, other domain.PrivateChatWallpaperState) (domain.PrivateChatWallpaperState, domain.PrivateChatWallpaperState) {
					return domain.ApplyPrivateChatWallpaper(domain.PrivateChatWallpaperSet, wp, true, true, self, other)
				})
				errs <- err
			}(pair[0], pair[1], owner64(pair[0])*100+int64(i))
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent update: %v", err)
		}
	}
	a, _ := s.GetPrivateChatWallpaper(ctx, alice, bob)
	b, _ := s.GetPrivateChatWallpaper(ctx, bob, alice)
	if !domain.WallpaperEqual(a.Wallpaper, b.Wallpaper) {
		t.Fatalf("sides diverged after serialized for_both: alice=%#v bob=%#v", a.Wallpaper, b.Wallpaper)
	}
	if a.Overridden == b.Overridden {
		t.Fatalf("exactly one side must be overridden by the last writer: alice=%v bob=%v", a.Overridden, b.Overridden)
	}
}

func owner64(v int64) int64 { return v % 1000 }
