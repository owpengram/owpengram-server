package gifpack

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"sync"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Store is the catalog persistence an import needs
// (postgres.GifCatalogStore satisfies it).
type Store interface {
	GifPack(ctx context.Context, packID string) (domain.GifPack, bool, error)
	SaveGifPack(ctx context.Context, pack domain.GifPack) error
	ListGifCatalog(ctx context.Context, onlyEnabled bool, limit int) ([]domain.GifCatalogEntry, error)
	// GifCatalogDocumentSHA256 returns the hex sha256 of each document's
	// stored bytes; a document whose bytes are gone is absent from the map.
	GifCatalogDocumentSHA256(ctx context.Context, documentIDs []int64) (map[int64]string, error)
	// PutGifCatalogPackEntry inserts the entry, or updates title, document,
	// category, sort order and pack fields of the entry with the same id.
	PutGifCatalogPackEntry(ctx context.Context, entry domain.GifCatalogEntry) (domain.GifCatalogEntry, error)
	DeleteGifCatalogEntry(ctx context.Context, id int64) (bool, error)
	// DeleteGifPack drops a pack's version record (Folder.Remove).
	DeleteGifPack(ctx context.Context, packID string) (bool, error)
}

// Media stores one pack GIF as a document (files.Service satisfies it).
type Media interface {
	ImportGifPackDocument(ctx context.Context, fileName string, data []byte, width, height int, duration float64) (domain.Document, error)
}

// Status is what an import did with a pack.
type Status string

const (
	// StatusImported: first import of the pack.
	StatusImported Status = "imported"
	// StatusUpgraded: a newer version replaced the imported one.
	StatusUpgraded Status = "upgraded"
	// StatusRepaired: same version, but some of its GIFs had gone missing
	// from the catalog and were restored.
	StatusRepaired Status = "repaired"
	// StatusUpToDate: this version is already fully imported; nothing read.
	StatusUpToDate Status = "up_to_date"
	// StatusOlder: the server already has a newer version; pack ignored.
	StatusOlder Status = "older_version_ignored"
)

// ErrVersionContentChanged refuses a pack whose pack.json differs from the
// imported one while carrying the same version: an author forgot the bump.
var ErrVersionContentChanged = errors.New("pack content changed without a version bump")

// ErrFileTooLarge marks a pack GIF file over MaxFileSize.
var ErrFileTooLarge = errors.New("pack GIF file is over the size limit")

func fileTooLarge(file string, size int64) error {
	return fmt.Errorf("%s is %.1f MB, over the %d MB limit for a pack GIF: %w",
		file, float64(size)/(1<<20), MaxFileSize>>20, ErrFileTooLarge)
}

