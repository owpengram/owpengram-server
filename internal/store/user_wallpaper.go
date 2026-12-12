package store

import (
	"context"

	"telesrv/internal/domain"
)

// UserWallpaperStore keeps wallpapers uploaded with account.uploadWallPaper
// and each user's list of saved/installed user-uploaded wallpapers (the
// non-catalog part of account.getWallPapers). The memory and Postgres
// implementations must behave alike.
type UserWallpaperStore interface {
	// CreateUserWallpaper stores wp. When the owner already has a wallpaper
	// for the same document (a retried upload of the same file), that one is
	// returned unchanged. A taken id or slug is domain.ErrWallpaperConflict.
	CreateUserWallpaper(ctx context.Context, wp domain.UserWallpaper) (domain.UserWallpaper, error)
	// GetUserWallpaper looks a wallpaper up by id; (zero, false, nil) when
	// missing. Callers check the access hash.
	GetUserWallpaper(ctx context.Context, id int64) (domain.UserWallpaper, bool, error)
	// GetUserWallpaperBySlug looks a wallpaper up by slug.
	GetUserWallpaperBySlug(ctx context.Context, slug string) (domain.UserWallpaper, bool, error)
	// SaveUserWallpaper adds the wallpaper to userID's list, or moves it to
	// the top with new settings when already there.
	SaveUserWallpaper(ctx context.Context, userID, wallpaperID int64, settings domain.WallpaperSettings) error
	// UnsaveUserWallpaper removes it from userID's list; missing is no error.
	UnsaveUserWallpaper(ctx context.Context, userID, wallpaperID int64) error
	// ListSavedUserWallpapers returns userID's list, most recently saved
	// first.
	ListSavedUserWallpapers(ctx context.Context, userID int64) ([]domain.SavedUserWallpaper, error)
	// ResetSavedUserWallpapers empties userID's list (account.resetWallPapers).
	ResetSavedUserWallpapers(ctx context.Context, userID int64) error
}
