package store

import (
	"context"

	"telesrv/internal/domain"
)

// GalleryWallpaperStore keeps the operator-edited wallpaper gallery (tables
// gallery_wallpapers and gallery_wallpaper_state) and the archive of every
// embedded catalog wallpaper ever shipped. The memory and Postgres
// implementations must behave alike.
type GalleryWallpaperStore interface {
	// ListGalleryWallpapers returns every row, hidden and soft-deleted ones
	// included, ordered by position then id, and whether the gallery is
	// customized.
	ListGalleryWallpapers(ctx context.Context) (domain.GalleryWallpaperSnapshot, error)
	// ArchiveSeedWallpapers inserts the seed rows that are missing, with the
	// state (position, hidden, deleted) they carry, and adds the Aliases of
	// every entry to its row. Existing rows keep everything else. It returns
	// how many rows it inserted.
	ArchiveSeedWallpapers(ctx context.Context, entries []domain.GalleryWallpaper) (int, error)
	// CustomizeGalleryWallpapers switches the gallery to customized unless it
	// already is, reporting whether it switched. On switching, the seed rows
	// of layout (the current defaults, already archived) get positions
	// 0..n-1, become visible and live, and take the pattern/dark/settings
	// of their layout entry; every other seed row is soft-deleted. Image and
	// fill rows are left alone.
	CustomizeGalleryWallpapers(ctx context.Context, layout []domain.GalleryWallpaper) (bool, error)
	// CreateGalleryWallpaper stores a new image or fill wallpaper. A taken id
	// is domain.ErrWallpaperConflict.
	CreateGalleryWallpaper(ctx context.Context, wp domain.GalleryWallpaper) (domain.GalleryWallpaper, error)
	// UpdateGalleryWallpaper changes the dark flag and settings of a live
	// (not deleted) row; false when there is none.
	UpdateGalleryWallpaper(ctx context.Context, id int64, edit domain.GalleryWallpaperEdit) (bool, error)
	// SetGalleryWallpaperHidden hides or shows a live row; false when there
	// is none.
	SetGalleryWallpaperHidden(ctx context.Context, id int64, hidden bool) (bool, error)
	// SetGalleryWallpaperOrder gives the listed live rows positions 0..n-1
	// in that order (callers pass every live row). An unknown or deleted id
	// changes nothing and is domain.ErrGalleryWallpaperNotFound; a repeated
	// one is domain.ErrGalleryWallpaperInvalid.
	SetGalleryWallpaperOrder(ctx context.Context, ids []int64) error
	// DeleteGalleryWallpaper soft-deletes a live row; false when there is
	// none. The row keeps resolving.
	DeleteGalleryWallpaper(ctx context.Context, id int64) (bool, error)
	// ResetGalleryWallpapers switches the gallery back to the embedded
	// defaults (not customized) and soft-deletes every live image and fill
	// row. Seed rows stay as the archive.
	ResetGalleryWallpapers(ctx context.Context) error
}
