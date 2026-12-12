package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/postgres/sqlcgen"
)

var _ store.UserWallpaperStore = (*UserWallpaperStore)(nil)

// UserWallpaperStore implements store.UserWallpaperStore on PostgreSQL
// (tables user_wallpapers and user_wallpaper_saves, migration
// 20261212200200_user_wallpapers).
type UserWallpaperStore struct {
	db sqlcgen.DBTX
}

// NewUserWallpaperStore creates the store on a pool (or transaction).
func NewUserWallpaperStore(db sqlcgen.DBTX) *UserWallpaperStore {
	return &UserWallpaperStore{db: db}
}

const userWallpaperColumns = `w.id, w.access_hash, w.slug, w.owner_user_id, w.document, w.settings, w.for_chat, w.created_at`

// CreateUserWallpaper implements store.UserWallpaperStore.
func (s *UserWallpaperStore) CreateUserWallpaper(ctx context.Context, wp domain.UserWallpaper) (domain.UserWallpaper, error) {
	if wp.ID == 0 || wp.OwnerUserID == 0 || wp.Slug == "" || wp.Document.ID == 0 {
		return domain.UserWallpaper{}, domain.ErrWallpaperFileInvalid
	}
	document, err := json.Marshal(wp.Document)
	if err != nil {
		return domain.UserWallpaper{}, fmt.Errorf("encode user wallpaper document: %w", err)
	}
	settings, err := encodeUserWallpaperSettings(wp.Settings)
	if err != nil {
		return domain.UserWallpaper{}, err
	}
	createdAt := time.Now()
	if wp.CreatedAt > 0 {
		createdAt = time.Unix(wp.CreatedAt, 0)
	}
	// A retried upload of the same file materializes the same document; the
	// owner+document conflict then returns the row the first attempt stored.
	tag, err := s.db.Exec(ctx, `
INSERT INTO user_wallpapers (id, access_hash, slug, owner_user_id, document_id, document, settings, for_chat, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (owner_user_id, document_id) DO NOTHING`,
		wp.ID, wp.AccessHash, wp.Slug, wp.OwnerUserID, wp.Document.ID, document, settings, wp.ForChat, createdAt)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.UserWallpaper{}, domain.ErrWallpaperConflict
		}
		return domain.UserWallpaper{}, fmt.Errorf("insert user wallpaper: %w", err)
	}
	if tag.RowsAffected() == 0 {
		existing, err := scanUserWallpaper(s.db.QueryRow(ctx, `
SELECT `+userWallpaperColumns+`
FROM user_wallpapers w
WHERE w.owner_user_id = $1 AND w.document_id = $2`, wp.OwnerUserID, wp.Document.ID))
		if err != nil {
			return domain.UserWallpaper{}, fmt.Errorf("get retried user wallpaper: %w", err)
		}
		return existing, nil
	}
	wp.CreatedAt = createdAt.Unix()
	return wp, nil
}

