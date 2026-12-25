package domain

import (
	"encoding/json"
	"time"
)

// ErrStickerSetFromPack refuses an admin edit of a field a sticker pack owns
// (title, stickers, order, deletion): the next import of the pack would undo
// it. Archive/unarchive (hide from trending) stays available.
var ErrStickerSetFromPack error = &stickerSetLockedError{"this set comes from a sticker pack: its title, stickers and order are set by the pack (upload a new pack version to change them); only archive/unarchive is available here"}

// ErrStickerSetSystem refuses an admin archive, edit, reorder or deletion of
// a built-in set: a system set (animated emoji, dice, status pack, ...:
// clients address those by system key and rely on their exact content), any
// set of the system pack, or the bundled frozen-account mark set. The server
// needs them as they are; the admin panel does not list them at all.
var ErrStickerSetSystem error = &stickerSetLockedError{"this is a built-in system set (animated emoji, dice, status pack, frozen-account mark, ...): the server needs it as it is, so it can't be archived, edited, reordered or deleted"}

// SystemStickerPackID is the pack_id of the system pack built into the
// server (data/system-pack). Its sets are built-in sets.
const SystemStickerPackID = "owpengram-system"

// stickerSetLockedError is a more specific ErrStickerSetInvalid: callers
// that only know the generic refusal keep matching it.
type stickerSetLockedError struct{ msg string }

func (e *stickerSetLockedError) Error() string        { return e.msg }
func (e *stickerSetLockedError) Is(target error) bool { return target == ErrStickerSetInvalid }

// InstalledStickerPack is the server's record of one imported sticker or
// custom emoji pack (internal/app/stickerpack): which version is in place.
type InstalledStickerPack struct {
	PackID      string
	Kind        string
	Name        string
	Author      string
	Description string
	Version     int
	// ManifestSHA256 is the hex sha256 of the imported pack.json; the same
	// version with different bytes is refused instead of half-applied.
	ManifestSHA256 string
	SetCount       int
	ItemCount      int
	// Source is where the pack was read from (file or folder name).
	Source     string
	ImportedAt time.Time
}

// StickerPackDocument is one document of a sticker pack as the importer
// hands it to the files service: the pinned ids, its metadata and, when the
// stored bytes are missing, the file itself.
type StickerPackDocument struct {
	ID            int64
	AccessHash    int64
	FileReference []byte
	// Date is the document date (unix); 0 means now.
	Date     int
	MimeType string
	Size     int64
	// Attributes are used when RawAttributes is nil.
	Attributes []DocumentAttribute
	// RawAttributes (system pack) are the verbatim attributes in the old
	// seed JSON shape; non-nil (even empty) replaces Attributes.
	RawAttributes *[]json.RawMessage
	// RawInlineThumbs (system pack) are verbatim non-downloadable thumbs
	// (PhotoPathSize / PhotoStrippedSize / PhotoCachedSize, seed JSON shape).
	RawInlineThumbs []json.RawMessage
	// Data is the file; nil keeps the bytes already stored for the id.
	Data []byte
	// Thumb is the raster "m" preview (inlined, <= 32 KB); may be empty.
	Thumb []byte
}

// StickerPackDocumentState is what the server already holds for a pinned
// document id of a sticker pack.
type StickerPackDocumentState struct {
	AccessHash int64
	// BlobSHA256 / BlobSize describe the stored bytes (doc:<id>); empty
	// when the bytes are gone.
	BlobSHA256 string
	BlobSize   int64
}
