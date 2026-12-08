package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// The inventory is hand-written SQL: prove the grouping (one row per object,
// counting its references), the whitelisted sort, the escaped filters and
// offset paging against the real schema.
func TestReadStoreStorageObjects(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	tag := fmt.Sprintf("%016x", time.Now().UnixNano())
	big := "ffff" + tag + "a"
	small := "ffff" + tag + "b"
	locs := []string{"test-inv:" + tag + ":1", "test-inv:" + tag + ":2", "test-inv:" + tag + ":3"}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM file_blobs WHERE location_key = ANY($1)`, locs) })
	seed := []struct {
		loc, key, mime string
		size           int64
	}{
		{locs[0], big, "video/mp4", 9_000_000_000_000},
		{locs[1], big, "video/mp4", 9_000_000_000_000},
		{locs[2], small, "image/x_test", 8_000_000_000_000},
	}
	for _, s := range seed {
		if _, err := pool.Exec(ctx, `INSERT INTO file_blobs (location_key, backend, object_key, size, mime_type) VALUES ($1, 'localfs', $2, $3, $4)`, s.loc, s.key, s.size, s.mime); err != nil {
			t.Fatalf("seed file_blobs: %v", err)
		}
	}

	rows, hasMore, err := store.ListStorageObjects(ctx, "", "", tag, "size", "desc", 0, 1)
	if err != nil || len(rows) != 1 || !hasMore || rows[0].ObjectKey != big || rows[0].ReferenceCount != 2 {
		t.Fatalf("first page = %+v more=%v err=%v", rows, hasMore, err)
	}
	rows, hasMore, err = store.ListStorageObjects(ctx, "localfs", "", tag, "size", "desc", 1, 1)
	if err != nil || len(rows) != 1 || hasMore || rows[0].ObjectKey != small {
		t.Fatalf("second page = %+v more=%v err=%v", rows, hasMore, err)
	}
	// '_' in the MIME filter matches itself, not any character.
	rows, _, err = store.ListStorageObjects(ctx, "", "image/x_", tag, "", "", 0, 10)
	if err != nil || len(rows) != 1 || rows[0].ObjectKey != small {
		t.Fatalf("mime filter = %+v err=%v", rows, err)
	}
	rows, _, err = store.ListStorageObjects(ctx, "", "image/xx", tag, "", "", 0, 10)
	if err != nil || len(rows) != 0 {
		t.Fatalf("escaped mime filter matched %+v err=%v", rows, err)
	}
	if _, _, err := store.ListStorageObjects(ctx, "", "", "", "size; DROP TABLE users", "", 0, 10); err == nil {
		t.Fatal("unknown sort accepted")
	}
}
