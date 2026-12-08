package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// refStore is a media store that answers only the two reference queries the
// orphan maintenance uses.
type refStore struct {
	store.MediaStore
	refs map[string]int64
}

func (r *refStore) ListFileBlobObjectKeys(context.Context, domain.MediaBackend) ([]string, error) {
	var keys []string
	for k, n := range r.refs {
		if n > 0 {
			keys = append(keys, k)
		}
	}
	return keys, nil
}

func (r *refStore) CountFileBlobReferences(_ context.Context, _ domain.MediaBackend, key string) (int64, error) {
	return r.refs[key], nil
}

func ageBlob(t *testing.T, fs *LocalFS, key string, age time.Duration) {
	t.Helper()
	when := time.Now().Add(-age)
	if err := os.Chtimes(fs.pathFor(key), when, when); err != nil {
		t.Fatal(err)
	}
}

func TestStorageOrphansReportAndPurge(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fs, err := NewLocalFS(root)
	if err != nil {
		t.Fatal(err)
	}
	live, _ := fs.Put(ctx, []byte("referenced"))
	old, _ := fs.Put(ctx, []byte("old orphan"))
	young, _ := fs.Put(ctx, []byte("fresh upload, row not written yet"))
	ageBlob(t, fs, live, 2*time.Hour)
	ageBlob(t, fs, old, 2*time.Hour)
	// Staging trees and stray files are never objects.
	for _, p := range []string{"_tmp/blob-1.tmp", "upload_parts/aa/bb/part", "stray.txt"} {
		full := filepath.Join(root, filepath.FromSlash(p))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	media := &refStore{refs: map[string]int64{live: 1}}
	svc := NewService(media, fs, 2)

	report, err := svc.StorageOrphanReport(ctx, 0)
	if err != nil || !report.Supported {
		t.Fatalf("report = %+v, %v", report, err)
	}
	if report.OnDiskCount != 3 || report.OrphanCount != 2 || report.YoungCount != 1 || report.ReferencedCount != 1 {
		t.Fatalf("report counts = %+v", report)
	}

	dry, err := svc.PurgeStorageOrphans(ctx, true, 0)
	if err != nil || dry.Deleted != 1 || dry.Skipped != 1 {
		t.Fatalf("dry run = %+v, %v", dry, err)
	}
	if _, err := os.Stat(fs.pathFor(old)); err != nil {
		t.Fatal("dry run deleted the orphan")
	}

	res, err := svc.PurgeStorageOrphans(ctx, false, 0)
	if err != nil || res.Deleted != 1 || res.Skipped != 1 || res.FreedBytes != int64(len("old orphan")) {
		t.Fatalf("purge = %+v, %v", res, err)
	}
	if _, err := os.Stat(fs.pathFor(old)); !os.IsNotExist(err) {
		t.Fatal("old orphan survived the purge")
	}
	for _, key := range []string{live, young} {
		if _, err := os.Stat(fs.pathFor(key)); err != nil {
			t.Fatalf("object %s was deleted: %v", key, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "_tmp", "blob-1.tmp")); err != nil {
		t.Fatal("staging file touched")
	}
}

// A re-upload that deduplicates onto an old orphan refreshes its mtime, so
// the purge's minimum age protects it until the file_blobs row lands.
func TestDedupUploadRefreshesOrphanAge(t *testing.T) {
	ctx := context.Background()
	fs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key, _ := fs.Put(ctx, []byte("same bytes"))
	ageBlob(t, fs, key, 3*time.Hour)
	if again, _ := fs.Put(ctx, []byte("same bytes")); again != key {
		t.Fatalf("dedup key %s != %s", again, key)
	}
	res, err := NewService(&refStore{refs: map[string]int64{}}, fs, 2).PurgeStorageOrphans(ctx, false, 0)
	if err != nil || res.Deleted != 0 || res.Skipped != 1 {
		t.Fatalf("purge = %+v, %v", res, err)
	}
}

func TestLocalFSMaintenanceRejectsNonCanonicalKeys(t *testing.T) {
	ctx := context.Background()
	fs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "../../etc/passwd", "ab", "AB" + string(make([]byte, 62)), "zz00000000000000000000000000000000000000000000000000000000000000"} {
		if _, err := fs.StatObject(ctx, key); err == nil {
			t.Errorf("StatObject(%q) accepted", key)
		}
		if err := fs.DeleteObject(ctx, key); err == nil {
			t.Errorf("DeleteObject(%q) accepted", key)
		}
	}
}

func TestStorageOrphansUnsupportedStore(t *testing.T) {
	fs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(struct{ store.MediaStore }{}, fs, 2)
	report, err := svc.StorageOrphanReport(context.Background(), 0)
	if err != nil || report.Supported {
		t.Fatalf("report = %+v, %v; want unsupported", report, err)
	}
	if _, err := svc.PurgeStorageOrphans(context.Background(), true, 0); err == nil {
		t.Fatal("purge on an unsupported store succeeded")
	}
}
