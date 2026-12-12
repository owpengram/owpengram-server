package postgres

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
)

func randomPositiveID(t *testing.T) int64 {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return int64(binary.BigEndian.Uint64(b[:])&0x3fffffffffffffff) + 1
}

// TestUserWallpaperStorePostgres covers migration 20261212200200: upload
// rows with their document snapshot, retry de-duplication, id/slug
// uniqueness, and the per-user saved list (order, settings, unsave, reset,
// cascade) -- the same behaviour as the memory store.
func TestUserWallpaperStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := NewUserWallpaperStore(pool)
	suffix := randomSuffix(t)
	alice, bob := randomPositiveID(t), randomPositiveID(t)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM user_wallpaper_saves WHERE user_id = ANY($1::bigint[])`, []int64{alice, bob})
		_, _ = pool.Exec(context.Background(), `DELETE FROM user_wallpapers WHERE owner_user_id = ANY($1::bigint[])`, []int64{alice, bob})
	})

	doc := domain.Document{
		ID: randomPositiveID(t), AccessHash: 77, MimeType: "image/jpeg", Size: 4321, DCID: 2, Date: 1700000000,
		FileReference: []byte{9, 8, 7},
		Attributes: []domain.DocumentAttribute{
			{Kind: domain.DocAttrImageSize, W: 1440, H: 2960},
			{Kind: domain.DocAttrFilename, FileName: "wallpaper.jpg"},
		},
		Thumbs:      []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "m", W: 155, H: 320, Size: 999}},
		OwnerUserID: alice,
	}
	first := domain.UserWallpaper{
		ID: randomPositiveID(t), AccessHash: 5, Slug: "pg-wp-a-" + suffix, OwnerUserID: alice,
		Document: doc, Settings: domain.WallpaperSettings{Blur: true, HasIntensity: true, Intensity: 0}, CreatedAt: 1700000001,
	}
	created, err := s.CreateUserWallpaper(ctx, first)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID != first.ID {
		t.Fatalf("created id = %d, want %d", created.ID, first.ID)
	}

	got, ok, err := s.GetUserWallpaper(ctx, first.ID)
	if err != nil || !ok {
		t.Fatalf("get by id = %v %v", ok, err)
	}
	if got.Slug != first.Slug || got.AccessHash != 5 || got.OwnerUserID != alice || got.ForChat || got.CreatedAt != 1700000001 ||
		got.Document.ID != doc.ID || len(got.Document.Thumbs) != 1 || got.Document.Thumbs[0].Type != "m" ||
		len(got.Document.Attributes) != 2 || !got.Settings.Blur || !got.Settings.HasIntensity {
		t.Fatalf("round trip = %+v", got)
	}
	if bySlug, ok, err := s.GetUserWallpaperBySlug(ctx, first.Slug); err != nil || !ok || bySlug.ID != first.ID {
		t.Fatalf("get by slug = %+v %v %v", bySlug, ok, err)
	}
	if _, ok, err := s.GetUserWallpaperBySlug(ctx, "missing-"+suffix); ok || err != nil {
		t.Fatalf("missing slug = %v %v", ok, err)
	}

	// A retried upload (same owner + document, fresh random id/slug) returns
	// the stored row.
	retry := first
	retry.ID = randomPositiveID(t)
	retry.Slug = "pg-wp-retry-" + suffix
	if again, err := s.CreateUserWallpaper(ctx, retry); err != nil || again.ID != first.ID || again.Slug != first.Slug {
		t.Fatalf("retry = %+v %v, want the first row", again, err)
	}
	// Another document with a taken slug or id conflicts.
	dupSlug := first
	dupSlug.ID = randomPositiveID(t)
	dupSlug.Document.ID = randomPositiveID(t)
	if _, err := s.CreateUserWallpaper(ctx, dupSlug); !errors.Is(err, domain.ErrWallpaperConflict) {
		t.Fatalf("dup slug err = %v, want ErrWallpaperConflict", err)
	}
	dupID := first
	dupID.Slug = "pg-wp-dupid-" + suffix
	dupID.Document.ID = randomPositiveID(t)
	if _, err := s.CreateUserWallpaper(ctx, dupID); !errors.Is(err, domain.ErrWallpaperConflict) {
		t.Fatalf("dup id err = %v, want ErrWallpaperConflict", err)
	}

	second := domain.UserWallpaper{
		ID: randomPositiveID(t), AccessHash: 6, Slug: "pg-wp-b-" + suffix, OwnerUserID: alice, ForChat: true,
		Document: domain.Document{ID: randomPositiveID(t), AccessHash: 1, MimeType: "image/jpeg"},
	}
	if _, err := s.CreateUserWallpaper(ctx, second); err != nil {
		t.Fatalf("create second: %v", err)
	}

	// Saved list: newest first, per-user settings, upsert moves to the top.
	if err := s.SaveUserWallpaper(ctx, bob, first.ID, domain.WallpaperSettings{Motion: true}); err != nil {
		t.Fatalf("save first: %v", err)
	}
	if err := s.SaveUserWallpaper(ctx, bob, second.ID, domain.WallpaperSettings{}); err != nil {
		t.Fatalf("save second: %v", err)
	}
	list, err := s.ListSavedUserWallpapers(ctx, bob)
	if err != nil || len(list) != 2 || list[0].Wallpaper.ID != second.ID || list[1].Wallpaper.ID != first.ID {
		t.Fatalf("list = %+v %v, want [second first]", list, err)
	}
	if !list[1].Settings.Motion || list[1].Settings.Blur || !list[1].Wallpaper.Settings.Blur || !list[0].Settings.Empty() {
		t.Fatalf("saved settings = %+v / %+v", list[0].Settings, list[1].Settings)
	}
	if err := s.SaveUserWallpaper(ctx, bob, first.ID, domain.WallpaperSettings{}); err != nil {
		t.Fatalf("re-save first: %v", err)
	}
	if list, _ = s.ListSavedUserWallpapers(ctx, bob); len(list) != 2 || list[0].Wallpaper.ID != first.ID || !list[0].Settings.Empty() {
		t.Fatalf("after re-save = %+v, want first on top with new settings", list)
	}
	if err := s.SaveUserWallpaper(ctx, bob, randomPositiveID(t), domain.WallpaperSettings{}); !errors.Is(err, domain.ErrWallpaperNotFound) {
		t.Fatalf("save unknown err = %v, want ErrWallpaperNotFound", err)
	}
	if err := s.UnsaveUserWallpaper(ctx, bob, first.ID); err != nil {
		t.Fatalf("unsave: %v", err)
	}
	if list, _ = s.ListSavedUserWallpapers(ctx, bob); len(list) != 1 || list[0].Wallpaper.ID != second.ID {
		t.Fatalf("after unsave = %+v", list)
	}
	if err := s.SaveUserWallpaper(ctx, alice, first.ID, domain.WallpaperSettings{}); err != nil {
		t.Fatalf("alice save: %v", err)
	}
	if err := s.ResetSavedUserWallpapers(ctx, bob); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if list, _ = s.ListSavedUserWallpapers(ctx, bob); len(list) != 0 {
		t.Fatalf("after reset = %+v", list)
	}
	if list, _ = s.ListSavedUserWallpapers(ctx, alice); len(list) != 1 {
		t.Fatalf("bob's reset touched alice: %+v", list)
	}

	// Deleting a bot account purges its saved list (and every other purge
	// statement still names a real table).
	if err := s.SaveUserWallpaper(ctx, bob, second.ID, domain.WallpaperSettings{}); err != nil {
		t.Fatalf("bob save before purge: %v", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := purgeDeletedBotPrivateState(ctx, tx, bob, time.Now().UTC()); err != nil {
		t.Fatalf("purge deleted account state: %v", err)
	}
	var saves int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM user_wallpaper_saves WHERE user_id = $1`, bob).Scan(&saves); err != nil || saves != 0 {
		t.Fatalf("saves after purge = %d %v, want 0", saves, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback: %v", err)
	}

	// Deleting a wallpaper drops it from every list.
	if _, err := pool.Exec(ctx, `DELETE FROM user_wallpapers WHERE id = $1`, first.ID); err != nil {
		t.Fatalf("delete wallpaper: %v", err)
	}
	if list, _ = s.ListSavedUserWallpapers(ctx, alice); len(list) != 0 {
		t.Fatalf("saves survived the wallpaper: %+v", list)
	}
}
