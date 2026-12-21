package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store/postgres/sqlcgen"
)

// StickerPackStore is the persistence of sticker packs
// (internal/app/stickerpack): the installed versions and the writes an
// import makes to sticker sets and reactions.
type StickerPackStore struct {
	db sqlcgen.DBTX
	q  *sqlcgen.Queries
}

func NewStickerPackStore(db sqlcgen.DBTX) *StickerPackStore {
	return &StickerPackStore{db: db, q: sqlcgen.New(db)}
}

const stickerPackColumns = `pack_id, kind, name, author, description, version, manifest_sha256, set_count, item_count, source, imported_at`

func scanStickerPack(scan func(dest ...any) error) (domain.InstalledStickerPack, error) {
	var p domain.InstalledStickerPack
	err := scan(&p.PackID, &p.Kind, &p.Name, &p.Author, &p.Description, &p.Version, &p.ManifestSHA256,
		&p.SetCount, &p.ItemCount, &p.Source, &p.ImportedAt)
	return p, err
}

func (s *StickerPackStore) StickerPack(ctx context.Context, packID string) (domain.InstalledStickerPack, bool, error) {
	row := s.db.QueryRow(ctx, `SELECT `+stickerPackColumns+` FROM sticker_packs WHERE pack_id = $1`, packID)
	p, err := scanStickerPack(row.Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.InstalledStickerPack{}, false, nil
	}
	if err != nil {
		return domain.InstalledStickerPack{}, false, fmt.Errorf("sticker pack %s: %w", packID, err)
	}
	return p, true, nil
}

