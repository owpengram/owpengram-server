package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/postgres/sqlcgen"
)

var _ store.GalleryWallpaperStore = (*GalleryWallpaperStore)(nil)

// galleryWallpaperDB is a pool: plain statements plus transactions.
type galleryWallpaperDB interface {
	sqlcgen.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// GalleryWallpaperStore implements store.GalleryWallpaperStore on PostgreSQL
// (tables gallery_wallpapers and gallery_wallpaper_state, migration
// 20261214300000_gallery_wallpapers).
type GalleryWallpaperStore struct {
	db galleryWallpaperDB
}

// NewGalleryWallpaperStore creates the store on a pool.
func NewGalleryWallpaperStore(db galleryWallpaperDB) *GalleryWallpaperStore {
	return &GalleryWallpaperStore{db: db}
}

// archiveSeedBatch keeps one archive INSERT well under the bind-parameter
// limit (11 per row).
const archiveSeedBatch = 400

const galleryWallpaperColumns = `id, access_hash, slug, kind, seed, document, aliases, pattern, dark, settings, "position", hidden, deleted_at, created_at`

// ListGalleryWallpapers implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) ListGalleryWallpapers(ctx context.Context) (domain.GalleryWallpaperSnapshot, error) {
	var out domain.GalleryWallpaperSnapshot
	err := s.db.QueryRow(ctx, `SELECT customized FROM gallery_wallpaper_state WHERE id = 1`).Scan(&out.Customized)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return domain.GalleryWallpaperSnapshot{}, fmt.Errorf("get gallery wallpaper state: %w", err)
	}
	rows, err := s.db.Query(ctx, `SELECT `+galleryWallpaperColumns+` FROM gallery_wallpapers ORDER BY "position", id`)
	if err != nil {
		return domain.GalleryWallpaperSnapshot{}, fmt.Errorf("list gallery wallpapers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		wp, err := scanGalleryWallpaper(rows)
		if err != nil {
			return domain.GalleryWallpaperSnapshot{}, err
		}
		out.Wallpapers = append(out.Wallpapers, wp)
	}
	if err := rows.Err(); err != nil {
		return domain.GalleryWallpaperSnapshot{}, fmt.Errorf("list gallery wallpapers: %w", err)
	}
	return out, nil
}

// ArchiveSeedWallpapers implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) ArchiveSeedWallpapers(ctx context.Context, entries []domain.GalleryWallpaper) (int, error) {
	inserted := 0
	for start := 0; start < len(entries); start += archiveSeedBatch {
		end := min(start+archiveSeedBatch, len(entries))
		n, err := s.archiveSeedBatch(ctx, entries[start:end])
		if err != nil {
			return inserted, err
		}
		inserted += n
	}
	return inserted, nil
}