// Result reports one pack import. Counts describe what was (or, for a dry
// run, would be) done.
type Result struct {
	PackID      string `json:"pack_id"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	FromVersion int    `json:"from_version,omitempty"`
	Source      string `json:"source"`
	Status      Status `json:"status"`
	DryRun      bool   `json:"dry_run,omitempty"`
	// Uploaded GIFs became new documents.
	Uploaded int `json:"uploaded"`
	// Reused GIFs kept the document the catalog already had for that
	// content (by sha256) -- no new document, saved GIFs stay the same file.
	Reused int `json:"reused"`
	// Adopted catalog entries were made before packs existed (or uploaded in
	// the panel) and now belong to the pack.
	Adopted int `json:"adopted"`
	// Removed entries of this pack are no longer in it.
	Removed int `json:"removed"`
	// LegacyRemoved entries without a pack were duplicates of a pack GIF's
	// content or pointed at a document whose bytes are gone.
	LegacyRemoved int    `json:"legacy_removed"`
	Error         string `json:"error,omitempty"`
}

// Importer applies GIF packs to the catalog.
type Importer struct {
	store Store
	media Media
	log   *zap.Logger
	now   func() time.Time
	// mu serializes imports: the start-up import and one an operator starts
	// from the admin panel must not interleave.
	mu sync.Mutex
}

// NewImporter wires an importer. log may be nil.
func NewImporter(store Store, media Media, log *zap.Logger) *Importer {
	if log == nil {
		log = zap.NewNop()
	}
	return &Importer{store: store, media: media, log: log, now: time.Now}
}

// ImportDir imports every pack ScanDir finds in dir. A pack that fails is
// reported in its Result (and logged); the others still import.
func (im *Importer) ImportDir(ctx context.Context, dir string, dryRun bool) ([]Result, error) {
	if im == nil || im.store == nil || im.media == nil {
		return nil, fmt.Errorf("gif pack importer is not configured")
	}
	im.mu.Lock()
	defer im.mu.Unlock()
	packs, errs := ScanDir(dir)
	defer func() {
		for _, p := range packs {
			_ = p.Close()
		}
	}()
	for _, err := range errs {
		im.log.Warn("gif pack skipped", zap.String("dir", dir), zap.Error(err))
	}
	results := make([]Result, 0, len(packs))
	for _, p := range packs {
		res, err := im.Import(ctx, p, dryRun)
		if err != nil {
			if ctx.Err() != nil {
				return results, ctx.Err()
			}
			res.Error = err.Error()
			im.log.Warn("gif pack import failed",
				zap.String("pack", p.Manifest.PackID), zap.Int("version", p.Manifest.Version),
				zap.String("source", p.Source), zap.Error(err))
		}
		results = append(results, res)
	}
	return results, nil
}

// Import applies one pack. It is idempotent: running it again with the same
// pack changes nothing. See the package doc for the upgrade rules.
//
// GIFs are matched by content: a GIF whose sha256 the catalog already holds
// reuses that document instead of uploading a second copy, and a catalog
// entry without a pack that holds the same content is adopted into the pack
// (keeping its id and enabled state). That is how a server whose catalog
// was filled before packs existed moves onto a pack without duplicating
// documents or touching anybody's saved GIFs.
func (im *Importer) Import(ctx context.Context, p *Pack, dryRun bool) (Result, error) {
	m := p.Manifest
	res := Result{PackID: m.PackID, Name: m.Name, Version: m.Version, Source: p.Source, DryRun: dryRun}
	// Every file is size-checked before anything else: a pack carrying an
	// oversized GIF is refused whole, never half-imported.
	for _, g := range m.Gifs {
		size, err := p.Assets.Size(g.File)
		if err != nil {
			return res, fmt.Errorf("gif %q: %w", g.ID, err)
		}
		if size > MaxFileSize {
			return res, fmt.Errorf("gif %q: %w", g.ID, fileTooLarge(g.File, size))
		}
	}
	prev, havePrev, err := im.store.GifPack(ctx, m.PackID)
	if err != nil {
		return res, err
	}
	switch {
	case !havePrev:
		res.Status = StatusImported
	case prev.Version > m.Version:
		res.Status, res.FromVersion = StatusOlder, prev.Version
		return res, nil
	case prev.Version == m.Version && prev.ManifestSHA256 != m.SHA256():
		res.FromVersion = prev.Version
		return res, fmt.Errorf("pack %s v%d: %w", m.PackID, m.Version, ErrVersionContentChanged)
	case prev.Version == m.Version:
		res.Status, res.FromVersion = StatusUpToDate, prev.Version
	default:
		res.Status, res.FromVersion = StatusUpgraded, prev.Version
	}

	entries, err := im.store.ListGifCatalog(ctx, false, 0)
	if err != nil {
		return res, err
	}
	docIDs := make([]int64, 0, len(entries))
	for _, e := range entries {
		docIDs = append(docIDs, e.DocumentID)
	}
	shaByDoc, err := im.store.GifCatalogDocumentSHA256(ctx, docIDs)
	if err != nil {
		return res, err
	}

	byItem := map[string]domain.GifCatalogEntry{}
	docBySHA := map[string]int64{}
	legacyBySHA := map[string][]domain.GifCatalogEntry{}
	for _, e := range entries {
		sha, alive := shaByDoc[e.DocumentID]
		if alive {
			if _, ok := docBySHA[sha]; !ok {
				docBySHA[sha] = e.DocumentID
			}
		}
		if e.PackID == m.PackID {
			byItem[e.PackItemID] = e
		} else if e.PackID == "" && alive {
			legacyBySHA[sha] = append(legacyBySHA[sha], e)
		}
	}

	if res.Status == StatusUpToDate {
		if packIsComplete(m, byItem, shaByDoc) {
			return res, nil
		}
		res.Status = StatusRepaired
	}

	keep := make(map[int64]bool, len(m.Gifs))
	packSHAs := make(map[string]bool, len(m.Gifs))
	for i, g := range m.Gifs {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		packSHAs[g.SHA256] = true
		entry, exists := byItem[g.ID]
		if !exists {
			if legacy := legacyBySHA[g.SHA256]; len(legacy) > 0 {
				entry, exists = legacy[0], true
				legacyBySHA[g.SHA256] = legacy[1:]
				res.Adopted++
			}
		}
		docID, reuse := docBySHA[g.SHA256]
		if exists && shaByDoc[entry.DocumentID] == g.SHA256 {
			// An entry already holding this GIF keeps its own document,
			// even when another entry holds a copy with the same bytes.
			docID, reuse = entry.DocumentID, true
		}
		if exists && entry.PackID == m.PackID && entry.PackItemID == g.ID && shaByDoc[entry.DocumentID] == g.SHA256 &&
			entry.Title == g.Title && entry.Category == g.Category && entry.SortOrder == i {
			keep[entry.ID] = true
			continue // already exactly this GIF
		}
		if reuse {
			res.Reused++
		} else {
			res.Uploaded++
		}
		if dryRun {
			if exists {
				keep[entry.ID] = true
			}
			continue
		}
		if !reuse {
			doc, err := im.upload(ctx, g, p.Assets)
			if err != nil {
				return res, err
			}
			docID = doc.ID
			docBySHA[g.SHA256] = doc.ID
		}
		if !exists {
			entry = domain.GifCatalogEntry{ID: newEntryID(), Enabled: g.IsEnabled(), CreatedBy: "gif pack " + m.PackID}
		}
		entry.Title, entry.Category, entry.SortOrder = g.Title, g.Category, i
		entry.DocumentID, entry.PackID, entry.PackItemID = docID, m.PackID, g.ID
		saved, err := im.store.PutGifCatalogPackEntry(ctx, entry)
		if err != nil {
			return res, fmt.Errorf("gif %q: %w", g.ID, err)
		}
		keep[saved.ID] = true
	}

	for _, e := range entries {
		if keep[e.ID] {
			continue
		}
		drop := false
		switch {
		case e.PackID == m.PackID:
			drop = true
			res.Removed++
		case e.PackID == "":
			sha, alive := shaByDoc[e.DocumentID]
			if !alive || packSHAs[sha] {
				drop = true
				res.LegacyRemoved++
			}
		}
		if !drop || dryRun {
			continue
		}
		// Only the catalog entry goes: the document stays, so a GIF someone
		// saved or sent keeps working. A document nothing holds any more is
		// left to the storage retention sweep.
		if _, err := im.store.DeleteGifCatalogEntry(ctx, e.ID); err != nil {
			return res, err
		}
	}

	if dryRun {
		return res, nil
	}
	if err := im.store.SaveGifPack(ctx, domain.GifPack{
		PackID: m.PackID, Name: m.Name, Author: m.Author, Description: m.Description,
		Version: m.Version, ManifestSHA256: m.SHA256(), GifCount: len(m.Gifs),
		Source: p.Source, ImportedAt: im.now().UTC(),
	}); err != nil {
		return res, err
	}
	im.log.Info("gif pack imported",
		zap.String("pack", m.PackID), zap.Int("version", m.Version), zap.String("status", string(res.Status)),
		zap.Int("uploaded", res.Uploaded), zap.Int("reused", res.Reused), zap.Int("adopted", res.Adopted),
		zap.Int("removed", res.Removed), zap.Int("legacy_removed", res.LegacyRemoved))
	return res, nil
}

// packIsComplete reports whether every GIF of m has its catalog entry with
// live bytes of the right content. Storage eviction can purge a catalog
// document (and its entry); an incomplete pack is then re-imported on the
// next start instead of staying short until the next version.
func packIsComplete(m Manifest, byItem map[string]domain.GifCatalogEntry, shaByDoc map[int64]string) bool {
	if len(byItem) != len(m.Gifs) {
		return false
	}
	for _, g := range m.Gifs {
		e, ok := byItem[g.ID]
		if !ok || shaByDoc[e.DocumentID] != g.SHA256 {
			return false
		}
	}
	return true
}

func (im *Importer) upload(ctx context.Context, g Gif, assets Assets) (domain.Document, error) {
	data, err := readGif(g, assets)
	if err != nil {
		return domain.Document{}, err
	}
	doc, err := im.media.ImportGifPackDocument(ctx, path.Base(g.File), data, g.Width, g.Height, g.Duration)
	if err != nil {
		return domain.Document{}, fmt.Errorf("gif %q: %w", g.ID, err)
	}
	return doc, nil
}

// readGif reads one pack GIF and checks it is the file the manifest
// describes: its sha256 and an MP4 container.
func readGif(g Gif, assets Assets) ([]byte, error) {
	data, err := assets.Open(g.File)
	if err != nil {
		return nil, fmt.Errorf("gif %q: %w", g.ID, err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != g.SHA256 {
		return nil, fmt.Errorf("gif %q: %s does not match its sha256", g.ID, g.File)
	}
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return nil, fmt.Errorf("gif %q: %s is not an MP4", g.ID, g.File)
	}
	return data, nil
}

// Verify reads every GIF of p and checks its size limit, sha256 and MP4
// container -- everything Import would find wrong only halfway through. An
// uploaded pack is verified before it is offered for import.
func Verify(ctx context.Context, p *Pack) error {
	for _, g := range p.Manifest.Gifs {
		if err := ctx.Err(); err != nil {
			return err
		}
		size, err := p.Assets.Size(g.File)
		if err != nil {
			return fmt.Errorf("gif %q: %w", g.ID, err)
		}
		if size > MaxFileSize {
			return fmt.Errorf("gif %q: %w", g.ID, fileTooLarge(g.File, size))
		}
		if _, err := readGif(g, p.Assets); err != nil {
			return err
		}
	}
	return nil
}

func newEntryID() int64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return time.Now().UnixNano()
	}
	return int64(binary.LittleEndian.Uint64(b[:]) & (1<<63 - 1))
}
