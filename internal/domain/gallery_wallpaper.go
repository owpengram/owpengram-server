package domain

import "errors"

// Wallpaper gallery errors (admin panel "Wallpapers" page).
var (
	// ErrGalleryWallpaperNotFound: no live gallery wallpaper has that id.
	ErrGalleryWallpaperNotFound = errors.New("gallery wallpaper not found")
	// ErrGalleryWallpaperInvalid: the request does not describe a usable
	// wallpaper (bad colours, intensity, order list...).
	ErrGalleryWallpaperInvalid = errors.New("gallery wallpaper invalid")
	// ErrGalleryWallpaperUnavailable: the server runs without the gallery
	// service.
	ErrGalleryWallpaperUnavailable = errors.New("wallpaper gallery is not configured")
)

// MaxGalleryWallpapers bounds the gallery (defaults included): clients load
// every entry's thumbnail when the "Choose a wallpaper" screen opens.
const MaxGalleryWallpapers = 300

// GalleryWallpaperKind says where a gallery wallpaper's content comes from.
type GalleryWallpaperKind string

const (
	// GalleryWallpaperSeed is an entry of an embedded catalog
	// (internal/seed/appearance): ID, AccessHash, Slug and the document are
	// the catalog's, SeedData is the archived catalog entry.
	GalleryWallpaperSeed GalleryWallpaperKind = "seed"
	// GalleryWallpaperImage is an image the operator uploaded; Document is a
	// snapshot of its stored JPEG document.
	GalleryWallpaperImage GalleryWallpaperKind = "image"
	// GalleryWallpaperFill is a solid colour or gradient (wallPaperNoFile):
	// only Settings colours, no document.
	GalleryWallpaperFill GalleryWallpaperKind = "fill"
)

// Valid reports whether k is a known kind.
func (k GalleryWallpaperKind) Valid() bool {
	switch k {
	case GalleryWallpaperSeed, GalleryWallpaperImage, GalleryWallpaperFill:
		return true
	default:
		return false
	}
}

// GalleryWallpaper is one wallpaper of the server's gallery, the catalog part
// of account.getWallPapers. Like a Telegram catalog wallpaper it is reachable
// by (ID, AccessHash) or Slug. Hidden ones are left out of the list, Deleted
// ones too, but both keep resolving so users who installed one, and chats
// that use it, keep it.
type GalleryWallpaper struct {
	ID         int64
	AccessHash int64
	Slug       string
	Kind       GalleryWallpaperKind
	// SeedData is the archived catalog entry (JSON in the
	// default_appearance_seed.json wallpaper format), seed kind only.
	SeedData []byte
	// Document is set for GalleryWallpaperImage only.
	Document *Document
	// Aliases are extra slugs that resolve to this wallpaper: the slugs of
	// chat themes whose every setting uses it (see appearance
	// ThemeWallpaperAliases).
	Aliases  []string
	Pattern  bool
	Dark     bool
	Settings WallpaperSettings
	// Position orders the list, ascending.
	Position  int
	Hidden    bool
	Deleted   bool
	CreatedAt int64
}

// Listed reports whether the wallpaper belongs in account.getWallPapers.
func (w GalleryWallpaper) Listed() bool { return !w.Hidden && !w.Deleted }

// Clone returns a detached copy.
func (w GalleryWallpaper) Clone() GalleryWallpaper {
	if w.Document != nil {
		doc := CloneDocument(*w.Document)
		w.Document = &doc
	}
	w.SeedData = append([]byte(nil), w.SeedData...)
	w.Aliases = append([]string(nil), w.Aliases...)
	return w
}

// MatchesSlug reports whether slug names this wallpaper (its own slug or an
// alias).
func (w GalleryWallpaper) MatchesSlug(slug string) bool {
	if slug == "" {
		return false
	}
	if w.Slug == slug {
		return true
	}
	for _, alias := range w.Aliases {
		if alias == slug {
			return true
		}
	}
	return false
}

// ChatWallpaper is the wallpaper as a chat (or service message) keeps it.
// An uploaded image carries its document snapshot, so the chat keeps
// rendering it without the gallery; a seed entry is resolved from the
// embedded catalog by ID and AccessHash, like before the gallery existed.
func (w GalleryWallpaper) ChatWallpaper(settings *WallpaperSettings) *Wallpaper {
	out := &Wallpaper{
		ID:         w.ID,
		AccessHash: w.AccessHash,
		Slug:       w.Slug,
		NoFile:     w.Kind == GalleryWallpaperFill,
		Default:    true,
		Pattern:    w.Pattern,
		Dark:       w.Dark,
		Settings:   w.Settings,
	}
	if w.Kind == GalleryWallpaperImage && w.Document != nil {
		doc := CloneDocument(*w.Document)
		out.Document = &doc
	}
	if settings != nil {
		out.Settings = *settings
	}
	return out
}

// GalleryWallpaperEdit is the operator-editable look of a gallery
// wallpaper: the dark flag and the wallPaperSettings clients render it with
// (colours, intensity, rotation, blur, motion).
type GalleryWallpaperEdit struct {
	Dark     bool
	Settings WallpaperSettings
}

// GalleryWallpaperSnapshot is the gallery at one moment. Customized is false
// while the operator has never edited it (or reset it): account.getWallPapers
// then answers with the embedded default catalog exactly as before the
// gallery existed (same list), and Wallpapers only matter as the
// archive that keeps older wallpapers resolving.
type GalleryWallpaperSnapshot struct {
	Customized bool
	// Wallpapers holds every stored wallpaper, hidden and deleted ones
	// included, ordered by Position then ID.
	Wallpapers []GalleryWallpaper
}

// Listed returns the wallpapers account.getWallPapers shows, in order.
func (s GalleryWallpaperSnapshot) Listed() []GalleryWallpaper {
	out := make([]GalleryWallpaper, 0, len(s.Wallpapers))
	for _, wp := range s.Wallpapers {
		if wp.Listed() {
			out = append(out, wp)
		}
	}
	return out
}
