package store

import (
	"context"

	"telesrv/internal/domain"
)

// GifCatalogStore owns the GIF catalog the built-in @gif inline bot serves as
// results for the client's GIF picker: admin-panel uploads plus the GIFs of
// every imported GIF pack (see internal/app/gifpack).
type GifCatalogStore interface {
	// CreateGifCatalogEntry inserts a new entry. entry.ID must already be set
	// by the caller (same convention as documents/photos elsewhere in this
	// codebase -- ids are app-generated, not database-serial).
	CreateGifCatalogEntry(ctx context.Context, entry domain.GifCatalogEntry) (domain.GifCatalogEntry, error)
	// ListGifCatalog returns entries ordered by (sort_order, id).
	// onlyEnabled=true is what @gif serves. limit>0 caps the result;
	// limit<=0 means unbounded, which is what @gif's filtering, the admin
	// panel and pack imports need.
	ListGifCatalog(ctx context.Context, onlyEnabled bool, limit int) ([]domain.GifCatalogEntry, error)
	// SetGifCatalogEnabled toggles whether an entry is served. changed=false
	// if the id doesn't exist.
	SetGifCatalogEnabled(ctx context.Context, id int64, enabled bool) (bool, error)
	// SetGifCatalogSortOrder rewrites an entry's display position.
	SetGifCatalogSortOrder(ctx context.Context, id int64, order int) (bool, error)
	// SetGifCatalogCategory sets (or clears, via "") an entry's category.
	// changed=false if the id doesn't exist.
	SetGifCatalogCategory(ctx context.Context, id int64, category string) (bool, error)
	// DeleteGifCatalogEntry removes an entry. The referenced document is left
	// alone -- catalog membership, not the document itself, is what's deleted.
	DeleteGifCatalogEntry(ctx context.Context, id int64) (bool, error)
	// GifCatalogEntry loads one entry (found=false if the id doesn't exist).
	GifCatalogEntry(ctx context.Context, id int64) (domain.GifCatalogEntry, bool, error)
	// DeleteGifPack drops a pack's version record.
	DeleteGifPack(ctx context.Context, packID string) (bool, error)

	// GifPack returns the imported version record of one GIF pack.
	GifPack(ctx context.Context, packID string) (domain.GifPack, bool, error)
	// GifPacks lists every imported GIF pack.
	GifPacks(ctx context.Context) ([]domain.GifPack, error)
	// SaveGifPack records (inserts or replaces) a pack's imported version.
	SaveGifPack(ctx context.Context, pack domain.GifPack) error
	// GifCatalogDocumentSHA256 maps each given document id to the hex sha256
	// of its stored bytes. A document whose row or bytes are gone is absent.
	GifCatalogDocumentSHA256(ctx context.Context, documentIDs []int64) (map[int64]string, error)
	// PutGifCatalogPackEntry inserts entry, or -- when an entry with its id
	// exists -- updates its title, document, category, sort order and pack
	// fields (the enabled flag and creator stay as they are). Inserts are
	// subject to the catalog size cap.
	PutGifCatalogPackEntry(ctx context.Context, entry domain.GifCatalogEntry) (domain.GifCatalogEntry, error)
}
