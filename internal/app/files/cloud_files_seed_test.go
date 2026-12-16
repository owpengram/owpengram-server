package files

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"telesrv/internal/domain"
)

func writeCloudFilesFixture(t *testing.T, posts []map[string]any, files map[string][]byte) string {
	t.Helper()
	root := t.TempDir()
	for name, data := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(map[string]any{"posts": posts})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, cloudFilesManifestName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func newCloudFilesTestService(t *testing.T) *Service {
	t.Helper()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	return NewService(newFakeMediaStore(), blobs, 2, WithVideoThumbnailer(nil), WithGIFTranscoder(nil))
}

func TestSeedCloudFilesImportsServesAndSkipsMissing(t *testing.T) {
	ctx := context.Background()
	dictionary := bytes.Repeat([]byte("PK-dictionary"), 100)
	root := writeCloudFilesFixture(t, []map[string]any{
		{"id": 4001, "file": "dictionaries/uk_UA.zip", "file_name": "uk_UA"},
		{"id": 2949, "text": `{"version":1,"dictionaries":[]}`},
		{"id": 3223, "file": "emoji/set1.zip"},
	}, map[string][]byte{"dictionaries/uk_UA.zip": dictionary})
	svc := newCloudFilesTestService(t)

	stats, err := svc.SeedCloudFiles(ctx, root)
	if err != nil {
		t.Fatalf("SeedCloudFiles: %v", err)
	}
	if stats.Skipped || stats.Posts != 2 || stats.Files != 1 || stats.Blobs != 1 || stats.Missing != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	posts, found := svc.CloudFilesPosts(ctx)
	if !found || len(posts) != 2 || posts[0].ID != 2949 || posts[1].ID != 4001 {
		t.Fatalf("posts = %+v, found = %v", posts, found)
	}
	if posts[0].Text != `{"version":1,"dictionaries":[]}` || posts[0].Document != nil {
		t.Fatalf("manifest post = %+v", posts[0])
	}
	doc := posts[1].Document
	if doc == nil || doc.Size != int64(len(dictionary)) || doc.DCID != 2 || doc.MimeType != "application/zip" ||
		len(doc.Attributes) != 1 || doc.Attributes[0].FileName != "uk_UA" {
		t.Fatalf("document = %+v", doc)
	}
	chunk, ok, err := svc.GetFile(ctx, domain.FileDownloadRequest{
		LocationKey: fmt.Sprintf("doc:%d", doc.ID),
		Limit:       len(dictionary) + 1,
	})
	if err != nil || !ok || !bytes.Equal(chunk.Bytes, dictionary) {
		t.Fatalf("download ok=%v err=%v bytes=%d", ok, err, len(chunk.Bytes))
	}

	// Returned posts are copies.
	posts[1].Document.Attributes[0].FileName = "mutated"
	again, _ := svc.CloudFilesPosts(ctx)
	if again[1].Document.Attributes[0].FileName != "uk_UA" {
		t.Fatal("catalog mutated through a returned post")
	}

	// A second start with the same bytes reuses the document and blob.
	second, err := svc.SeedCloudFiles(ctx, root)
	if err != nil {
		t.Fatalf("SeedCloudFiles again: %v", err)
	}
	if second.Blobs != 0 || second.Posts != 2 {
		t.Fatalf("second stats = %+v", second)
	}
	posts2, _ := svc.CloudFilesPosts(ctx)
	if posts2[1].Document.ID != doc.ID || posts2[1].Document.AccessHash != doc.AccessHash {
		t.Fatalf("document identity changed: %+v vs %+v", posts2[1].Document, doc)
	}

	// Changed bytes get a new document.
	if err := os.WriteFile(filepath.Join(root, "dictionaries", "uk_UA.zip"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	third, err := svc.SeedCloudFiles(ctx, root)
	if err != nil || third.Blobs != 1 {
		t.Fatalf("third stats = %+v err = %v", third, err)
	}
	posts3, _ := svc.CloudFilesPosts(ctx)
	if posts3[1].Document.ID == doc.ID {
		t.Fatal("changed file kept the old document id")
	}
}

func TestSeedCloudFilesOffAndInvalid(t *testing.T) {
	ctx := context.Background()
	svc := newCloudFilesTestService(t)

	for _, root := range []string{"", filepath.Join(t.TempDir(), "missing"), t.TempDir()} {
		stats, err := svc.SeedCloudFiles(ctx, root)
		if err != nil || !stats.Skipped {
			t.Fatalf("root %q: stats = %+v err = %v", root, stats, err)
		}
		if _, found := svc.CloudFilesPosts(ctx); found {
			t.Fatalf("root %q: channel has posts", root)
		}
	}

	good := writeCloudFilesFixture(t, []map[string]any{{"id": 2949, "text": "{}"}}, nil)
	if _, err := svc.SeedCloudFiles(ctx, good); err != nil {
		t.Fatalf("good seed: %v", err)
	}
	for name, posts := range map[string][]map[string]any{
		"traversal":   {{"id": 1, "file": "../outside.zip"}},
		"absolute":    {{"id": 1, "file": "/etc/passwd"}},
		"duplicate":   {{"id": 1, "text": "a"}, {"id": 1, "text": "b"}},
		"both":        {{"id": 1, "text": "a", "file": "a.zip"}},
		"neither":     {{"id": 1}},
		"bad id":      {{"id": 0, "text": "a"}},
		"name in dir": {{"id": 1, "file": "a.zip", "file_name": "x/y.zip"}},
	} {
		root := writeCloudFilesFixture(t, posts, nil)
		if _, err := svc.SeedCloudFiles(ctx, root); err == nil {
			t.Fatalf("%s: SeedCloudFiles accepted an invalid manifest", name)
		}
		if _, found := svc.CloudFilesPosts(ctx); found {
			t.Fatalf("%s: an invalid manifest left the previous posts served", name)
		}
	}
}