func (s *GalleryWallpaperStore) archiveSeedBatch(ctx context.Context, entries []domain.GalleryWallpaper) (int, error) {
	if len(entries) == 0 {
		return 0, nil
	}
	values := make([]string, 0, len(entries))
	args := make([]any, 0, len(entries)*11)
	for _, wp := range entries {
		if wp.ID == 0 || wp.Kind != domain.GalleryWallpaperSeed || len(wp.SeedData) == 0 {
			return 0, domain.ErrGalleryWallpaperInvalid
		}
		settings, err := encodeUserWallpaperSettings(wp.Settings)
		if err != nil {
			return 0, err
		}
		aliases := wp.Aliases
		if aliases == nil {
			aliases = []string{}
		}
		n := len(args)
		values = append(values, fmt.Sprintf("($%d::bigint, $%d::bigint, $%d::text, $%d::jsonb, $%d::text[], $%d::boolean, $%d::boolean, $%d::jsonb, $%d::integer, $%d::boolean, $%d::boolean)",
			n+1, n+2, n+3, n+4, n+5, n+6, n+7, n+8, n+9, n+10, n+11))
		args = append(args, wp.ID, wp.AccessHash, wp.Slug, wp.SeedData, aliases, wp.Pattern, wp.Dark, settings, wp.Position, wp.Hidden, wp.Deleted)
	}
	rows, err := s.db.Query(ctx, `
INSERT INTO gallery_wallpapers AS g (id, access_hash, slug, kind, seed, aliases, pattern, dark, settings, "position", hidden, deleted_at)
SELECT v.id, v.access_hash, v.slug, 'seed', v.seed, v.aliases, v.pattern, v.dark, v.settings, v.pos, v.hidden,
       CASE WHEN v.deleted THEN now() END
FROM (VALUES `+strings.Join(values, ", ")+`) AS v(id, access_hash, slug, seed, aliases, pattern, dark, settings, pos, hidden, deleted)
ON CONFLICT (id) DO UPDATE
SET aliases = ARRAY(SELECT DISTINCT a FROM unnest(g.aliases || EXCLUDED.aliases) AS a ORDER BY a)
WHERE NOT (EXCLUDED.aliases <@ g.aliases)
RETURNING (xmax = 0) AS inserted`, args...)
	if err != nil {
		return 0, fmt.Errorf("archive seed wallpapers: %w", err)
	}
	defer rows.Close()
	inserted := 0
	for rows.Next() {
		var fresh bool
		if err := rows.Scan(&fresh); err != nil {
			return 0, fmt.Errorf("archive seed wallpapers: %w", err)
		}
		if fresh {
			inserted++
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("archive seed wallpapers: %w", err)
	}
	return inserted, nil
}

// CustomizeGalleryWallpapers implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) CustomizeGalleryWallpapers(ctx context.Context, layout []domain.GalleryWallpaper) (switched bool, err error) {
	ids := make([]int64, 0, len(layout))
	positions := make([]int32, 0, len(layout))
	patterns := make([]bool, 0, len(layout))
	darks := make([]bool, 0, len(layout))
	settings := make([]*string, 0, len(layout))
	for i, wp := range layout {
		if wp.ID == 0 || wp.Kind != domain.GalleryWallpaperSeed {
			return false, domain.ErrGalleryWallpaperInvalid
		}
		encoded, err := encodeUserWallpaperSettings(wp.Settings)
		if err != nil {
			return false, err
		}
		var text *string
		if encoded != nil {
			v := string(encoded)
			text = &v
		}
		ids = append(ids, wp.ID)
		positions = append(positions, int32(i))
		patterns = append(patterns, wp.Pattern)
		darks = append(darks, wp.Dark)
		settings = append(settings, text)
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("customize gallery wallpapers: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		}
	}()
	if _, err = tx.Exec(ctx, `INSERT INTO gallery_wallpaper_state (id, customized) VALUES (1, false) ON CONFLICT (id) DO NOTHING`); err != nil {
		return false, fmt.Errorf("customize gallery wallpapers: %w", err)
	}
	var customized bool
	if err = tx.QueryRow(ctx, `SELECT customized FROM gallery_wallpaper_state WHERE id = 1 FOR UPDATE`).Scan(&customized); err != nil {
		return false, fmt.Errorf("customize gallery wallpapers: %w", err)
	}
	if customized {
		if err = tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("customize gallery wallpapers: %w", err)
		}
		return false, nil
	}
	if _, err = tx.Exec(ctx, `
UPDATE gallery_wallpapers g
SET "position" = u.pos, hidden = false, deleted_at = NULL, pattern = u.pattern, dark = u.dark, settings = u.settings::jsonb
FROM unnest($1::bigint[], $2::integer[], $3::boolean[], $4::boolean[], $5::text[]) AS u(id, pos, pattern, dark, settings)
WHERE g.id = u.id AND g.kind = 'seed'`, ids, positions, patterns, darks, settings); err != nil {
		return false, fmt.Errorf("customize gallery wallpapers: lay out defaults: %w", err)
	}
	if _, err = tx.Exec(ctx, `
UPDATE gallery_wallpapers SET deleted_at = now()
WHERE kind = 'seed' AND deleted_at IS NULL AND NOT (id = ANY($1::bigint[]))`, ids); err != nil {
		return false, fmt.Errorf("customize gallery wallpapers: retire archived seeds: %w", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE gallery_wallpaper_state SET customized = true, updated_at = now() WHERE id = 1`); err != nil {
		return false, fmt.Errorf("customize gallery wallpapers: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("customize gallery wallpapers: %w", err)
	}
	return true, nil
}

// CreateGalleryWallpaper implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) CreateGalleryWallpaper(ctx context.Context, wp domain.GalleryWallpaper) (domain.GalleryWallpaper, error) {
	if wp.ID == 0 || (wp.Kind != domain.GalleryWallpaperImage && wp.Kind != domain.GalleryWallpaperFill) ||
		(wp.Kind == domain.GalleryWallpaperImage && (wp.Document == nil || wp.Document.ID == 0)) {
		return domain.GalleryWallpaper{}, domain.ErrGalleryWallpaperInvalid
	}
	var document []byte
	if wp.Kind == domain.GalleryWallpaperImage {
		var err error
		if document, err = json.Marshal(wp.Document); err != nil {
			return domain.GalleryWallpaper{}, fmt.Errorf("encode gallery wallpaper document: %w", err)
		}
	}
	settings, err := encodeUserWallpaperSettings(wp.Settings)
	if err != nil {
		return domain.GalleryWallpaper{}, err
	}
	createdAt := time.Now()
	if wp.CreatedAt > 0 {
		createdAt = time.Unix(wp.CreatedAt, 0)
	}
	_, err = s.db.Exec(ctx, `
INSERT INTO gallery_wallpapers (id, access_hash, slug, kind, document, pattern, dark, settings, "position", hidden, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		wp.ID, wp.AccessHash, wp.Slug, string(wp.Kind), document, wp.Pattern, wp.Dark, settings, wp.Position, wp.Hidden, createdAt)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.GalleryWallpaper{}, domain.ErrWallpaperConflict
		}
		return domain.GalleryWallpaper{}, fmt.Errorf("insert gallery wallpaper: %w", err)
	}
	wp.Deleted = false
	wp.SeedData = nil
	wp.Aliases = nil
	wp.CreatedAt = createdAt.Unix()
	return wp.Clone(), nil
}

