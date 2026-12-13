package wallpapers

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/seed/appearance"
	"telesrv/internal/store/memory"
)

func testWallpaper(id int64, slug string, pattern bool) appearance.Wallpaper {
	wp := appearance.Wallpaper{
		ID: id, AccessHash: id * 7, Type: 0, Default: true, Pattern: pattern, Slug: slug,
		Settings: appearance.WallpaperSettings{BackgroundColor: 0x112233, SecondBackgroundColor: 0x445566, Intensity: 50},
		Document: appearance.Document{ID: id * 100, AccessHash: id * 3, MimeType: "image/jpeg", Size: 1000,
			Thumbs: []appearance.PhotoSize{{Kind: "size", Type: "m", W: 100, H: 200, Size: 10}}},
	}
	return wp
}

func testCatalog(base int64, n int, themeSlug string) appearance.Catalog {
	var c appearance.Catalog
	for i := 0; i < n; i++ {
		c.Wallpapers = append(c.Wallpapers, testWallpaper(base+int64(i), "slug-"+string(rune('a'+i))+"-"+string(rune('0'+base/1000%10)), i%2 == 0))
	}
	themeWP := testWallpaper(base+90, "theme-wp-"+string(rune('0'+base/1000%10)), true)
	c.ChatThemes = []appearance.ChatTheme{{Slug: themeSlug, Settings: []appearance.ThemeSettings{{Wallpaper: themeWP}, {Wallpaper: themeWP}}}}
	return c
}

func ids(list []domain.GalleryWallpaper) []int64 {
	out := make([]int64, len(list))
	for i, wp := range list {
		out[i] = wp.ID
	}
	return out
}

func equalIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func newTestGallery(t *testing.T, st *memory.GalleryWallpaperStore, current appearance.Catalog, legacy ...appearance.Catalog) *Gallery {
	t.Helper()
	g := NewGallery(st, WithGalleryCatalogs(current, legacy))
	if _, err := g.Archive(context.Background()); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	return g
}

func TestGalleryDefaultsUntilFirstEdit(t *testing.T) {
	ctx := context.Background()
	st := memory.NewGalleryWallpaperStore()
	current := testCatalog(1000, 4, "theme-a")
	g := newTestGallery(t, st, current)

	customized, listed, err := g.Listed(ctx)
	if err != nil || customized || listed != nil {
		t.Fatalf("Listed before any edit = %v %v %v, want not customized", customized, listed, err)
	}
	customized, admin, err := g.AdminList(ctx)
	if err != nil || customized {
		t.Fatalf("AdminList = %v %v", customized, err)
	}
	if want := []int64{1000, 1001, 1002, 1003}; !equalIDs(ids(admin), want) {
		t.Fatalf("AdminList ids = %v, want catalog order %v", ids(admin), want)
	}
	// The theme wallpaper and its alias are archived but not listed.
	wp, found, _, err := g.Resolve(ctx, domain.UserWallpaperRef{Slug: "theme-a"})
	if err != nil || !found || wp.ID != 1090 || !wp.Deleted {
		t.Fatalf("Resolve(theme alias) = %+v %v %v, want archived theme wallpaper 1090", wp, found, err)
	}

	// First edit: hide one. The gallery becomes the defaults minus that one.
	if err := g.SetHidden(ctx, 1001, true); err != nil {
		t.Fatalf("SetHidden: %v", err)
	}
	customized, listed, err = g.Listed(ctx)
	if err != nil || !customized {
		t.Fatalf("Listed after edit = %v %v", customized, err)
	}
	if want := []int64{1000, 1002, 1003}; !equalIDs(ids(listed), want) {
		t.Fatalf("listed = %v, want %v", ids(listed), want)
	}
	hidden, found, _, err := g.Resolve(ctx, domain.UserWallpaperRef{ID: 1001, AccessHash: 1001 * 7})
	if err != nil || !found || !hidden.Hidden {
		t.Fatalf("hidden wallpaper must still resolve: %+v %v %v", hidden, found, err)
	}
	if _, found, _, _ := g.Resolve(ctx, domain.UserWallpaperRef{ID: 1001, AccessHash: 1}); found {
		t.Fatal("wrong access hash resolved")
	}
}

