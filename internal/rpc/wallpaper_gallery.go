package rpc

import (
	"context"
	"encoding/json"
	"hash/fnv"

	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap"

	"telesrv/internal/compat/tdesktop"
	"telesrv/internal/domain"
)

// The catalog part of account.getWallPapers is the server's gallery
// (r.deps.WallpaperGallery). While the operator has not customized it, it is
// the embedded default catalog with its fixed hash, exactly as before the
// gallery existed. A customized gallery lists its visible wallpapers in the
// operator's order and hashes them, so any change (order, visibility, look,
// additions, deletions) changes the hash and clients refetch.

// galleryHashSeed starts the customized gallery's hash, so it never equals
// the embedded catalog's fixed hash by accident.
const galleryHashSeed uint64 = 0x6f7770675f777047

// catalogWallPapers returns the catalog part of account.getWallPapers and
// its hash.
func (r *Router) catalogWallPapers(ctx context.Context) (int64, []tg.WallPaperClass, error) {
	if r.deps.WallpaperGallery != nil {
		customized, listed, err := r.deps.WallpaperGallery.Listed(ctx)
		if err != nil {
			r.log.Warn("wallpaper gallery list failed", zap.Error(err))
			return 0, nil, internalErr()
		}
		if customized {
			out := make([]tg.WallPaperClass, 0, len(listed))
			for _, wp := range listed {
				if projected := tgGalleryWallpaper(wp, true); projected != nil {
					out = append(out, projected)
				}
			}
			return galleryWallPapersHash(listed), out, nil
		}
	}
	catalog, ok := tdesktop.WallPapers(0).(*tg.AccountWallPapers)
	if !ok {
		return 0, nil, internalErr()
	}
	return catalog.Hash, catalog.Wallpapers, nil
}

// galleryWallPapersHash changes whenever a listed wallpaper, its position or
// its look changes.
func galleryWallPapersHash(listed []domain.GalleryWallpaper) int64 {
	h := galleryHashSeed
	for _, wp := range listed {
		h = tdesktopHashUpdate(h, wp.ID)
		h = tdesktopHashUpdate(h, wp.AccessHash)
		h = tdesktopHashUpdate(h, galleryWallpaperFingerprint(wp))
	}
	return int64(h & 0x7fffffffffffffff)
}

func galleryWallpaperFingerprint(wp domain.GalleryWallpaper) int64 {
	var docID int64
	if wp.Document != nil {
		docID = wp.Document.ID
	}
	raw, err := json.Marshal(struct {
		Kind     domain.GalleryWallpaperKind
		Pattern  bool
		Dark     bool
		Settings domain.WallpaperSettings
		Document int64
	}{wp.Kind, wp.Pattern, wp.Dark, wp.Settings, docID})
	if err != nil {
		return 0
	}
	f := fnv.New64a()
	_, _ = f.Write(raw)
	return int64(f.Sum64())
}

// tgGalleryWallpaper projects a gallery wallpaper. storedLook applies the
// stored dark/pattern/settings to a seed entry (customized gallery);
// otherwise a seed entry is projected exactly as its catalog entry. nil when
// the row cannot be projected.
func tgGalleryWallpaper(wp domain.GalleryWallpaper, storedLook bool) tg.WallPaperClass {
	switch wp.Kind {
	case domain.GalleryWallpaperSeed:
		base, ok := tdesktop.SeedWallPaperJSON(wp.SeedData)
		if !ok {
			return nil
		}
		if !storedLook {
			return base
		}
		settings := tgWallpaperSettings(wp.Settings)
		switch in := base.(type) {
		case *tg.WallPaper:
			out := *in
			out.SetDark(wp.Dark)
			out.SetPattern(wp.Pattern)
			out.SetSettings(settings)
			return &out
		case *tg.WallPaperNoFile:
			out := *in
			out.SetDark(wp.Dark)
			out.SetSettings(settings)
			return &out
		default:
			return base
		}
	case domain.GalleryWallpaperImage:
		if wp.Document == nil || wp.Document.ID == 0 {
			return nil
		}
		out := &tg.WallPaper{
			ID:         wp.ID,
			AccessHash: wp.AccessHash,
			Slug:       wp.Slug,
			Document:   tgDocument(*wp.Document),
		}
		out.SetDefault(true)
		out.SetDark(wp.Dark)
		if !wp.Settings.Empty() {
			out.SetSettings(tgWallpaperSettings(wp.Settings))
		}
		return out
	case domain.GalleryWallpaperFill:
		out := &tg.WallPaperNoFile{ID: wp.ID}
		out.SetDefault(true)
		out.SetDark(wp.Dark)
		if !wp.Settings.Empty() {
			out.SetSettings(tgWallpaperSettings(wp.Settings))
		}
		return out
	default:
		return nil
	}
}

// lookupCatalogWallPaper resolves a gallery or embedded catalog wallpaper
// (user-uploaded ones are not catalog). A customized gallery's stored entry
// wins; then the embedded catalogs (current and legacy, chat-theme
// wallpapers and aliases included); then, on a gallery that is not
// customized, the archive (deleted operator wallpapers). gallery is the
// stored entry when the answer came from the gallery.
func (r *Router) lookupCatalogWallPaper(ctx context.Context, input tg.InputWallPaperClass) (found tg.WallPaperClass, gallery *domain.GalleryWallpaper, ok bool, err error) {
	var ref domain.UserWallpaperRef
	switch in := input.(type) {
	case *tg.InputWallPaper:
		ref = domain.UserWallpaperRef{ID: in.ID, AccessHash: in.AccessHash}
	case *tg.InputWallPaperSlug:
		ref = domain.UserWallpaperRef{Slug: in.Slug}
	}
	var (
		stored     domain.GalleryWallpaper
		inGallery  bool
		customized bool
	)
	if r.deps.WallpaperGallery != nil && (ref.ID != 0 || ref.Slug != "") {
		stored, inGallery, customized, err = r.deps.WallpaperGallery.Resolve(ctx, ref)
		if err != nil {
			r.log.Warn("wallpaper gallery resolve failed", zap.Error(err))
			return nil, nil, false, internalErr()
		}
		if inGallery && customized {
			if projected := tgGalleryWallpaper(stored, true); projected != nil {
				return projected, &stored, true, nil
			}
		}
	}
	if found, ok := tdesktop.LookupWallPaper(input); ok {
		return found, nil, true, nil
	}
	if inGallery {
		if projected := tgGalleryWallpaper(stored, customized); projected != nil {
			return projected, &stored, true, nil
		}
	}
	return nil, nil, false, nil
}
