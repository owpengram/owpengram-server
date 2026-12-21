package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store/postgres/sqlcgen"
)

type GifCatalogStore struct {
	db sqlcgen.DBTX
	// capacity is the catalog size cap (domain.MaxGifCatalogSize; tests
	// lower it).
	capacity int
}

func NewGifCatalogStore(db sqlcgen.DBTX) *GifCatalogStore {
	return &GifCatalogStore{db: db, capacity: domain.MaxGifCatalogSize}
}

// gifCatalogCreateLockKey serializes catalog inserts (pg_advisory_xact_lock),
// so the capacity check and the insert are one atomic step.
const gifCatalogCreateLockKey int64 = 0x6769666361746c67 // "gifcatlg"

const gifCatalogColumns = `id, title, document_id, enabled, sort_order, created_by, created_at, updated_at, source_filename, category, pack_id, pack_item_id`

func (s *GifCatalogStore) CreateGifCatalogEntry(ctx context.Context, entry domain.GifCatalogEntry) (domain.GifCatalogEntry, error) {
	if entry.ID == 0 || entry.DocumentID == 0 {
		return domain.GifCatalogEntry{}, fmt.Errorf("create gif catalog entry: id and document_id are required")
	}
	var out domain.GifCatalogEntry
	err := s.underCreateLock(ctx, func(db sqlcgen.DBTX) error {
		var err error
		out, err = s.insertGifCatalogEntry(ctx, db, entry)
		return err
	})
	return out, err
}

