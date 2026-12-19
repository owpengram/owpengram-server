package postgres

import (
	"context"
	"testing"

	"telesrv/deploy"
	"telesrv/internal/domain"
)

// wave3-stickers: sets a bot creates keep the creating bot and their own
// thumbnail file, and every sticker of a set (plus that file) stays
// referenced after edits that touch only some of them.
func TestBotStickerSetColumnsAndReferencesPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := NewMediaStore(pool)

	const (
		setID   = int64(9_100_000_000_023_001)
		docA    = int64(9_100_000_000_023_101)
		docB    = int64(9_100_000_000_023_102)
		thumbID = int64(9_100_000_000_023_103)
		ownerID = int64(9_100_000_000_023_201)
		botID   = int64(9_100_000_000_023_202)
	)
	cleanup := func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM media_references WHERE ref_key = $1`, stickerSetRefKey(setID))
		_, _ = pool.Exec(bg, `DELETE FROM sticker_sets WHERE id = $1`, setID)
		_, _ = pool.Exec(bg, `DELETE FROM documents WHERE id = ANY($1)`, []int64{docA, docB, thumbID})
	}
	cleanup()
	t.Cleanup(cleanup)

	for _, id := range []int64{docA, docB, thumbID} {
		if err := s.PutDocument(ctx, domain.Document{ID: id, AccessHash: id, MimeType: "image/webp", Size: 10}); err != nil {
			t.Fatalf("put document %d: %v", id, err)
		}
	}
	set := domain.StickerSet{
		ID: setID, AccessHash: 77, ShortName: "pgtest_by_stickermakerbot", Title: "PG", Kind: domain.StickerSetKindStickers,
		CreatorUserID: ownerID, CreatorBotID: botID, Count: 2, Hash: 1, DocumentIDs: []int64{docA, docB},
		Packs: []domain.StickerPack{{Emoticon: "😀", DocumentIDs: []int64{docA, docB}}},
	}
	if err := s.CreateStickerSet(ctx, set, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, found, err := s.GetStickerSetByShortName(ctx, set.ShortName)
	if err != nil || !found || got.CreatorBotID != botID || got.ThumbFileDocumentID != 0 {
		t.Fatalf("read back = %+v found=%v err=%v", got, found, err)
	}
	refs := func() map[int64]bool {
		rows, err := pool.Query(ctx, `SELECT media_id FROM media_references WHERE media_kind='document' AND ref_key=$1`, stickerSetRefKey(setID))
		if err != nil {
			t.Fatalf("query refs: %v", err)
		}
		defer rows.Close()
		out := map[int64]bool{}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			out[id] = true
		}
		return out
	}
	if r := refs(); !r[docA] || !r[docB] || len(r) != 2 {
		t.Fatalf("refs after create = %v", r)
	}

	// An edit that passes no documents (rename, move, thumbnail) keeps
	// every sticker referenced and adds the thumbnail file.
	got.Title = "PG renamed"
	got.ThumbFileDocumentID = thumbID
	got.ThumbVersion = 2
	if err := s.UpdateStickerSet(ctx, got, nil); err != nil {
		t.Fatalf("update: %v", err)
	}
	if r := refs(); !r[docA] || !r[docB] || !r[thumbID] || len(r) != 3 {
		t.Fatalf("refs after update = %v", r)
	}
	again, found, err := s.GetStickerSetByID(ctx, setID)
	if err != nil || !found || again.ThumbFileDocumentID != thumbID || again.Title != "PG renamed" || again.CreatorBotID != botID {
		t.Fatalf("read after update = %+v err=%v", again, err)
	}
	for _, id := range []int64{docA, docB, thumbID} {
		if orphaned, err := documentOrphanedAt(ctx, pool, id); err != nil || orphaned {
			t.Fatalf("document %d orphaned=%v err=%v", id, orphaned, err)
		}
	}

	// Dropping the thumbnail file releases it.
	again.ThumbFileDocumentID = 0
	if err := s.UpdateStickerSet(ctx, again, nil); err != nil {
		t.Fatalf("update 2: %v", err)
	}
	if r := refs(); r[thumbID] || len(r) != 2 {
		t.Fatalf("refs after dropping thumb = %v", r)
	}
	if orphaned, err := documentOrphanedAt(ctx, pool, thumbID); err != nil || !orphaned {
		t.Fatalf("dropped thumbnail orphaned=%v err=%v", orphaned, err)
	}
}

// The repair in 20261223120000_bot_sticker_sets gives back references (and
// clears orphaned_at) for stickers of live sets that an earlier edit left
// unreferenced.
func TestBotStickerSetsMigrationRepairsReferencesPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	upSQL, err := deploy.Migrations.ReadFile("migrations/20261223120000_bot_sticker_sets.up.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	const (
		setID = int64(9_100_000_000_023_301)
		docID = int64(9_100_000_000_023_302)
	)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `INSERT INTO documents(id, access_hash, mime_type, size, orphaned_at) VALUES ($1, 1, 'image/webp', 1, now())`, docID); err != nil {
		t.Fatalf("insert orphaned document: %v", err)
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO sticker_sets(id, access_hash, short_name, title, count, hash, set_kind, document_ids)
VALUES ($1, 1, 'repairtest_pack', 'Repair', 1, 1, 'stickers', $2::jsonb)`, setID, `["`+itoa(docID)+`"]`); err != nil {
		t.Fatalf("insert set: %v", err)
	}
	if _, err := tx.Exec(ctx, string(upSQL)); err != nil {
		t.Fatalf("apply migration again: %v", err)
	}
	var refs int
	var orphaned bool
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM media_references WHERE media_kind='document' AND media_id=$1 AND ref_key=$2`, docID, stickerSetRefKey(setID)).Scan(&refs); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT orphaned_at IS NOT NULL FROM documents WHERE id=$1`, docID).Scan(&orphaned); err != nil {
		t.Fatal(err)
	}
	if refs != 1 || orphaned {
		t.Fatalf("after repair refs=%d orphaned=%v", refs, orphaned)
	}
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var out []byte
	for v > 0 {
		out = append([]byte{byte('0' + v%10)}, out...)
		v /= 10
	}
	return string(out)
}
