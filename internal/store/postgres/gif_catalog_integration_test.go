package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"telesrv/internal/domain"
)

func TestGifCatalogCapacityIsAtomic(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	base := time.Now().UnixNano()
	const extraDocuments = 2
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM gif_catalog WHERE id >= $1 AND id < $2`, base, base+testGifCatalogCapacity+extraDocuments)
		_, _ = pool.Exec(ctx, `DELETE FROM documents WHERE id >= $1 AND id < $2`, base, base+testGifCatalogCapacity+extraDocuments)
	})

	// The cap is enforced by serializing creates (advisory lock), not by the
	// gramsrv gif_catalog_capacity counter table this test was written for.
	var existing int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gif_catalog`).Scan(&existing); err != nil {
		t.Fatalf("load initial gif catalog size: %v", err)
	}
	if existing != 0 {
		t.Fatalf("dedicated test database has gif catalog rows: count=%d", existing)
	}

	media := NewMediaStore(pool)
	for i := 0; i < testGifCatalogCapacity+extraDocuments; i++ {
		if err := media.PutDocument(ctx, domain.Document{
			ID: base + int64(i), MimeType: "video/mp4", Size: 1, DCID: 2,
		}); err != nil {
			t.Fatalf("put document %d: %v", i, err)
		}
	}

	type result struct {
		entry domain.GifCatalogEntry
		err   error
	}
	results := make(chan result, testGifCatalogCapacity+1)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < testGifCatalogCapacity+1; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			entry, err := newCappedGifCatalogStore(pool).CreateGifCatalogEntry(ctx, domain.GifCatalogEntry{
				ID: base + int64(i), Title: fmt.Sprintf("gif-%02d", i), DocumentID: base + int64(i),
			})
			results <- result{entry: entry, err: err}
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	successes, full := make([]domain.GifCatalogEntry, 0, testGifCatalogCapacity), 0
	for got := range results {
		switch {
		case got.err == nil:
			successes = append(successes, got.entry)
		case errors.Is(got.err, domain.ErrGifCatalogFull):
			full++
		default:
			t.Fatalf("concurrent create: %v", got.err)
		}
	}
	if len(successes) != testGifCatalogCapacity || full != 1 {
		t.Fatalf("concurrent creates: success=%d full=%d", len(successes), full)
	}
	assertGifCatalogCapacity(t, ctx, pool, testGifCatalogCapacity)

	if changed, err := newCappedGifCatalogStore(pool).DeleteGifCatalogEntry(ctx, successes[0].ID); err != nil || !changed {
		t.Fatalf("delete catalog entry: changed=%v err=%v", changed, err)
	}
	assertGifCatalogCapacity(t, ctx, pool, testGifCatalogCapacity-1)

	last := base + testGifCatalogCapacity + 1
	if _, err := newCappedGifCatalogStore(pool).CreateGifCatalogEntry(ctx, domain.GifCatalogEntry{
		ID: last, Title: "replacement", DocumentID: last,
	}); err != nil {
		t.Fatalf("create after release: %v", err)
	}
	assertGifCatalogCapacity(t, ctx, pool, testGifCatalogCapacity)
}

// testGifCatalogCapacity stands in for domain.MaxGifCatalogSize (10000) so
// the concurrency test stays fast; the lock and the check are the same.
const testGifCatalogCapacity = 50

func newCappedGifCatalogStore(pool *pgxpool.Pool) *GifCatalogStore {
	s := NewGifCatalogStore(pool)
	s.capacity = testGifCatalogCapacity
	return s
}