// UpdateGalleryWallpaper implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) UpdateGalleryWallpaper(ctx context.Context, id int64, edit domain.GalleryWallpaperEdit) (bool, error) {
	settings, err := encodeUserWallpaperSettings(edit.Settings)
	if err != nil {
		return false, err
	}
	tag, err := s.db.Exec(ctx, `
UPDATE gallery_wallpapers SET dark = $2, settings = $3
WHERE id = $1 AND deleted_at IS NULL`, id, edit.Dark, settings)
	if err != nil {
		return false, fmt.Errorf("update gallery wallpaper: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// SetGalleryWallpaperHidden implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) SetGalleryWallpaperHidden(ctx context.Context, id int64, hidden bool) (bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE gallery_wallpapers SET hidden = $2 WHERE id = $1 AND deleted_at IS NULL`, id, hidden)
	if err != nil {
		return false, fmt.Errorf("set gallery wallpaper hidden: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// SetGalleryWallpaperOrder implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) SetGalleryWallpaperOrder(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id == 0 || seen[id] {
			return domain.ErrGalleryWallpaperInvalid
		}
		seen[id] = true
	}
	// The count check and the update are one statement, so an unknown (or
	// deleted) id changes nothing.
	var updated, live int64
	err := s.db.QueryRow(ctx, `
WITH wanted AS (
    SELECT o.id, (o.ord - 1)::integer AS pos
    FROM unnest($1::bigint[]) WITH ORDINALITY AS o(id, ord)
), live AS (
    SELECT w.id FROM wanted w JOIN gallery_wallpapers g ON g.id = w.id AND g.deleted_at IS NULL
), upd AS (
    UPDATE gallery_wallpapers g SET "position" = w.pos
    FROM wanted w
    WHERE g.id = w.id AND g.deleted_at IS NULL
      AND (SELECT count(*) FROM live) = (SELECT count(*) FROM wanted)
    RETURNING g.id
)
SELECT (SELECT count(*) FROM upd), (SELECT count(*) FROM live)`, ids).Scan(&updated, &live)
	if err != nil {
		return fmt.Errorf("set gallery wallpaper order: %w", err)
	}
	if live != int64(len(ids)) || updated != int64(len(ids)) {
		return domain.ErrGalleryWallpaperNotFound
	}
	return nil
}

// DeleteGalleryWallpaper implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) DeleteGalleryWallpaper(ctx context.Context, id int64) (bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE gallery_wallpapers SET deleted_at = now() WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return false, fmt.Errorf("delete gallery wallpaper: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// ResetGalleryWallpapers implements store.GalleryWallpaperStore. One
// statement, so the gallery never ends up half reset.
func (s *GalleryWallpaperStore) ResetGalleryWallpapers(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `
WITH state AS (
    INSERT INTO gallery_wallpaper_state (id, customized, updated_at) VALUES (1, false, now())
    ON CONFLICT (id) DO UPDATE SET customized = false, updated_at = now()
)
UPDATE gallery_wallpapers SET deleted_at = now()
WHERE kind <> 'seed' AND deleted_at IS NULL`); err != nil {
		return fmt.Errorf("reset gallery wallpapers: %w", err)
	}
	return nil
}

func scanGalleryWallpaper(row pgx.Row) (domain.GalleryWallpaper, error) {
	var (
		wp        domain.GalleryWallpaper
		kind      string
		seed      []byte
		document  []byte
		settings  []byte
		deletedAt *time.Time
		createdAt time.Time
	)
	if err := row.Scan(&wp.ID, &wp.AccessHash, &wp.Slug, &kind, &seed, &document, &wp.Aliases, &wp.Pattern, &wp.Dark, &settings,
		&wp.Position, &wp.Hidden, &deletedAt, &createdAt); err != nil {
		return domain.GalleryWallpaper{}, fmt.Errorf("scan gallery wallpaper: %w", err)
	}
	wp.Kind = domain.GalleryWallpaperKind(kind)
	if len(seed) > 0 && string(seed) != "null" {
		wp.SeedData = seed
	}
	if len(document) > 0 && string(document) != "null" {
		var doc domain.Document
		if err := json.Unmarshal(document, &doc); err != nil {
			return domain.GalleryWallpaper{}, fmt.Errorf("decode gallery wallpaper document: %w", err)
		}
		wp.Document = &doc
	}
	if len(wp.Aliases) == 0 {
		wp.Aliases = nil
	}
	var err error
	if wp.Settings, err = decodeUserWallpaperSettings(settings); err != nil {
		return domain.GalleryWallpaper{}, err
	}
	wp.Deleted = deletedAt != nil
	wp.CreatedAt = createdAt.Unix()
	return wp, nil
}
