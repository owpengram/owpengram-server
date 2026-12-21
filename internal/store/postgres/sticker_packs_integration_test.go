package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"

	"telesrv/internal/domain"
)

func TestStickerPackStoreRoundTrip(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := NewStickerPackStore(pool)
	media := NewMediaStore(pool)
	base := time.Now().UnixNano() % 1_000_000_000
	setID, docID := 7_100_000_000_000+base, 7_200_000_000_000+base
	packID := "itest-" + hex.EncodeToString([]byte{byte(base), byte(base >> 8), byte(base >> 16)})
	short := "ITest" + hex.EncodeToString([]byte{byte(base), byte(base >> 8), byte(base >> 16)})
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM sticker_sets WHERE id = $1`, setID)
		_, _ = pool.Exec(bg, `DELETE FROM sticker_packs WHERE pack_id = $1`, packID)
		_, _ = pool.Exec(bg, `DELETE FROM documents WHERE id = $1`, docID)
		_, _ = pool.Exec(bg, `DELETE FROM file_blobs WHERE location_key = $1`, "doc:"+strconv.FormatInt(docID, 10))
		_, _ = pool.Exec(bg, `DELETE FROM media_references WHERE ref_key = $1`, stickerSetRefKey(setID))
	})

	// A document with a blob: Documents reports its checksum.
	data := []byte("sticker-pack-integration")
	sum := sha256.Sum256(data)
	if err := media.PutFileBlob(ctx, domain.FileBlob{LocationKey: "doc:" + strconv.FormatInt(docID, 10), Backend: domain.MediaBackendLocalFS,
		ObjectKey: hex.EncodeToString(sum[:]), Size: int64(len(data)), MimeType: "video/webm"}); err != nil {
		t.Fatal(err)
	}
	if err := media.PutDocument(ctx, domain.Document{ID: docID, AccessHash: 55, MimeType: "video/webm", Size: int64(len(data)), Date: 1, DCID: 2}); err != nil {
		t.Fatal(err)
	}
	docs, err := store.Documents(ctx, []int64{docID, 1})
	if err != nil || len(docs) != 1 || docs[docID].AccessHash != 55 || docs[docID].BlobSHA256 != hex.EncodeToString(sum[:]) || docs[docID].BlobSize != int64(len(data)) {
		t.Fatalf("documents = %+v, %v", docs, err)
	}

	set := domain.StickerSet{
		ID: setID, AccessHash: 9, ShortName: short, Title: "Pack set", Kind: domain.StickerSetKindStickers, Videos: true,
		Count: 1, Hash: 123, DocumentIDs: []int64{docID}, ThumbDocumentID: docID, SortOrder: 100,
		Packs:    []domain.StickerPack{{Emoticon: "🙂", DocumentIDs: []int64{docID}}},
		Keywords: []domain.StickerKeyword{{DocumentID: docID, Keywords: []string{"smile"}}},
		PackID:   packID, FeaturedHidden: true,
	}
	if err := store.PutPackStickerSet(ctx, set); err != nil {
		t.Fatalf("put: %v", err)
	}
	got, err := store.StickerSetsByID(ctx, []int64{setID})
	if err != nil || got[setID].PackID != packID || !got[setID].FeaturedHidden || got[setID].Title != "Pack set" || len(got[setID].Keywords) != 1 {
		t.Fatalf("by id = %+v, %v", got, err)
	}
	owners, err := store.LiveShortNameOwners(ctx, []string{short})
	if err != nil || owners[strings.ToLower(short)] != setID {
		t.Fatalf("short name owners = %v, %v", owners, err)
	}
	var refs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_references WHERE ref_key = $1`, stickerSetRefKey(setID)).Scan(&refs); err != nil || refs == 0 {
		t.Fatalf("media references = %d, %v", refs, err)
	}

	// Soft delete, then bring it back through a new put.
	if err := store.SoftDeleteStickerSet(ctx, setID); err != nil {
		t.Fatal(err)
	}
	if live, _ := store.StickerSetsOfPack(ctx, packID); len(live) != 0 {
		t.Fatalf("live sets after delete = %+v", live)
	}
	if got, _ := store.StickerSetsByID(ctx, []int64{setID}); !got[setID].Deleted {
		t.Fatalf("deleted set not returned as deleted: %+v", got)
	}
	set.Title = "Back"
	if err := store.PutPackStickerSet(ctx, set); err != nil {
		t.Fatal(err)
	}
	if live, _ := store.StickerSetsOfPack(ctx, packID); len(live) != 1 || live[0].Title != "Back" {
		t.Fatalf("live sets after restore = %+v", live)
	}

	// Pack record with effects.
	effects := []domain.AvailableEffect{{ID: 1, Emoticon: "🔥", EffectStickerID: docID}}
	rec := domain.InstalledStickerPack{PackID: packID, Kind: "stickers", Name: "ITest", Version: 2, SetCount: 1, ItemCount: 1, Source: "x.zip", ImportedAt: time.Now().UTC().Truncate(time.Second)}
	if err := store.SaveStickerPack(ctx, rec, effects); err != nil {
		t.Fatal(err)
	}
	back, ok, err := store.StickerPack(ctx, packID)
	if err != nil || !ok || back.Version != 2 || back.Name != "ITest" {
		t.Fatalf("pack = %+v %v %v", back, ok, err)
	}
	if removed, err := store.DeleteStickerPack(ctx, packID); err != nil || !removed {
		t.Fatalf("delete pack = %v %v", removed, err)
	}
}