func (s *StickerPackStore) ListStickerPacks(ctx context.Context) ([]domain.InstalledStickerPack, error) {
	rows, err := s.db.Query(ctx, `SELECT `+stickerPackColumns+` FROM sticker_packs ORDER BY pack_id`)
	if err != nil {
		return nil, fmt.Errorf("list sticker packs: %w", err)
	}
	defer rows.Close()
	var out []domain.InstalledStickerPack
	for rows.Next() {
		p, err := scanStickerPack(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *StickerPackStore) SaveStickerPack(ctx context.Context, p domain.InstalledStickerPack, effects []domain.AvailableEffect) error {
	if effects == nil {
		effects = []domain.AvailableEffect{}
	}
	raw, err := json.Marshal(effects)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
INSERT INTO sticker_packs (`+stickerPackColumns+`, effects)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb)
ON CONFLICT (pack_id) DO UPDATE SET
  kind = EXCLUDED.kind, name = EXCLUDED.name, author = EXCLUDED.author,
  description = EXCLUDED.description, version = EXCLUDED.version,
  manifest_sha256 = EXCLUDED.manifest_sha256, set_count = EXCLUDED.set_count,
  item_count = EXCLUDED.item_count, source = EXCLUDED.source,
  imported_at = EXCLUDED.imported_at, effects = EXCLUDED.effects`,
		p.PackID, p.Kind, p.Name, p.Author, p.Description, p.Version, p.ManifestSHA256,
		p.SetCount, p.ItemCount, p.Source, p.ImportedAt, string(raw))
	if err != nil {
		return fmt.Errorf("save sticker pack %s: %w", p.PackID, err)
	}
	return nil
}

func (s *StickerPackStore) DeleteStickerPack(ctx context.Context, packID string) (bool, error) {
	tag, err := s.db.Exec(ctx, `DELETE FROM sticker_packs WHERE pack_id = $1`, packID)
	if err != nil {
		return false, fmt.Errorf("delete sticker pack %s: %w", packID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *StickerPackStore) SystemPackEffects(ctx context.Context) ([]domain.AvailableEffect, bool, error) {
	var raw string
	err := s.db.QueryRow(ctx, `SELECT effects::text FROM sticker_packs WHERE kind = 'system' ORDER BY pack_id LIMIT 1`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("system pack effects: %w", err)
	}
	var effects []domain.AvailableEffect
	if err := json.Unmarshal([]byte(raw), &effects); err != nil {
		return nil, false, fmt.Errorf("decode system pack effects: %w", err)
	}
	return effects, true, nil
}

func (s *StickerPackStore) querySets(ctx context.Context, where string, args ...any) ([]domain.StickerSet, error) {
	rows, err := s.db.Query(ctx, stickerSetSelectSQL+"WHERE "+where+" ORDER BY sort_order, id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.StickerSet
	for rows.Next() {
		set, err := scanStickerSet(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, set)
	}
	return out, rows.Err()
}

func (s *StickerPackStore) StickerSetsByID(ctx context.Context, ids []int64) (map[int64]domain.StickerSet, error) {
	out := make(map[int64]domain.StickerSet, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	sets, err := s.querySets(ctx, "id = ANY($1)", ids)
	if err != nil {
		return nil, fmt.Errorf("sticker sets by id: %w", err)
	}
	for _, set := range sets {
		out[set.ID] = set
	}
	return out, nil
}

func (s *StickerPackStore) StickerSetsOfPack(ctx context.Context, packID string) ([]domain.StickerSet, error) {
	sets, err := s.querySets(ctx, "pack_id = $1 AND deleted = false", packID)
	if err != nil {
		return nil, fmt.Errorf("sticker sets of pack %s: %w", packID, err)
	}
	return sets, nil
}

func (s *StickerPackStore) LiveShortNameOwners(ctx context.Context, shortNames []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(shortNames) == 0 {
		return out, nil
	}
	lower := make([]string, 0, len(shortNames))
	for _, n := range shortNames {
		lower = append(lower, strings.ToLower(n))
	}
	rows, err := s.db.Query(ctx, `
SELECT lower(short_name), id FROM sticker_sets
WHERE deleted = false AND short_name <> '' AND lower(short_name) = ANY($1)`, lower)
	if err != nil {
		return nil, fmt.Errorf("sticker set short names: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var id int64
		if err := rows.Scan(&name, &id); err != nil {
			return nil, err
		}
		out[name] = id
	}
	return out, rows.Err()
}

func (s *StickerPackStore) SystemKeyOwners(ctx context.Context, keys []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT system_key, id FROM sticker_sets WHERE system_key = ANY($1)`, keys)
	if err != nil {
		return nil, fmt.Errorf("sticker set system keys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var id int64
		if err := rows.Scan(&key, &id); err != nil {
			return nil, err
		}
		out[key] = id
	}
	return out, rows.Err()
}

func (s *StickerPackStore) Documents(ctx context.Context, ids []int64) (map[int64]domain.StickerPackDocumentState, error) {
	out := make(map[int64]domain.StickerPackDocumentState, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `
SELECT d.id, d.access_hash,
       COALESCE(CASE WHEN length(fb.sha256) = 32 THEN encode(fb.sha256, 'hex') END, ''),
       COALESCE(fb.size, 0)
FROM documents d
LEFT JOIN file_blobs fb ON fb.location_key = 'doc:' || d.id
WHERE d.id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("sticker pack documents: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var st domain.StickerPackDocumentState
		if err := rows.Scan(&id, &st.AccessHash, &st.BlobSHA256, &st.BlobSize); err != nil {
			return nil, err
		}
		out[id] = st
	}
	return out, rows.Err()
}

// PutPackStickerSet writes the whole row of a pack set: inserted, or
// replaced in place (a soft-deleted row is brought back). creator ids stay
// 0 (the importer refuses a user's or bot's set id), installed/archived
// come from the caller, which keeps the operator's archive choice.
func (s *StickerPackStore) PutPackStickerSet(ctx context.Context, set domain.StickerSet) error {
	thumbs, err := jsonArrayOrEmpty(set.Thumbs)
	if err != nil {
		return err
	}
	docIDs, err := jsonArrayOrEmpty(set.DocumentIDs)
	if err != nil {
		return err
	}
	packs, err := jsonArrayOrEmpty(set.Packs)
	if err != nil {
		return err
	}
	keywords, err := jsonArrayOrEmpty(set.Keywords)
	if err != nil {
		return err
	}
	return withTx(ctx, s.db, "put pack sticker set", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO sticker_sets (
  id, access_hash, short_name, title, count, hash, set_kind,
  official, animated, videos, emojis, masks, text_color, creator_user_id,
  installed, archived, deleted, installed_date,
  thumb_document_id, thumbs, thumb_dc_id, thumb_version,
  document_ids, packs, keywords, sort_order, system_key, software, updated_at,
  creator_bot_id, thumb_file_document_id, pack_id, featured_hidden
) VALUES (
  $1, $2, $3, $4, $5, $6, $7,
  $8, $9, $10, $11, $12, $13, 0,
  $14, $15, false, 0,
  $16, $17::jsonb, $18, $19,
  $20::jsonb, $21::jsonb, $22::jsonb, $23, $24, '', now(),
  0, 0, $25, $26
)
ON CONFLICT (id) DO UPDATE SET
  access_hash = EXCLUDED.access_hash, short_name = EXCLUDED.short_name, title = EXCLUDED.title,
  count = EXCLUDED.count, hash = EXCLUDED.hash, set_kind = EXCLUDED.set_kind,
  official = EXCLUDED.official, animated = EXCLUDED.animated, videos = EXCLUDED.videos,
  emojis = EXCLUDED.emojis, masks = EXCLUDED.masks, text_color = EXCLUDED.text_color,
  installed = EXCLUDED.installed, archived = EXCLUDED.archived, deleted = false,
  thumb_document_id = EXCLUDED.thumb_document_id, thumbs = EXCLUDED.thumbs,
  thumb_dc_id = EXCLUDED.thumb_dc_id, thumb_version = EXCLUDED.thumb_version,
  document_ids = EXCLUDED.document_ids, packs = EXCLUDED.packs, keywords = EXCLUDED.keywords,
  sort_order = EXCLUDED.sort_order, system_key = EXCLUDED.system_key, updated_at = now(),
  pack_id = EXCLUDED.pack_id, featured_hidden = EXCLUDED.featured_hidden`,
			set.ID, set.AccessHash, set.ShortName, set.Title, set.Count, set.Hash, string(set.Kind),
			set.Official, set.Animated, set.Videos, set.Emojis, set.Masks, set.TextColor,
			set.Installed, set.Archived,
			set.ThumbDocumentID, thumbs, set.ThumbDCID, set.ThumbVersion,
			docIDs, packs, keywords, set.SortOrder, set.SystemKey,
			set.PackID, set.FeaturedHidden)
		if err != nil {
			if stickerSetShortNameConflict(err) {
				return domain.ErrStickerSetShortNameOccupied
			}
			return err
		}
		if err := removeMediaReferencesByKeyTx(ctx, tx, domain.MediaRefKindStickerSet, stickerSetRefKey(set.ID)); err != nil {
			return err
		}
		return addStickerSetMediaReferencesTx(ctx, s.q.WithTx(tx), set.ID, stickerSetReferencedDocs(set))
	})
}