func assertGifCatalogCapacity(t *testing.T, ctx context.Context, pool *pgxpool.Pool, want int) {
	t.Helper()
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gif_catalog`).Scan(&rows); err != nil {
		t.Fatalf("load gif catalog size: %v", err)
	}
	if rows != want {
		t.Fatalf("gif catalog size: rows=%d want=%d", rows, want)
	}
}

// GIF pack persistence: pack entries upsert by id (keeping enabled/creator),
// inserts respect the cap, document digests come from file_blobs, and pack
// version records round-trip.
func TestGifPackStoreRoundTrip(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	base := time.Now().UnixNano()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM gif_catalog WHERE id >= $1 AND id < $2`, base, base+10)
		_, _ = pool.Exec(ctx, `DELETE FROM documents WHERE id >= $1 AND id < $2`, base, base+10)
		_, _ = pool.Exec(ctx, `DELETE FROM file_blobs WHERE location_key IN ($1, $2)`, fmt.Sprintf("doc:%d", base), fmt.Sprintf("doc:%d", base+1))
		_, _ = pool.Exec(ctx, `DELETE FROM gif_packs WHERE pack_id = 'test-pack'`)
	})
	media := NewMediaStore(pool)
	for i := int64(0); i < 3; i++ {
		if err := media.PutDocument(ctx, domain.Document{ID: base + i, MimeType: "video/mp4", Size: 1, DCID: 2}); err != nil {
			t.Fatalf("put document: %v", err)
		}
	}
	sum := sha256.Sum256([]byte("gif bytes"))
	if err := media.PutFileBlob(ctx, domain.FileBlob{
		LocationKey: fmt.Sprintf("doc:%d", base), Backend: "localfs", ObjectKey: hex.EncodeToString(sum[:]), Size: 9, SHA256: sum[:], MimeType: "video/mp4",
	}); err != nil {
		t.Fatalf("put file blob: %v", err)
	}
	store := NewGifCatalogStore(pool)
	digests, err := store.GifCatalogDocumentSHA256(ctx, []int64{base, base + 1, base + 99})
	if err != nil || len(digests) != 1 || digests[base] != hex.EncodeToString(sum[:]) {
		t.Fatalf("digests = %v err=%v", digests, err)
	}

	entry, err := store.PutGifCatalogPackEntry(ctx, domain.GifCatalogEntry{
		ID: base + 5, Title: "Hug", DocumentID: base, Category: "Love", SortOrder: 3,
		Enabled: true, CreatedBy: "gif pack test-pack", PackID: "test-pack", PackItemID: "hug",
	})
	if err != nil || entry.PackID != "test-pack" || entry.PackItemID != "hug" || !entry.Enabled || entry.SortOrder != 3 {
		t.Fatalf("insert pack entry = %+v err=%v", entry, err)
	}
	if _, err := store.SetGifCatalogEnabled(ctx, base+5, false); err != nil {
		t.Fatal(err)
	}
	entry, err = store.PutGifCatalogPackEntry(ctx, domain.GifCatalogEntry{
		ID: base + 5, Title: "Hugs", DocumentID: base + 1, Category: "Cheers", SortOrder: 0,
		Enabled: true, PackID: "test-pack", PackItemID: "hug",
	})
	if err != nil || entry.Title != "Hugs" || entry.DocumentID != base+1 || entry.Category != "Cheers" || entry.Enabled ||
		entry.CreatedBy != "gif pack test-pack" {
		t.Fatalf("update pack entry = %+v err=%v", entry, err)
	}
	// (pack_id, pack_item_id) is unique.
	if _, err := store.PutGifCatalogPackEntry(ctx, domain.GifCatalogEntry{
		ID: base + 6, Title: "Again", DocumentID: base + 2, Category: "Love", PackID: "test-pack", PackItemID: "hug",
	}); err == nil {
		t.Fatal("second entry for the same pack item was accepted")
	}
	capped := NewGifCatalogStore(pool)
	capped.capacity = 1
	if _, err := capped.PutGifCatalogPackEntry(ctx, domain.GifCatalogEntry{
		ID: base + 7, Title: "Over", DocumentID: base + 2, Category: "Love", PackID: "test-pack", PackItemID: "over",
	}); !errors.Is(err, domain.ErrGifCatalogFull) {
		t.Fatalf("insert over capacity err = %v", err)
	}
	if _, err := capped.PutGifCatalogPackEntry(ctx, domain.GifCatalogEntry{
		ID: base + 5, Title: "Hug", DocumentID: base, Category: "Love", PackID: "test-pack", PackItemID: "hug",
	}); err != nil {
		t.Fatalf("update at capacity must still work: %v", err)
	}
	list, err := store.ListGifCatalog(ctx, false, 0)
	if err != nil || len(list) != 1 || list[0].PackItemID != "hug" {
		t.Fatalf("list = %+v err=%v", list, err)
	}

	if _, found, err := store.GifPack(ctx, "test-pack"); err != nil || found {
		t.Fatalf("missing pack found=%v err=%v", found, err)
	}
	when := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	for _, v := range []int{1, 2} {
		if err := store.SaveGifPack(ctx, domain.GifPack{
			PackID: "test-pack", Name: "Test", Version: v, ManifestSHA256: fmt.Sprint("sha", v), GifCount: v, Source: "t.zip", ImportedAt: when,
		}); err != nil {
			t.Fatal(err)
		}
	}
	p, found, err := store.GifPack(ctx, "test-pack")
	if err != nil || !found || p.Version != 2 || p.ManifestSHA256 != "sha2" || p.GifCount != 2 || !p.ImportedAt.Equal(when) {
		t.Fatalf("pack = %+v found=%v err=%v", p, found, err)
	}
	packs, err := store.GifPacks(ctx)
	if err != nil || len(packs) != 1 {
		t.Fatalf("packs = %+v err=%v", packs, err)
	}
}
