package postgres

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"telesrv/internal/domain"
)

func TestFileBlobReferenceQueries(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	media := NewMediaStore(pool)
	key := fmt.Sprintf("eeee%060x", time.Now().UnixNano())
	locs := []string{"test-orphan:" + key + ":1", "test-orphan:" + key + ":2"}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM file_blobs WHERE location_key = ANY($1)`, locs) })
	for _, loc := range locs {
		if _, err := pool.Exec(ctx, `INSERT INTO file_blobs (location_key, backend, object_key, size) VALUES ($1, 'localfs', $2, 1)`, loc, key); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	if n, err := media.CountFileBlobReferences(ctx, domain.MediaBackendLocalFS, key); err != nil || n != 2 {
		t.Fatalf("count = %d, %v; want 2", n, err)
	}
	if n, err := media.CountFileBlobReferences(ctx, "s3", key); err != nil || n != 0 {
		t.Fatalf("count on another backend = %d, %v; want 0", n, err)
	}
	keys, err := media.ListFileBlobObjectKeys(ctx, domain.MediaBackendLocalFS)
	if err != nil || !slices.Contains(keys, key) {
		t.Fatalf("keys miss %s: %v", key, err)
	}
	seen := 0
	for _, k := range keys {
		if k == key {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("key listed %d times, want 1 (DISTINCT)", seen)
	}
}
