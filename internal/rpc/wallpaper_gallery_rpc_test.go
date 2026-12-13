package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	wallpapersapp "telesrv/internal/app/wallpapers"
	"telesrv/internal/compat/tdesktop"
	"telesrv/internal/domain"
	"telesrv/internal/seed/appearance"
	"telesrv/internal/store/memory"
)

var _ WallpaperGalleryService = (*wallpapersapp.Gallery)(nil)

func newGalleryRouter(t *testing.T) (*Router, *wallpapersapp.Gallery) {
	t.Helper()
	gallery := wallpapersapp.NewGallery(memory.NewGalleryWallpaperStore())
	if _, err := gallery.Archive(context.Background()); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	router := New(Config{}, Deps{
		Files:            &fakeFiles{},
		UserWallpapers:   wallpapersapp.NewService(memory.NewUserWallpaperStore()),
		WallpaperGallery: gallery,
	}, zaptest.NewLogger(t), clock.System)
	return router, gallery
}

func getWallPapers(t *testing.T, r *Router, hash int64) tg.AccountWallPapersClass {
	t.Helper()
	got, err := r.onAccountGetWallPapers(WithUserID(context.Background(), 1000003), &tg.AccountGetWallPapersRequest{Hash: hash})
	if err != nil {
		t.Fatalf("getWallPapers: %v", err)
	}
	return got
}

func encodeTL(t *testing.T, v interface{ Encode(*bin.Buffer) error }) []byte {
	t.Helper()
	var b bin.Buffer
	if err := v.Encode(&b); err != nil {
		t.Fatalf("encode %T: %v", v, err)
	}
	return b.Buf
}

func wallPaperIDs(list []tg.WallPaperClass) []int64 {
	out := make([]int64, 0, len(list))
	for _, wp := range list {
		out = append(out, wp.GetID())
	}
	return out
}

// TestGalleryNotCustomizedIsTheEmbeddedCatalog: an untouched gallery
// answers byte for byte like the embedded catalog, with the hash derived
// from it.
func TestGalleryNotCustomizedIsTheEmbeddedCatalog(t *testing.T) {
	r, _ := newGalleryRouter(t)
	got, ok := getWallPapers(t, r, 0).(*tg.AccountWallPapers)
	if !ok {
		t.Fatalf("getWallPapers = %T", got)
	}
	want := tdesktop.WallPapers(0).(*tg.AccountWallPapers)
	if got.Hash != tdesktop.DefaultWallPapersHash() || string(encodeTL(t, got)) != string(encodeTL(t, want)) {
		t.Fatal("untouched gallery differs from the embedded catalog")
	}
	if _, ok := getWallPapers(t, r, got.Hash).(*tg.AccountWallPapersNotModified); !ok {
		t.Fatal("same hash must be not modified")
	}
}

