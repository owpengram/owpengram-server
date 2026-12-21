package domain

import (
	"errors"
	"time"
)

var (
	// ErrGifCatalogUnavailable is returned by the admin GIF-catalog write path
	// when no store.GifCatalogStore was configured (files.WithGifCatalog).
	ErrGifCatalogUnavailable = errors.New("gif catalog is not configured")
	// ErrGifCatalogFileInvalid is returned when an uploaded file isn't a GIF
	// or MP4, or exceeds MaxGifCatalogUploadSize.
	ErrGifCatalogFileInvalid = errors.New("gif catalog file invalid")
	// ErrGifCatalogEntryInvalid is returned for a title that fails validation
	// or a document_id that doesn't resolve to an uploaded document.
	ErrGifCatalogEntryInvalid = errors.New("gif catalog entry invalid")
	// ErrGifCatalogEntryNotFound is returned by an update/delete against an id
	// that doesn't exist.
	ErrGifCatalogEntryNotFound = errors.New("gif catalog entry not found")
	// ErrGifCatalogFull is returned when a create would push the catalog past
	// MaxGifCatalogSize.
	ErrGifCatalogFull = errors.New("gif catalog is full")
	// ErrGifCatalogEntryFromPack refuses an admin edit (category, order,
	// delete) of a GIF that belongs to a GIF pack: the pack sets those and
	// its next import would undo the edit. Enable/disable is still allowed.
	ErrGifCatalogEntryFromPack = errors.New("this GIF comes from a GIF pack: its category, order and membership are set by the pack (upload a new pack version to change them); only enable/disable is available here")
)

const (
	// MaxGifCatalogTitleLen bounds an admin-entered catalog entry title.
	MaxGifCatalogTitleLen = 128
	// MaxGifCatalogEntries caps how many entries @gif serves in one inline
	// response -- mirrors MaxBotInlineResults, the TL-level cap the client
	// itself enforces per messages.getInlineBotResults response.
	MaxGifCatalogEntries = MaxBotInlineResults
	// MaxGifCatalogSize caps the whole catalog (admin uploads plus every
	// imported GIF pack). It is deliberately far above MaxGifCatalogEntries:
	// @gif filters the whole catalog by category or title first and only then
	// cuts one response down to MaxGifCatalogEntries.
	MaxGifCatalogSize = 10000
	// MaxGifCatalogUploadSize bounds one admin-uploaded or seed-imported
	// catalog file (the raw GIF/MP4 before transcoding, not the smaller MP4
	// files.Service.AdminUploadGifMaterial produces from it).
	//
	// Deliberately its own constant, not MaxBotInlineWebSize: that bounds
	// content a *client* submits as an inline result, an unrelated
	// constraint. This one instead matches
	// files.gifTranscodeMaxInputBytes -- the actual ceiling the ffmpeg
	// transcoder accepts -- so a real download (unoptimized meme/reaction
	// GIFs routinely run 20-50MB, frame-by-frame GIF encoding is notoriously
	// space-inefficient) doesn't get rejected here before ever reaching a
	// step that could actually handle it.
	MaxGifCatalogUploadSize = 50 << 20
)

// GifCatalogCategories are the valid values for GifCatalogEntry.Category --
// exactly the titles internal/seed/catalog/emoji_groups.json uses, so a
// category tap in the client's GIF picker (see bots.gifCategoryFromQuery)
// maps onto them with no translation step. A GIF's category is explicit
// data: it comes from its GIF pack or from an operator in the admin panel,
// never from a guess.
var GifCatalogCategories = []string{
	"Love", "Approval", "Disapproval", "Cheers", "Laughter",
	"Astonishment", "Sadness", "Anger", "Neutral", "Doubt", "Silly",
}

// ValidGifCatalogCategory reports whether category is "" (uncategorized) or
// one of GifCatalogCategories.
func ValidGifCatalogCategory(category string) bool {
	if category == "" {
		return true
	}
	for _, c := range GifCatalogCategories {
		if c == category {
			return true
		}
	}
	return false
}

// GifCatalogEntry is one admin-curated GIF served by the built-in @gif inline
// bot (see rpc.ServiceBotInlineResults) for the client's GIF picker
// trending/search panel. DocumentID references an already-uploaded document
// (see files.Service.AdminUploadGifMaterial) -- the catalog only tracks which
// documents are featured and in what order, it does not own the media itself.
type GifCatalogEntry struct {
	ID         int64
	Title      string
	DocumentID int64
	Enabled    bool
	SortOrder  int
	CreatedBy  string
	// Category is one of GifCatalogCategories, or "" if uncategorized. Comes
	// from the entry's GIF pack, or is set by an operator in the admin panel.
	Category string
	// SourceFilename is legacy: entries the old data/gifs folder import made
	// carry the file name they came from. Nothing writes it any more.
	SourceFilename string
	// PackID and PackItemID name the GIF pack entry this catalog entry was
	// imported from; both are empty for admin-panel uploads.
	PackID     string
	PackItemID string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// GifPack is one GIF pack this server has imported (see internal/app/gifpack):
// which version is live, so a restart skips an unchanged pack and a newer
// version upgrades the catalog in place.
type GifPack struct {
	PackID      string
	Name        string
	Author      string
	Description string
	Version     int
	// ManifestSHA256 is the hex sha256 of the imported pack.json; the same
	// version with different bytes is refused instead of half-applied.
	ManifestSHA256 string
	GifCount       int
	// Source is where the pack was read from (file or folder name).
	Source     string
	ImportedAt time.Time
}