// underCreateLock runs fn in a transaction holding the catalog insert lock.
// Count-then-insert outside a lock let concurrent creates (two admin uploads,
// or an upload during a pack import) both see room for one more entry and
// push the catalog past the cap.
func (s *GifCatalogStore) underCreateLock(ctx context.Context, fn func(db sqlcgen.DBTX) error) error {
	beginner, ok := s.db.(txBeginner)
	if !ok {
		return fn(s.db)
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return fmt.Errorf("gif catalog begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, gifCatalogCreateLockKey); err != nil {
		return fmt.Errorf("gif catalog lock: %w", err)
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("gif catalog commit: %w", err)
	}
	return nil
}

func (s *GifCatalogStore) insertGifCatalogEntry(ctx context.Context, db sqlcgen.DBTX, entry domain.GifCatalogEntry) (domain.GifCatalogEntry, error) {
	var count int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM gif_catalog`).Scan(&count); err != nil {
		return domain.GifCatalogEntry{}, fmt.Errorf("count gif catalog entries: %w", err)
	}
	if count >= int64(s.capacity) {
		return domain.GifCatalogEntry{}, domain.ErrGifCatalogFull
	}
	row := db.QueryRow(ctx, `
INSERT INTO gif_catalog (id, title, document_id, enabled, sort_order, created_by, source_filename, category, pack_id, pack_item_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING `+gifCatalogColumns,
		entry.ID, entry.Title, entry.DocumentID, entry.Enabled, entry.SortOrder, entry.CreatedBy,
		entry.SourceFilename, entry.Category, entry.PackID, entry.PackItemID)
	out, err := scanGifCatalogEntry(row.Scan)
	if err != nil {
		return domain.GifCatalogEntry{}, fmt.Errorf("create gif catalog entry: %w", err)
	}
	return out, nil
}

func (s *GifCatalogStore) PutGifCatalogPackEntry(ctx context.Context, entry domain.GifCatalogEntry) (domain.GifCatalogEntry, error) {
	if entry.ID == 0 || entry.DocumentID == 0 || entry.PackID == "" || entry.PackItemID == "" {
		return domain.GifCatalogEntry{}, fmt.Errorf("put gif pack entry: id, document_id, pack_id and pack_item_id are required")
	}
	var out domain.GifCatalogEntry
	err := s.underCreateLock(ctx, func(db sqlcgen.DBTX) error {
		row := db.QueryRow(ctx, `
UPDATE gif_catalog
SET title = $2, document_id = $3, category = $4, sort_order = $5, pack_id = $6, pack_item_id = $7, updated_at = now()
WHERE id = $1
RETURNING `+gifCatalogColumns,
			entry.ID, entry.Title, entry.DocumentID, entry.Category, entry.SortOrder, entry.PackID, entry.PackItemID)
		var err error
		out, err = scanGifCatalogEntry(row.Scan)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("update gif pack entry: %w", err)
		}
		out, err = s.insertGifCatalogEntry(ctx, db, entry)
		return err
	})
	return out, err
}

func (s *GifCatalogStore) ListGifCatalog(ctx context.Context, onlyEnabled bool, limit int) ([]domain.GifCatalogEntry, error) {
	// Postgres treats LIMIT NULL as "no limit" -- a nil *int parameter gets
	// there without a second query string for the unbounded case.
	var limitParam *int
	if limit > 0 {
		limitParam = &limit
	}
	rows, err := s.db.Query(ctx, `
SELECT `+gifCatalogColumns+`
FROM gif_catalog
WHERE NOT $1 OR enabled
ORDER BY sort_order, id
LIMIT $2`, onlyEnabled, limitParam)
	if err != nil {
		return nil, fmt.Errorf("list gif catalog: %w", err)
	}
	defer rows.Close()
	out := make([]domain.GifCatalogEntry, 0)
	for rows.Next() {
		item, err := scanGifCatalogEntry(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan gif catalog entry: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *GifCatalogStore) SetGifCatalogEnabled(ctx context.Context, id int64, enabled bool) (bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE gif_catalog SET enabled = $2, updated_at = now() WHERE id = $1`, id, enabled)
	if err != nil {
		return false, fmt.Errorf("set gif catalog entry enabled: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *GifCatalogStore) SetGifCatalogSortOrder(ctx context.Context, id int64, order int) (bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE gif_catalog SET sort_order = $2, updated_at = now() WHERE id = $1`, id, order)
	if err != nil {
		return false, fmt.Errorf("set gif catalog entry sort order: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *GifCatalogStore) SetGifCatalogCategory(ctx context.Context, id int64, category string) (bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE gif_catalog SET category = $2, updated_at = now() WHERE id = $1`, id, category)
	if err != nil {
		return false, fmt.Errorf("set gif catalog entry category: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *GifCatalogStore) DeleteGifCatalogEntry(ctx context.Context, id int64) (bool, error) {
	tag, err := s.db.Exec(ctx, `DELETE FROM gif_catalog WHERE id = $1`, id)
	if err != nil {
		return false, fmt.Errorf("delete gif catalog entry: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *GifCatalogStore) GifCatalogDocumentSHA256(ctx context.Context, documentIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(documentIDs))
	if len(documentIDs) == 0 {
		return out, nil
	}
	keys := make([]string, 0, len(documentIDs))
	for _, id := range documentIDs {
		keys = append(keys, "doc:"+strconv.FormatInt(id, 10))
	}
	rows, err := s.db.Query(ctx, `
SELECT fb.location_key, encode(fb.sha256, 'hex')
FROM file_blobs fb
JOIN documents d ON 'doc:' || d.id = fb.location_key
WHERE fb.location_key = ANY($1) AND d.id = ANY($2) AND length(fb.sha256) = 32`, keys, documentIDs)
	if err != nil {
		return nil, fmt.Errorf("gif catalog document digests: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, sum string
		if err := rows.Scan(&key, &sum); err != nil {
			return nil, fmt.Errorf("scan gif catalog document digest: %w", err)
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(key, "doc:"), 10, 64)
		if err != nil {
			continue
		}
		out[id] = sum
	}
	return out, rows.Err()
}

const gifPackColumns = `pack_id, name, author, description, version, manifest_sha256, gif_count, source, imported_at`

func (s *GifCatalogStore) GifPack(ctx context.Context, packID string) (domain.GifPack, bool, error) {
	row := s.db.QueryRow(ctx, `SELECT `+gifPackColumns+` FROM gif_packs WHERE pack_id = $1`, packID)
	p, err := scanGifPack(row.Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.GifPack{}, false, nil
	}
	if err != nil {
		return domain.GifPack{}, false, fmt.Errorf("load gif pack: %w", err)
	}
	return p, true, nil
}

func (s *GifCatalogStore) GifPacks(ctx context.Context) ([]domain.GifPack, error) {
	rows, err := s.db.Query(ctx, `SELECT `+gifPackColumns+` FROM gif_packs ORDER BY pack_id`)
	if err != nil {
		return nil, fmt.Errorf("list gif packs: %w", err)
	}
	defer rows.Close()
	out := make([]domain.GifPack, 0)
	for rows.Next() {
		p, err := scanGifPack(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan gif pack: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *GifCatalogStore) SaveGifPack(ctx context.Context, p domain.GifPack) error {
	_, err := s.db.Exec(ctx, `
INSERT INTO gif_packs (pack_id, name, author, description, version, manifest_sha256, gif_count, source, imported_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (pack_id) DO UPDATE SET
    name = EXCLUDED.name, author = EXCLUDED.author, description = EXCLUDED.description,
    version = EXCLUDED.version, manifest_sha256 = EXCLUDED.manifest_sha256, gif_count = EXCLUDED.gif_count,
    source = EXCLUDED.source, imported_at = EXCLUDED.imported_at`,
		p.PackID, p.Name, p.Author, p.Description, p.Version, p.ManifestSHA256, p.GifCount, p.Source, p.ImportedAt)
	if err != nil {
		return fmt.Errorf("save gif pack: %w", err)
	}
	return nil
}

// DeleteGifPack drops a pack's version record; its catalog entries are the
// caller's to remove (gifpack.Folder.Remove).
func (s *GifCatalogStore) DeleteGifPack(ctx context.Context, packID string) (bool, error) {
	tag, err := s.db.Exec(ctx, `DELETE FROM gif_packs WHERE pack_id = $1`, packID)
	if err != nil {
		return false, fmt.Errorf("delete gif pack: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// GifCatalogEntry loads one catalog entry.
func (s *GifCatalogStore) GifCatalogEntry(ctx context.Context, id int64) (domain.GifCatalogEntry, bool, error) {
	row := s.db.QueryRow(ctx, `SELECT `+gifCatalogColumns+` FROM gif_catalog WHERE id = $1`, id)
	e, err := scanGifCatalogEntry(row.Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.GifCatalogEntry{}, false, nil
	}
	if err != nil {
		return domain.GifCatalogEntry{}, false, fmt.Errorf("load gif catalog entry: %w", err)
	}
	return e, true, nil
}

func scanGifPack(scan func(dest ...any) error) (domain.GifPack, error) {
	var p domain.GifPack
	err := scan(&p.PackID, &p.Name, &p.Author, &p.Description, &p.Version, &p.ManifestSHA256, &p.GifCount, &p.Source, &p.ImportedAt)
	return p, err
}

func scanGifCatalogEntry(scan func(dest ...any) error) (domain.GifCatalogEntry, error) {
	var e domain.GifCatalogEntry
	if err := scan(&e.ID, &e.Title, &e.DocumentID, &e.Enabled, &e.SortOrder, &e.CreatedBy, &e.CreatedAt, &e.UpdatedAt,
		&e.SourceFilename, &e.Category, &e.PackID, &e.PackItemID); err != nil {
		return domain.GifCatalogEntry{}, err
	}
	return e, nil
}