func TestGalleryAddReorderDeleteReset(t *testing.T) {
	ctx := context.Background()
	st := memory.NewGalleryWallpaperStore()
	g := newTestGallery(t, st, testCatalog(2000, 3, "theme-b"))

	doc := domain.Document{ID: 777, AccessHash: 9, MimeType: "image/jpeg", Thumbs: []domain.PhotoSize{{Type: "m"}}}
	img, err := g.AddImage(ctx, doc, domain.GalleryWallpaperEdit{Settings: domain.WallpaperSettings{Blur: true}})
	if err != nil {
		t.Fatalf("AddImage: %v", err)
	}
	if img.ID == 0 || img.AccessHash == 0 || len(img.Slug) != 27 || img.Kind != domain.GalleryWallpaperImage {
		t.Fatalf("image = %+v", img)
	}
	fill, err := g.AddFill(ctx, domain.GalleryWallpaperEdit{Dark: true, Settings: domain.WallpaperSettings{
		HasBackgroundColor: true, BackgroundColor: 0x010101, HasSecondBackgroundColor: true, SecondBackgroundColor: 0x203040,
		HasRotation: true, Rotation: 45}})
	if err != nil {
		t.Fatalf("AddFill: %v", err)
	}
	_, listed, _ := g.Listed(ctx)
	if want := []int64{fill.ID, img.ID, 2000, 2001, 2002}; !equalIDs(ids(listed), want) {
		t.Fatalf("listed = %v, want new ones on top %v", ids(listed), want)
	}

	order := []int64{2002, img.ID, 2000, fill.ID, 2001}
	if err := g.Reorder(ctx, order); err != nil {
		t.Fatalf("Reorder: %v", err)
	}
	_, listed, _ = g.Listed(ctx)
	if !equalIDs(ids(listed), order) {
		t.Fatalf("after reorder = %v, want %v", ids(listed), order)
	}
	if err := g.Reorder(ctx, order[:4]); !errors.Is(err, domain.ErrGalleryWallpaperInvalid) {
		t.Fatalf("partial order: err = %v", err)
	}
	if err := g.Reorder(ctx, []int64{2002, img.ID, 2000, fill.ID, 999}); !errors.Is(err, domain.ErrGalleryWallpaperNotFound) {
		t.Fatalf("unknown id in order: err = %v", err)
	}

	edit := domain.GalleryWallpaperEdit{Dark: true, Settings: domain.WallpaperSettings{HasBackgroundColor: true, BackgroundColor: 0xff0000, HasIntensity: true, Intensity: -40}}
	if err := g.Edit(ctx, 2000, edit); err != nil {
		t.Fatalf("Edit pattern: %v", err)
	}
	got, _, _, _ := g.Resolve(ctx, domain.UserWallpaperRef{ID: 2000, AccessHash: 2000 * 7})
	if !got.Dark || got.Settings.Intensity != -40 || got.Settings.BackgroundColor != 0xff0000 {
		t.Fatalf("edited = %+v", got)
	}
	if err := g.Edit(ctx, 2000, domain.GalleryWallpaperEdit{}); !errors.Is(err, domain.ErrGalleryWallpaperInvalid) {
		t.Fatalf("pattern without colour: err = %v", err)
	}

	if err := g.Delete(ctx, img.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := g.Delete(ctx, img.ID); !errors.Is(err, domain.ErrGalleryWallpaperNotFound) {
		t.Fatalf("second Delete: err = %v", err)
	}
	_, listed, _ = g.Listed(ctx)
	if want := []int64{2002, 2000, fill.ID, 2001}; !equalIDs(ids(listed), want) {
		t.Fatalf("after delete = %v, want %v", ids(listed), want)
	}
	deleted, found, _, _ := g.Resolve(ctx, domain.UserWallpaperRef{Slug: img.Slug})
	if !found || !deleted.Deleted || deleted.Document == nil || deleted.Document.ID != 777 {
		t.Fatalf("deleted image must keep resolving: %+v %v", deleted, found)
	}
	_, admin, _ := g.AdminList(ctx)
	for _, wp := range admin {
		if wp.ID == img.ID {
			t.Fatal("deleted wallpaper still on the admin page")
		}
	}

	if err := g.Reset(ctx); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	customized, listed, _ := g.Listed(ctx)
	if customized || listed != nil {
		t.Fatalf("after reset customized=%v", customized)
	}
	if _, found, _, _ := g.Resolve(ctx, domain.UserWallpaperRef{ID: fill.ID, AccessHash: fill.AccessHash}); !found {
		t.Fatal("operator wallpaper removed by reset must keep resolving")
	}
	// Editing again starts from the clean defaults: the earlier look and
	// order are gone, the operator's wallpapers stay out.
	if err := g.SetHidden(ctx, 2002, true); err != nil {
		t.Fatalf("SetHidden after reset: %v", err)
	}
	_, listed, _ = g.Listed(ctx)
	if want := []int64{2000, 2001}; !equalIDs(ids(listed), want) {
		t.Fatalf("after reset+edit = %v, want %v", ids(listed), want)
	}
	if listed[0].Dark || listed[0].Settings.Intensity != 50 {
		t.Fatalf("reset kept the old look: %+v", listed[0])
	}
}

// TestGalleryRestyledChatThemeKeepsSlug: a chat theme keeps its slug but
// gets a new wallpaper. The slug alias resolves to the new wallpaper (also
// on a server whose archive already gave the old wallpaper that alias, and
// on a customized gallery); the old wallpaper keeps resolving by id and slug.
func TestGalleryRestyledChatThemeKeepsSlug(t *testing.T) {
	ctx := context.Background()
	oldSet := testCatalog(5000, 2, "theme-same")
	newSet := testCatalog(6000, 2, "theme-same")

	for _, upgraded := range []bool{false, true} {
		st := memory.NewGalleryWallpaperStore()
		if upgraded {
			newTestGallery(t, st, oldSet) // the old build archived the alias on 5090
		}
		g := newTestGallery(t, st, newSet, oldSet)
		check := func(stage string) {
			t.Helper()
			got, found, _, err := g.Resolve(ctx, domain.UserWallpaperRef{Slug: "theme-same"})
			if err != nil || !found || got.ID != 6090 {
				t.Fatalf("upgraded=%v %s: theme alias = %d %v %v, want the new theme wallpaper 6090", upgraded, stage, got.ID, found, err)
			}
			old, found, _, _ := g.Resolve(ctx, domain.UserWallpaperRef{ID: 5090, AccessHash: 5090 * 7})
			if !found || old.ID != 5090 {
				t.Fatalf("upgraded=%v %s: old theme wallpaper by id = %+v %v", upgraded, stage, old, found)
			}
			if bySlug, found, _, _ := g.Resolve(ctx, domain.UserWallpaperRef{Slug: "theme-wp-5"}); !found || bySlug.ID != 5090 {
				t.Fatalf("upgraded=%v %s: old theme wallpaper by slug = %+v %v", upgraded, stage, bySlug, found)
			}
		}
		check("defaults")
		if err := g.SetHidden(ctx, 6001, true); err != nil {
			t.Fatalf("SetHidden: %v", err)
		}
		check("customized")
	}
}

// TestGallerySwappedDefaultSet: the embedded default set is replaced
// wholesale. Untouched servers show the new set; wallpapers and theme slugs
// of the old set keep resolving; a customized gallery keeps its list and
// gets the new defaults hidden.
func TestGallerySwappedDefaultSet(t *testing.T) {
	ctx := context.Background()
	oldSet := testCatalog(3000, 3, "theme-old")
	newSet := testCatalog(4000, 2, "theme-new")

	st := memory.NewGalleryWallpaperStore()
	newTestGallery(t, st, oldSet)
	g := newTestGallery(t, st, newSet, oldSet)
	_, admin, _ := g.AdminList(ctx)
	if want := []int64{4000, 4001}; !equalIDs(ids(admin), want) {
		t.Fatalf("untouched server after swap = %v, want the new set %v", ids(admin), want)
	}
	old, found, _, _ := g.Resolve(ctx, domain.UserWallpaperRef{ID: 3001, AccessHash: 3001 * 7})
	if !found || len(old.SeedData) == 0 {
		t.Fatalf("old default must keep resolving: %+v %v", old, found)
	}
	if alias, found, _, _ := g.Resolve(ctx, domain.UserWallpaperRef{Slug: "theme-old"}); !found || alias.ID != 3090 {
		t.Fatalf("old theme alias = %+v %v", alias, found)
	}
	if err := g.SetHidden(ctx, 4001, true); err != nil {
		t.Fatalf("SetHidden: %v", err)
	}
	_, listed, _ := g.Listed(ctx)
	if want := []int64{4000}; !equalIDs(ids(listed), want) {
		t.Fatalf("customized after swap = %v, want %v (old set retired)", ids(listed), want)
	}

	// Customized before the swap: the operator's list stays, the new set
	// arrives hidden for the operator to show.
	st2 := memory.NewGalleryWallpaperStore()
	g1 := newTestGallery(t, st2, oldSet)
	if err := g1.SetHidden(ctx, 3000, true); err != nil {
		t.Fatalf("SetHidden: %v", err)
	}
	g2 := newTestGallery(t, st2, newSet, oldSet)
	_, listed, _ = g2.Listed(ctx)
	if want := []int64{3001, 3002}; !equalIDs(ids(listed), want) {
		t.Fatalf("customized gallery after swap = %v, want unchanged %v", ids(listed), want)
	}
	_, admin, _ = g2.AdminList(ctx)
	hiddenNew := 0
	for _, wp := range admin {
		if (wp.ID == 4000 || wp.ID == 4001) && wp.Hidden {
			hiddenNew++
		}
	}
	if hiddenNew != 2 {
		t.Fatalf("new defaults on a customized gallery: %d hidden, want 2 (%+v)", hiddenNew, admin)
	}
}

func TestValidateGalleryEdit(t *testing.T) {
	color := func(n int) domain.WallpaperSettings {
		s := domain.WallpaperSettings{}
		if n >= 1 {
			s.HasBackgroundColor, s.BackgroundColor = true, 1
		}
		if n >= 2 {
			s.HasSecondBackgroundColor, s.SecondBackgroundColor = true, 2
		}
		if n >= 3 {
			s.HasThirdBackgroundColor, s.ThirdBackgroundColor = true, 3
		}
		if n >= 4 {
			s.HasFourthBackgroundColor, s.FourthBackgroundColor = true, 4
		}
		return s
	}
	ok := []struct {
		kind    domain.GalleryWallpaperKind
		pattern bool
		s       domain.WallpaperSettings
	}{
		{domain.GalleryWallpaperFill, false, color(1)},
		{domain.GalleryWallpaperFill, false, color(3)},
		{domain.GalleryWallpaperFill, false, color(4)},
		{domain.GalleryWallpaperImage, false, domain.WallpaperSettings{Blur: true}},
		{domain.GalleryWallpaperSeed, true, func() domain.WallpaperSettings {
			s := color(2)
			s.HasIntensity, s.Intensity = true, -100
			s.HasRotation, s.Rotation = true, 315
			return s
		}()},
	}
	for i, c := range ok {
		if err := ValidateGalleryEdit(c.kind, c.pattern, domain.GalleryWallpaperEdit{Settings: c.s}); err != nil {
			t.Fatalf("ok case %d: %v", i, err)
		}
	}
	bad := []struct {
		kind    domain.GalleryWallpaperKind
		pattern bool
		s       domain.WallpaperSettings
	}{
		{domain.GalleryWallpaperFill, false, domain.WallpaperSettings{}},
		{domain.GalleryWallpaperSeed, true, domain.WallpaperSettings{}},
		{domain.GalleryWallpaperFill, false, domain.WallpaperSettings{HasSecondBackgroundColor: true}},
		{domain.GalleryWallpaperFill, false, domain.WallpaperSettings{HasBackgroundColor: true, BackgroundColor: 0x1000000}},
		{domain.GalleryWallpaperFill, false, domain.WallpaperSettings{HasBackgroundColor: true, BackgroundColor: 0}},
		{domain.GalleryWallpaperFill, false, func() domain.WallpaperSettings { s := color(1); s.HasIntensity, s.Intensity = true, 101; return s }()},
		{domain.GalleryWallpaperFill, false, func() domain.WallpaperSettings { s := color(1); s.HasRotation, s.Rotation = true, 30; return s }()},
		{domain.GalleryWallpaperFill, false, func() domain.WallpaperSettings { s := color(1); s.HasEmoticon, s.Emoticon = true, "x"; return s }()},
	}
	for i, c := range bad {
		if err := ValidateGalleryEdit(c.kind, c.pattern, domain.GalleryWallpaperEdit{Settings: c.s}); !errors.Is(err, domain.ErrGalleryWallpaperInvalid) {
			t.Fatalf("bad case %d: err = %v", i, err)
		}
	}
}

// TestGalleryEmbeddedCatalogs: the real embedded catalogs archive cleanly
// and the defaults are the current catalog in order.
func TestGalleryEmbeddedCatalogs(t *testing.T) {
	ctx := context.Background()
	st := memory.NewGalleryWallpaperStore()
	g := NewGallery(st)
	if _, err := g.Archive(ctx); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	catalog := appearance.Default()
	defaults := g.Defaults()
	want := 0
	for _, wp := range catalog.Wallpapers {
		if wp.ID != 0 {
			want++
		}
	}
	if len(defaults) != want {
		t.Fatalf("defaults = %d, want %d", len(defaults), want)
	}
	for i, wp := range defaults {
		if wp.ID != catalog.Wallpapers[i].ID || wp.Slug != catalog.Wallpapers[i].Slug || wp.AccessHash != catalog.Wallpapers[i].AccessHash {
			t.Fatalf("default %d = %d/%q, want catalog %d/%q", i, wp.ID, wp.Slug, catalog.Wallpapers[i].ID, catalog.Wallpapers[i].Slug)
		}
	}
	for slug, wp := range catalog.ThemeWallpaperAliases() {
		got, found, _, err := g.Resolve(ctx, domain.UserWallpaperRef{Slug: slug})
		if err != nil || !found {
			t.Fatalf("theme alias %q not archived", slug)
		}
		// A theme alias may equal a gallery slug; then the listed gallery
		// entry wins, as in the embedded lookup.
		if got.ID != wp.ID && got.Slug != slug {
			t.Fatalf("theme alias %q = %d, want %d", slug, got.ID, wp.ID)
		}
	}
}