// TestGalleryCustomizedListAndHash: the first edit keeps every look of the
// defaults (same projection) but changes the hash; hiding, reordering and
// adding change it again, and hidden wallpapers keep resolving.
func TestGalleryCustomizedListAndHash(t *testing.T) {
	ctx := context.Background()
	r, gallery := newGalleryRouter(t)
	defaults := tdesktop.WallPapers(0).(*tg.AccountWallPapers)
	catalog := appearance.Default()
	if len(catalog.Wallpapers) < 3 {
		t.Skip("embedded catalog too small")
	}
	first, second := catalog.Wallpapers[0], catalog.Wallpapers[1]

	if err := gallery.SetHidden(ctx, second.ID, true); err != nil {
		t.Fatalf("SetHidden: %v", err)
	}
	afterHide := getWallPapers(t, r, defaults.Hash).(*tg.AccountWallPapers)
	if afterHide.Hash == defaults.Hash {
		t.Fatal("hash unchanged after hiding a wallpaper")
	}
	if len(afterHide.Wallpapers) != len(defaults.Wallpapers)-1 {
		t.Fatalf("listed %d, want %d", len(afterHide.Wallpapers), len(defaults.Wallpapers)-1)
	}
	// Every other wallpaper is projected exactly as before.
	j := 0
	for _, wp := range defaults.Wallpapers {
		if wp.GetID() == second.ID {
			continue
		}
		if string(encodeTL(t, wp)) != string(encodeTL(t, afterHide.Wallpapers[j])) {
			t.Fatalf("wallpaper %d projected differently once customized", wp.GetID())
		}
		j++
	}
	// The hidden one still resolves for users who installed it.
	got, err := r.onAccountGetWallPaper(WithUserID(ctx, 1000003), &tg.AccountGetWallPaperRequest{
		Wallpaper: &tg.InputWallPaper{ID: second.ID, AccessHash: second.AccessHash}})
	if err != nil || got.GetID() != second.ID {
		t.Fatalf("hidden wallpaper getWallPaper = %v %v", got, err)
	}
	if ok, err := r.onAccountInstallWallPaper(WithUserID(ctx, 1000003), &tg.AccountInstallWallPaperRequest{
		Wallpaper: &tg.InputWallPaperSlug{Slug: second.Slug}}); err != nil || !ok {
		t.Fatalf("install hidden = %v %v", ok, err)
	}
	if _, ok := getWallPapers(t, r, afterHide.Hash).(*tg.AccountWallPapersNotModified); !ok {
		t.Fatal("unchanged customized gallery must be not modified")
	}

	// A look change shows up in the list and the hash.
	edit := domain.GalleryWallpaperEdit{Dark: true, Settings: domain.WallpaperSettings{HasBackgroundColor: true, BackgroundColor: 0x102030, HasIntensity: true, Intensity: -60}}
	if err := gallery.Edit(ctx, first.ID, edit); err != nil {
		t.Fatalf("Edit: %v", err)
	}
	afterEdit := getWallPapers(t, r, afterHide.Hash).(*tg.AccountWallPapers)
	if afterEdit.Hash == afterHide.Hash {
		t.Fatal("hash unchanged after a look change")
	}
	var edited tg.WallPaperClass
	for _, wp := range afterEdit.Wallpapers {
		if wp.GetID() == first.ID {
			edited = wp
		}
	}
	switch wp := edited.(type) {
	case *tg.WallPaper:
		s, _ := wp.GetSettings()
		if !wp.Dark || s.Intensity != -60 || s.BackgroundColor != 0x102030 {
			t.Fatalf("edited = %+v", wp)
		}
	case *tg.WallPaperNoFile:
		if !wp.Dark {
			t.Fatalf("edited = %+v", wp)
		}
	default:
		t.Fatalf("edited wallpaper missing: %T", edited)
	}

	// An operator image goes on top with the default flag and its document;
	// a chat that uses it keeps the document snapshot.
	doc := domain.Document{ID: 880001, AccessHash: 5, MimeType: "image/jpeg", Size: 1234, DCID: 2,
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrImageSize, W: 1440, H: 2960}},
		Thumbs:     []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "m", W: 155, H: 320, Size: 900}}}
	img, err := gallery.AddImage(ctx, doc, domain.GalleryWallpaperEdit{})
	if err != nil {
		t.Fatalf("AddImage: %v", err)
	}
	afterAdd := getWallPapers(t, r, afterEdit.Hash).(*tg.AccountWallPapers)
	top, ok := afterAdd.Wallpapers[0].(*tg.WallPaper)
	if !ok || top.ID != img.ID || top.Slug != img.Slug || !top.Default || top.Creator {
		t.Fatalf("top after add = %#v", afterAdd.Wallpapers[0])
	}
	if d, ok := top.Document.(*tg.Document); !ok || d.ID != doc.ID {
		t.Fatalf("top document = %#v", top.Document)
	}
	chatWP, err := r.domainWallpaperFromInput(ctx, &tg.InputWallPaper{ID: img.ID, AccessHash: img.AccessHash}, tg.WallPaperSettings{}, false)
	if err != nil || chatWP.Document == nil || chatWP.Document.ID != doc.ID {
		t.Fatalf("chat wallpaper from gallery image = %+v %v", chatWP, err)
	}

	// Reorder: hash changes, order follows.
	_, admin, _ := gallery.AdminList(ctx)
	order := make([]int64, 0, len(admin))
	for i := len(admin) - 1; i >= 0; i-- {
		order = append(order, admin[i].ID)
	}
	if err := gallery.Reorder(ctx, order); err != nil {
		t.Fatalf("Reorder: %v", err)
	}
	afterOrder := getWallPapers(t, r, afterAdd.Hash).(*tg.AccountWallPapers)
	if afterOrder.Hash == afterAdd.Hash {
		t.Fatal("hash unchanged after reorder")
	}
	if ids := wallPaperIDs(afterOrder.Wallpapers); ids[len(ids)-1] != img.ID {
		t.Fatalf("after reverse order the image should be last: %v", ids)
	}

	// Delete: gone from the list, still resolvable.
	if err := gallery.Delete(ctx, img.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	afterDelete := getWallPapers(t, r, afterOrder.Hash).(*tg.AccountWallPapers)
	for _, id := range wallPaperIDs(afterDelete.Wallpapers) {
		if id == img.ID {
			t.Fatal("deleted wallpaper still listed")
		}
	}
	resolved, err := r.onAccountGetWallPaper(WithUserID(ctx, 1000003), &tg.AccountGetWallPaperRequest{
		Wallpaper: &tg.InputWallPaperSlug{Slug: img.Slug}})
	if err != nil || resolved.GetID() != img.ID {
		t.Fatalf("deleted wallpaper getWallPaper = %v %v", resolved, err)
	}

	// Reset: the embedded catalog and its fixed hash again.
	if err := gallery.Reset(ctx); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	afterReset := getWallPapers(t, r, 0).(*tg.AccountWallPapers)
	if afterReset.Hash != defaults.Hash || string(encodeTL(t, afterReset)) != string(encodeTL(t, defaults)) {
		t.Fatal("reset gallery differs from the embedded catalog")
	}
	if _, err := r.onAccountGetWallPaper(WithUserID(ctx, 1000003), &tg.AccountGetWallPaperRequest{
		Wallpaper: &tg.InputWallPaper{ID: img.ID, AccessHash: img.AccessHash}}); err != nil {
		t.Fatalf("operator wallpaper after reset: %v", err)
	}
}

// TestSeedWallPaperJSONMatchesCatalog: an archived catalog entry projects
// exactly like the embedded one.
func TestSeedWallPaperJSONMatchesCatalog(t *testing.T) {
	gallery := wallpapersapp.NewGallery(memory.NewGalleryWallpaperStore())
	for _, wp := range gallery.Defaults() {
		projected := tgGalleryWallpaper(wp, false)
		stored := tgGalleryWallpaper(wp, true)
		// Catalog entries without a file (wallPaperNoFile) have access_hash
		// 0, which this lookup matches too.
		want, ok := tdesktop.LookupWallPaper(&tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash})
		if !ok || projected == nil || stored == nil {
			t.Fatalf("wallpaper %d: projected=%v stored=%v lookup=%v", wp.ID, projected, stored, ok)
		}
		if string(encodeTL(t, projected)) != string(encodeTL(t, want)) || string(encodeTL(t, stored)) != string(encodeTL(t, want)) {
			t.Fatalf("wallpaper %d: archived projection differs from the catalog", wp.ID)
		}
	}
}