// GetUserWallpaper implements store.UserWallpaperStore.
func (s *UserWallpaperStore) GetUserWallpaper(ctx context.Context, id int64) (domain.UserWallpaper, bool, error) {
	if id == 0 {
		return domain.UserWallpaper{}, false, nil
	}
	wp, err := scanUserWallpaper(s.db.QueryRow(ctx, `SELECT `+userWallpaperColumns+` FROM user_wallpapers w WHERE w.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.UserWallpaper{}, false, nil
	}
	if err != nil {
		return domain.UserWallpaper{}, false, fmt.Errorf("get user wallpaper: %w", err)
	}
	return wp, true, nil
}

// GetUserWallpaperBySlug implements store.UserWallpaperStore.
func (s *UserWallpaperStore) GetUserWallpaperBySlug(ctx context.Context, slug string) (domain.UserWallpaper, bool, error) {
	if slug == "" {
		return domain.UserWallpaper{}, false, nil
	}
	wp, err := scanUserWallpaper(s.db.QueryRow(ctx, `SELECT `+userWallpaperColumns+` FROM user_wallpapers w WHERE w.slug = $1`, slug))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.UserWallpaper{}, false, nil
	}
	if err != nil {
		return domain.UserWallpaper{}, false, fmt.Errorf("get user wallpaper by slug: %w", err)
	}
	return wp, true, nil
}

// SaveUserWallpaper implements store.UserWallpaperStore.
func (s *UserWallpaperStore) SaveUserWallpaper(ctx context.Context, userID, wallpaperID int64, settings domain.WallpaperSettings) error {
	if userID == 0 || wallpaperID == 0 {
		return domain.ErrWallpaperNotFound
	}
	encoded, err := encodeUserWallpaperSettings(settings)
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `
INSERT INTO user_wallpaper_saves (user_id, wallpaper_id, settings, saved_at)
SELECT $1, w.id, $3, clock_timestamp()
FROM user_wallpapers w
WHERE w.id = $2
ON CONFLICT (user_id, wallpaper_id) DO UPDATE
SET settings = EXCLUDED.settings,
    saved_at = EXCLUDED.saved_at`, userID, wallpaperID, encoded)
	if err != nil {
		return fmt.Errorf("save user wallpaper: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrWallpaperNotFound
	}
	return nil
}

// UnsaveUserWallpaper implements store.UserWallpaperStore.
func (s *UserWallpaperStore) UnsaveUserWallpaper(ctx context.Context, userID, wallpaperID int64) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM user_wallpaper_saves WHERE user_id = $1 AND wallpaper_id = $2`, userID, wallpaperID); err != nil {
		return fmt.Errorf("unsave user wallpaper: %w", err)
	}
	return nil
}

// ListSavedUserWallpapers implements store.UserWallpaperStore.
func (s *UserWallpaperStore) ListSavedUserWallpapers(ctx context.Context, userID int64) ([]domain.SavedUserWallpaper, error) {
	if userID == 0 {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
SELECT `+userWallpaperColumns+`, sv.settings, sv.saved_at
FROM user_wallpaper_saves sv
JOIN user_wallpapers w ON w.id = sv.wallpaper_id
WHERE sv.user_id = $1
ORDER BY sv.saved_at DESC, sv.wallpaper_id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list saved user wallpapers: %w", err)
	}
	defer rows.Close()
	var out []domain.SavedUserWallpaper
	for rows.Next() {
		var (
			saved         domain.SavedUserWallpaper
			savedSettings []byte
			savedAt       time.Time
		)
		wp, err := scanUserWallpaperWith(rows, &savedSettings, &savedAt)
		if err != nil {
			return nil, fmt.Errorf("scan saved user wallpaper: %w", err)
		}
		saved.Wallpaper = wp
		if saved.Settings, err = decodeUserWallpaperSettings(savedSettings); err != nil {
			return nil, err
		}
		saved.SavedAt = savedAt.Unix()
		out = append(out, saved)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list saved user wallpapers: %w", err)
	}
	return out, nil
}

// ResetSavedUserWallpapers implements store.UserWallpaperStore.
func (s *UserWallpaperStore) ResetSavedUserWallpapers(ctx context.Context, userID int64) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM user_wallpaper_saves WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("reset saved user wallpapers: %w", err)
	}
	return nil
}

func scanUserWallpaper(row pgx.Row) (domain.UserWallpaper, error) {
	return scanUserWallpaperWith(row)
}

func scanUserWallpaperWith(row pgx.Row, extra ...any) (domain.UserWallpaper, error) {
	var (
		wp        domain.UserWallpaper
		document  []byte
		settings  []byte
		createdAt time.Time
	)
	dest := append([]any{&wp.ID, &wp.AccessHash, &wp.Slug, &wp.OwnerUserID, &document, &settings, &wp.ForChat, &createdAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return domain.UserWallpaper{}, err
	}
	if err := json.Unmarshal(document, &wp.Document); err != nil {
		return domain.UserWallpaper{}, fmt.Errorf("decode user wallpaper document: %w", err)
	}
	var err error
	if wp.Settings, err = decodeUserWallpaperSettings(settings); err != nil {
		return domain.UserWallpaper{}, err
	}
	wp.CreatedAt = createdAt.Unix()
	return wp, nil
}

// encodeUserWallpaperSettings returns nil (SQL NULL) for empty settings.
func encodeUserWallpaperSettings(settings domain.WallpaperSettings) ([]byte, error) {
	if settings.Empty() {
		return nil, nil
	}
	b, err := json.Marshal(settings)
	if err != nil {
		return nil, fmt.Errorf("encode user wallpaper settings: %w", err)
	}
	return b, nil
}

func decodeUserWallpaperSettings(b []byte) (domain.WallpaperSettings, error) {
	var settings domain.WallpaperSettings
	if len(b) == 0 || string(b) == "null" {
		return settings, nil
	}
	if err := json.Unmarshal(b, &settings); err != nil {
		return domain.WallpaperSettings{}, fmt.Errorf("decode user wallpaper settings: %w", err)
	}
	return settings, nil
}
