package domain

import "errors"

// account.uploadWallPaper errors.
var (
	// ErrWallpaperNotFound: no user-uploaded wallpaper matches the reference
	// (unknown id, wrong access_hash or unknown slug).
	ErrWallpaperNotFound = errors.New("wallpaper not found")
	// ErrWallpaperConflict: a new wallpaper's id or slug is already taken;
	// the caller retries with fresh random values.
	ErrWallpaperConflict = errors.New("wallpaper id or slug taken")
	// ErrWallpaperFileInvalid: the uploaded file is not a decodable JPEG/PNG
	// image within the upload limits (WALLPAPER_FILE_INVALID).
	ErrWallpaperFileInvalid = errors.New("wallpaper file invalid")
	// ErrWallpaperMimeInvalid: mime_type is not image/jpeg or image/png
	// (WALLPAPER_MIME_INVALID).
	ErrWallpaperMimeInvalid = errors.New("wallpaper mime type invalid")
	// ErrWallpaperDimensionsInvalid: the image is too large or too narrow to
	// be a chat background (WALLPAPER_DIMENSIONS_INVALID).
	ErrWallpaperDimensionsInvalid = errors.New("wallpaper dimensions invalid")
)

// UserWallpaper is a wallpaper a user uploaded with account.uploadWallPaper.
// Like Telegram's, it is reachable by anyone holding its (ID, AccessHash)
// pair or its Slug (the t.me/bg/<slug> link), never by ID alone: the pair
// reaches a chat peer inside messageActionSetChatWallPaper and the slug is
// what the owner shares.
type UserWallpaper struct {
	ID          int64
	AccessHash  int64
	Slug        string
	OwnerUserID int64
	// Document is the stored JPEG with its thumbnails.
	Document Document
	// Settings are the wallPaperSettings sent with the upload.
	Settings WallpaperSettings
	// ForChat marks an upload made for messages.setChatWallPaper; it is not
	// added to the owner's account.getWallPapers list.
	ForChat   bool
	CreatedAt int64
}

// ChatWallpaper is the wallpaper as a chat (or service message) keeps it,
// with settings when set and the document snapshot.
func (w UserWallpaper) ChatWallpaper(settings *WallpaperSettings) *Wallpaper {
	doc := CloneDocument(w.Document)
	out := &Wallpaper{
		ID:         w.ID,
		AccessHash: w.AccessHash,
		Slug:       w.Slug,
		Settings:   w.Settings,
		Document:   &doc,
	}
	if settings != nil {
		out.Settings = *settings
	}
	return out
}

// UserWallpaperRef addresses a user-uploaded wallpaper: ID with AccessHash
// (inputWallPaper) or Slug (inputWallPaperSlug).
type UserWallpaperRef struct {
	ID         int64
	AccessHash int64
	Slug       string
}

// SavedUserWallpaper is one user-uploaded wallpaper in a user's
// account.getWallPapers list, with the settings that user saved or
// installed it with.
type SavedUserWallpaper struct {
	Wallpaper UserWallpaper
	Settings  WallpaperSettings
	SavedAt   int64
}
