package postgres

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

// TestGalleryWallpaperStorePostgres covers migration 20261214300000: the
// archive (insert once, aliases merged), customize (defaults laid out,
// other seeds retired), image/fill rows, hide/edit/order/soft delete and
// reset -- the same behaviour as the memory store. The gallery is global
// state, so the test owns both tables while it runs.
func TestGalleryWallpaperStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	clean := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM gallery_wallpapers`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM gallery_wallpaper_state`)
	}
	clean()
	t.Cleanup(clean)
	s := NewGalleryWallpaperStore(pool)

	seed := func(id int64, slug string, deleted bool, aliases ...string) domain.GalleryWallpaper {
		return domain.GalleryWallpaper{
			ID: id, AccessHash: id * 3, Slug: slug, Kind: domain.GalleryWallpaperSeed,
			SeedData: []byte(`{"id":1,"slug":"x"}`), Aliases: aliases, Pattern: true,
			Settings: domain.WallpaperSettings{HasBackgroundColor: true, BackgroundColor: 0x112233, HasIntensity: true, Intensity: 50},
			Position: int(id % 100), Deleted: deleted,
		}
	}
	entries := []domain.GalleryWallpaper{seed(9101, "pat", false), seed(9102, "pat", false), seed(9103, "old", false), seed(9190, "theme-wp", true, "theme-a")}
	n, err := s.ArchiveSeedWallpapers(ctx, entries)
	if err != nil || n != 4 {
		t.Fatalf("archive = %d %v, want 4", n, err)
	}
	entries[3].Aliases = []string{"theme-b", "theme-a"}
	if n, err = s.ArchiveSeedWallpapers(ctx, entries); err != nil || n != 0 {
		t.Fatalf("re-archive = %d %v, want 0", n, err)
	}
	snap, err := s.ListGalleryWallpapers(ctx)
	if err != nil || snap.Customized || len(snap.Wallpapers) != 4 {
		t.Fatalf("list = %+v %v", snap, err)
	}
	byID := func(snap domain.GalleryWallpaperSnapshot, id int64) domain.GalleryWallpaper {
		for _, wp := range snap.Wallpapers {
			if wp.ID == id {
				return wp
			}
		}
		t.Fatalf("row %d missing", id)
		return domain.GalleryWallpaper{}
	}
	theme := byID(snap, 9190)
	if !theme.Deleted || len(theme.Aliases) != 2 || theme.Aliases[0] != "theme-a" || theme.Aliases[1] != "theme-b" {
		t.Fatalf("theme row = %+v", theme)
	}
	if wp := byID(snap, 9101); len(wp.SeedData) == 0 || wp.Settings.Intensity != 50 || !wp.Pattern {
		t.Fatalf("seed row = %+v", wp)
	}

	// Customize with a layout that drops 9103: it is retired, 9102 first.
	layout := []domain.GalleryWallpaper{seed(9102, "pat", false), seed(9101, "pat", false)}
	layout[0].Dark = true
	switched, err := s.CustomizeGalleryWallpapers(ctx, layout)
	if err != nil || !switched {
		t.Fatalf("customize = %v %v", switched, err)
	}
	if switched, err = s.CustomizeGalleryWallpapers(ctx, layout); err != nil || switched {
		t.Fatalf("second customize = %v %v, want no-op", switched, err)
	}
	snap, _ = s.ListGalleryWallpapers(ctx)
	if !snap.Customized {
		t.Fatal("not customized")
	}
	listed := snap.Listed()
	if len(listed) != 2 || listed[0].ID != 9102 || listed[1].ID != 9101 || !listed[0].Dark {
		t.Fatalf("listed = %+v", listed)
	}
	if !byID(snap, 9103).Deleted {
		t.Fatal("seed outside the layout not retired")
	}

	doc := domain.Document{ID: 445566, AccessHash: 7, MimeType: "image/jpeg", Size: 99, DCID: 2,
		Thumbs: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "m", W: 10, H: 20, Size: 5}}}
	img, err := s.CreateGalleryWallpaper(ctx, domain.GalleryWallpaper{ID: 9201, AccessHash: 1, Slug: "img-slug", Kind: domain.GalleryWallpaperImage, Document: &doc, Position: -1})
	if err != nil || img.Document == nil || img.Document.ID != doc.ID {
		t.Fatalf("create image = %+v %v", img, err)
	}
	if _, err := s.CreateGalleryWallpaper(ctx, domain.GalleryWallpaper{ID: 9201, AccessHash: 1, Kind: domain.GalleryWallpaperFill}); !errors.Is(err, domain.ErrWallpaperConflict) {
		t.Fatalf("duplicate id: err = %v", err)
	}
	if _, err := s.CreateGalleryWallpaper(ctx, domain.GalleryWallpaper{ID: 9202, Kind: domain.GalleryWallpaperImage}); !errors.Is(err, domain.ErrGalleryWallpaperInvalid) {
		t.Fatalf("image without document: err = %v", err)
	}
	fill, err := s.CreateGalleryWallpaper(ctx, domain.GalleryWallpaper{ID: 9203, AccessHash: 2, Kind: domain.GalleryWallpaperFill, Position: -2, Dark: true,
		Settings: domain.WallpaperSettings{HasBackgroundColor: true, BackgroundColor: 0}})
	if err != nil {
		t.Fatalf("create fill: %v", err)
	}

	if ok, err := s.SetGalleryWallpaperHidden(ctx, 9101, true); err != nil || !ok {
		t.Fatalf("hide = %v %v", ok, err)
	}
	edit := domain.GalleryWallpaperEdit{Dark: true, Settings: domain.WallpaperSettings{HasBackgroundColor: true, BackgroundColor: 0xabcdef, HasIntensity: true, Intensity: -30}}
	if ok, err := s.UpdateGalleryWallpaper(ctx, 9102, edit); err != nil || !ok {
		t.Fatalf("edit = %v %v", ok, err)
	}
	if err := s.SetGalleryWallpaperOrder(ctx, []int64{9102, 9201, 9203, 9101}); err != nil {
		t.Fatalf("order: %v", err)
	}
	if err := s.SetGalleryWallpaperOrder(ctx, []int64{9102, 9103}); !errors.Is(err, domain.ErrGalleryWallpaperNotFound) {
		t.Fatalf("order with a deleted id: err = %v", err)
	}
	if err := s.SetGalleryWallpaperOrder(ctx, []int64{9102, 9102}); !errors.Is(err, domain.ErrGalleryWallpaperInvalid) {
		t.Fatalf("order with a repeat: err = %v", err)
	}
	snap, _ = s.ListGalleryWallpapers(ctx)
	listed = snap.Listed()
	if len(listed) != 3 || listed[0].ID != 9102 || listed[1].ID != 9201 || listed[2].ID != fill.ID {
		t.Fatalf("listed after hide+order = %+v", listed)
	}
	if listed[0].Settings.BackgroundColor != 0xabcdef || listed[0].Settings.Intensity != -30 || !listed[0].Dark {
		t.Fatalf("edited row = %+v", listed[0])
	}
	if got := listed[2]; !got.Settings.HasBackgroundColor || got.Settings.BackgroundColor != 0 || got.Document != nil {
		t.Fatalf("fill row (black) = %+v", got)
	}

	if ok, err := s.DeleteGalleryWallpaper(ctx, 9201); err != nil || !ok {
		t.Fatalf("delete = %v %v", ok, err)
	}
	if ok, _ := s.DeleteGalleryWallpaper(ctx, 9201); ok {
		t.Fatal("second delete reported a change")
	}
	if ok, _ := s.SetGalleryWallpaperHidden(ctx, 9201, false); ok {
		t.Fatal("deleted row can be shown")
	}

	if err := s.ResetGalleryWallpapers(ctx); err != nil {
		t.Fatalf("reset: %v", err)
	}
	snap, _ = s.ListGalleryWallpapers(ctx)
	if snap.Customized {
		t.Fatal("customized after reset")
	}
	if !byID(snap, 9203).Deleted || !byID(snap, 9201).Deleted || byID(snap, 9102).Deleted {
		t.Fatalf("reset must soft-delete operator rows only: %+v", snap.Wallpapers)
	}
	if switched, err := s.CustomizeGalleryWallpapers(ctx, layout); err != nil || !switched {
		t.Fatalf("customize after reset = %v %v", switched, err)
	}
	snap, _ = s.ListGalleryWallpapers(ctx)
	listed = snap.Listed()
	if len(listed) != 2 || listed[0].ID != 9102 || listed[1].ID != 9101 || listed[0].Settings.Intensity != 50 {
		t.Fatalf("listed after reset+customize = %+v", listed)
	}
}
