package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// The hard-retention/eviction queries find "items that still own a blob" by
// key: the bare "doc:<id>" or a variant "doc:<id>:<suffix>". The variant half
// is a byte-order range (see media.sql), so pin that it matches exactly the
// variants: an item with only variant blobs is a candidate, and an item whose
// id is a prefix of another item's id (123 vs 1239) is not picked up by the
// other's blobs.
func TestHardRetentionMatchesVariantKeysOnly(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	media := NewMediaStore(pool)

	base := (time.Now().UnixNano() & 0x3fffffffffff) * 10
	docVariant, docNeighbourless := base+1, base+2
	photoVariant, photoNeighbourless := base+3, base+4
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM file_blobs WHERE object_key LIKE $1`, fmt.Sprintf("hrvar-%d-%%", base))
		_, _ = pool.Exec(context.Background(), `DELETE FROM documents WHERE id = ANY($1)`, []int64{docVariant, docNeighbourless})
		_, _ = pool.Exec(context.Background(), `DELETE FROM photos WHERE id = ANY($1)`, []int64{photoVariant, photoNeighbourless})
	})
	for _, id := range []int64{docVariant, docNeighbourless} {
		if _, err := pool.Exec(ctx, `INSERT INTO documents (id, owner_user_id, created_at) VALUES ($1, 1, now() - interval '100 days')`, id); err != nil {
			t.Fatalf("seed document: %v", err)
		}
	}
	for _, id := range []int64{photoVariant, photoNeighbourless} {
		if _, err := pool.Exec(ctx, `INSERT INTO photos (id, owner_user_id, created_at) VALUES ($1, 1, now() - interval '100 days')`, id); err != nil {
			t.Fatalf("seed photo: %v", err)
		}
	}
	blobs := []string{
		fmt.Sprintf("doc:%d:m", docVariant),
		fmt.Sprintf("photo:%d:y", photoVariant),
		// Keys of items whose id merely starts with the neighbourless ids.
		fmt.Sprintf("doc:%d9:m", docNeighbourless),
		fmt.Sprintf("doc:%d9", docNeighbourless),
		fmt.Sprintf("photo:%d9:y", photoNeighbourless),
	}
	for i, key := range blobs {
		if _, err := pool.Exec(ctx, `INSERT INTO file_blobs (location_key, backend, object_key, size) VALUES ($1, 'localfs', $2, 10)`,
			key, fmt.Sprintf("hrvar-%d-%d", base, i)); err != nil {
			t.Fatalf("seed blob %s: %v", key, err)
		}
	}

	cutoff := time.Now().Add(-24 * time.Hour)
	docs, err := media.ListDocumentIDsForHardRetentionOlderThan(ctx, domain.MediaCategoryNone, &cutoff, 100000)
	if err != nil {
		t.Fatalf("ListDocumentIDsForHardRetentionOlderThan: %v", err)
	}
	if !containsInt64(docs, docVariant) {
		t.Fatalf("document with only a variant blob is not a candidate")
	}
	if containsInt64(docs, docNeighbourless) {
		t.Fatalf("document matched blobs of an id it is only a prefix of")
	}
	photos, err := media.ListPhotoIDsForHardRetentionOlderThan(ctx, &cutoff, 100000)
	if err != nil {
		t.Fatalf("ListPhotoIDsForHardRetentionOlderThan: %v", err)
	}
	if !containsInt64(photos, photoVariant) {
		t.Fatalf("photo with only a variant blob is not a candidate")
	}
	if containsInt64(photos, photoNeighbourless) {
		t.Fatalf("photo matched blobs of an id it is only a prefix of")
	}
}