func (s *StickerPackStore) SoftDeleteStickerSet(ctx context.Context, setID int64) error {
	return withTx(ctx, s.db, "soft delete pack sticker set", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE sticker_sets SET deleted = true, updated_at = now() WHERE id = $1 AND deleted = false`, setID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_sticker_sets WHERE sticker_set_id = $1`, setID); err != nil {
			return err
		}
		return removeMediaReferencesByKeyTx(ctx, tx, domain.MediaRefKindStickerSet, stickerSetRefKey(setID))
	})
}

func (s *StickerPackStore) ReplaceAvailableReactions(ctx context.Context, reactions []domain.AvailableReaction) error {
	return withTx(ctx, s.db, "replace available reactions", func(tx pgx.Tx) error {
		qtx := s.q.WithTx(tx)
		keep := make([]string, 0, len(reactions))
		for _, r := range reactions {
			keep = append(keep, r.Reaction)
			if err := qtx.PutAvailableReaction(ctx, sqlcgen.PutAvailableReactionParams{
				Reaction:            r.Reaction,
				Title:               r.Title,
				Inactive:            r.Inactive,
				Premium:             r.Premium,
				StaticIconID:        r.StaticIconID,
				AppearAnimationID:   r.AppearAnimationID,
				SelectAnimationID:   r.SelectAnimationID,
				ActivateAnimationID: r.ActivateAnimationID,
				EffectAnimationID:   r.EffectAnimationID,
				AroundAnimationID:   r.AroundAnimationID,
				CenterIconID:        r.CenterIconID,
				SortOrder:           int32(r.Order),
			}); err != nil {
				return fmt.Errorf("reaction %s: %w", r.Reaction, err)
			}
		}
		_, err := tx.Exec(ctx, `DELETE FROM available_reactions WHERE NOT (reaction = ANY($1))`, keep)
		return err
	})
}
