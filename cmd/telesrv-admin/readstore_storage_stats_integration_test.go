package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// StorageStats and the per-account list are one blob-driven pass over
// file_blobs (mediaBlobOwnersSQL). Pin what each number means against the
// real schema: the test database is shared, so it compares before/after deltas
// for the rows it seeds.
func TestReadStoreStorageStatsAndAccountUsage(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()

	base := time.Now().UnixNano() & 0x3fffffffffff
	owner := int64(7_100_000_000) + base%1_000_000
	other := owner + 1
	docA, docB, docPurged, docShared, docSystem := base+1, base+2, base+3, base+4, base+5
	photoA := base + 6
	tag := fmt.Sprintf("%x", base)

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM file_blobs WHERE object_key LIKE $1`, "ststest-"+tag+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM documents WHERE id = ANY($1)`, []int64{docA, docB, docPurged, docShared, docSystem})
		_, _ = pool.Exec(ctx, `DELETE FROM photos WHERE id = $1`, photoA)
	})

	before, err := store.StorageStats(ctx)
	if err != nil {
		t.Fatalf("StorageStats before: %v", err)
	}

	for _, d := range []struct{ id, owner int64 }{
		{docA, owner}, {docB, owner}, {docPurged, owner}, {docShared, other}, {docSystem, 0},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO documents (id, owner_user_id) VALUES ($1, $2)`, d.id, d.owner); err != nil {
			t.Fatalf("seed document: %v", err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO photos (id, owner_user_id) VALUES ($1, $2)`, photoA, owner); err != nil {
		t.Fatalf("seed photo: %v", err)
	}
	obj := func(name string) string { return "ststest-" + tag + "-" + name }
	blobs := []struct {
		loc, key string
		size     int64
	}{
		{fmt.Sprintf("doc:%d", docA), obj("a"), 1000},
		{fmt.Sprintf("doc:%d:m", docA), obj("a-thumb"), 10},
		{fmt.Sprintf("doc:%d", docB), obj("b"), 500},
		// docShared (another account) holds the same object as docB:
		// counted once physically, twice logically.
		{fmt.Sprintf("doc:%d", docShared), obj("b"), 500},
		{fmt.Sprintf("doc:%d", docSystem), obj("sys"), 7000},
		{fmt.Sprintf("photo:%d:s", photoA), obj("p-s"), 20},
		{fmt.Sprintf("photo:%d:y", photoA), obj("p-y"), 200},
		// Keys that belong to nothing: an unknown kind, a non-numeric id, an
		// id beyond bigint, and a document id with an extra digit glued on.
		{"enc:" + tag, obj("enc"), 999_999},
		{"doc:x" + tag, obj("junk"), 999_999},
		{"doc:99999999999999999999", obj("huge"), 999_999},
		{fmt.Sprintf("doc:%d9", docA), obj("near"), 999_999},
	}
	for _, b := range blobs {
		if _, err := pool.Exec(ctx, `INSERT INTO file_blobs (location_key, backend, object_key, size) VALUES ($1, 'localfs', $2, $3)`, b.loc, b.key, b.size); err != nil {
			t.Fatalf("seed blob %s: %v", b.loc, err)
		}
	}

	after, err := store.StorageStats(ctx)
	if err != nil {
		t.Fatalf("StorageStats after: %v", err)
	}
	diff := StorageStatsRow{
		PhysicalBytes: after.PhysicalBytes - before.PhysicalBytes,
		LogicalBytes:  after.LogicalBytes - before.LogicalBytes,
		SystemBytes:   after.SystemBytes - before.SystemBytes,
		DocumentCount: after.DocumentCount - before.DocumentCount,
		PhotoCount:    after.PhotoCount - before.PhotoCount,
		AccountCount:  after.AccountCount - before.AccountCount,
	}
	want := StorageStatsRow{
		PhysicalBytes: 1000 + 10 + 500 + 20 + 200, // the shared object once
		LogicalBytes:  1000 + 10 + 500 + 500 + 20 + 200,
		SystemBytes:   7000,
		DocumentCount: 3, // docA, docB, docShared -- not the purged one, not the system one
		PhotoCount:    1,
		AccountCount:  2,
	}
	if diff != want {
		t.Fatalf("StorageStats delta = %+v, want %+v", diff, want)
	}
	if after.BackendKind == "" {
		t.Fatal("BackendKind is empty")
	}

	rows, _, err := store.ListAccountStorageUsage(ctx, fmt.Sprint(owner), "bytes", true, 0, 10)
	if err != nil {
		t.Fatalf("ListAccountStorageUsage: %v", err)
	}
	if len(rows) != 1 || rows[0].UserID != owner || rows[0].Bytes != 1000+10+500+20+200 || rows[0].FileCount != 3 {
		t.Fatalf("owner row = %+v, want %d bytes in 3 files", rows, 1000+10+500+20+200)
	}
	rows, _, err = store.ListAccountStorageUsage(ctx, fmt.Sprint(other), "bytes", true, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Bytes != 500 || rows[0].FileCount != 1 {
		t.Fatalf("other row = %+v, %v", rows, err)
	}
	// System content (owner 0) never shows up as an account.
	rows, _, err = store.ListAccountStorageUsage(ctx, "0", "bytes", true, 0, 10)
	if err != nil || len(rows) != 0 {
		t.Fatalf("owner 0 rows = %+v, %v", rows, err)
	}

	// A purge empties the item: its bytes and its file count go together.
	if _, err := pool.Exec(ctx, `UPDATE file_blobs SET size = 0 WHERE object_key = ANY($1)`, []string{obj("p-s"), obj("p-y")}); err != nil {
		t.Fatalf("zero photo blobs: %v", err)
	}
	rows, _, err = store.ListAccountStorageUsage(ctx, fmt.Sprint(owner), "bytes", true, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Bytes != 1000+10+500 || rows[0].FileCount != 2 {
		t.Fatalf("owner row after zeroing the photo = %+v, %v", rows, err)
	}
}

// The overview never waits for the storage count: its first answer may leave
// storage out, a later one carries it with the time it was computed. The
// Storage page's own endpoint returns the totals with that time too.
func TestDashboardAndStorageStatsAPIServeCachedStorage(t *testing.T) {
	store, _ := verificationReadStore(t)
	srv := &server{read: store, stats: newStatsCaches(store)}

	get := func(handler http.HandlerFunc, path string) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return body
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		body := get(srv.handleDashboardAPI, "/api/dashboard")
		if body["counts"] == nil {
			t.Fatal("dashboard without counts")
		}
		if storage, ok := body["storage"].(map[string]any); ok {
			if _, ok := storage["PhysicalBytes"]; !ok {
				t.Fatalf("dashboard storage = %v", storage)
			}
			if at, _ := body["storage_as_of"].(string); at == "" {
				t.Fatal("dashboard storage without storage_as_of")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("dashboard never served the background storage count")
		}
		time.Sleep(50 * time.Millisecond)
	}

	body := get(srv.handleStorageStatsAPI, "/api/storage/stats")
	at, _ := body["as_of"].(string)
	if _, err := time.Parse(time.RFC3339, at); err != nil {
		t.Fatalf("storage stats as_of = %q: %v", at, err)
	}
	if _, ok := body["DocumentCount"]; !ok {
		t.Fatalf("storage stats = %v", body)
	}
}
