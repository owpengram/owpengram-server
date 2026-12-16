package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap/zaptest"

	"telesrv/internal/domain"
	"telesrv/internal/seed/speechmodels"
)

func fakeSpeechRecord(name, commit string, body []byte, id int64) speechmodels.Record {
	sum := sha256.Sum256(body)
	return speechmodels.Record{
		FileName:   name,
		Commit:     commit,
		Path:       "models/" + name,
		SHA256:     hex.EncodeToString(sum[:]),
		Size:       int64(len(body)),
		Languages:  []string{"en"},
		MinVersion: 3,
		DocumentID: id,
		AccessHash: id + 1,
	}
}

// fakeTinyasr serves files at /<commit>/models/<name> and counts requests.
type fakeTinyasr struct {
	files    map[string][]byte
	requests atomic.Int64
}

func (f *fakeTinyasr) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	body, ok := f.files[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(body)
}

func downloadDocument(t *testing.T, svc *Service, id int64) []byte {
	t.Helper()
	const part = 512 << 10
	var got []byte
	for offset := int64(0); ; offset += part {
		chunk, found, err := svc.GetFile(context.Background(), domain.FileDownloadRequest{
			LocationKey: "doc:" + itoa(id),
			Offset:      offset,
			Limit:       part,
		})
		if err != nil || !found {
			t.Fatalf("getFile %d offset %d found=%v err=%v", id, offset, found, err)
		}
		got = append(got, chunk.Bytes...)
		if len(chunk.Bytes) < part {
			return got
		}
	}
}

func TestSeedSpeechModelsDownloadsVerifiesAndSkipsStored(t *testing.T) {
	packBody := bytes.Repeat([]byte("TZF3 pack bytes "), 70000) // > one getFile part
	lidBody := []byte("TLID tinylid bytes")
	pack := fakeSpeechRecord("en-ru-uk.tzf.gz", "1111111111111111111111111111111111111111", packBody, 9001)
	lid := fakeSpeechRecord("tinylid.bin.gz", "2222222222222222222222222222222222222222", lidBody, 9003)
	broken := fakeSpeechRecord("ar.tzf.gz", "3333333333333333333333333333333333333333", []byte("the pinned bytes"), 9005)

	upstream := &fakeTinyasr{files: map[string][]byte{
		"/" + pack.Commit + "/" + pack.Path:     packBody,
		"/" + lid.Commit + "/" + lid.Path:       lidBody,
		"/" + broken.Commit + "/" + broken.Path: []byte("something else"),
	}}
	srv := httptest.NewServer(upstream)
	defer srv.Close()

	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(media, blobs, 2)
	cfg := SpeechModelFetchConfig{
		Fetch:    true,
		BaseURL:  srv.URL + "/",
		Attempts: 2,
		Backoff:  time.Millisecond,
		Logger:   zaptest.NewLogger(t),
		Records:  []speechmodels.Record{pack, lid, broken},
	}
	stats, err := svc.SeedSpeechModels(context.Background(), cfg)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if stats.Imported != 2 || stats.Failed != 1 || stats.Skipped != 0 {
		t.Fatalf("first run stats = %+v, want 2 imported, 1 failed", stats)
	}
	if got := upstream.requests.Load(); got != 4 { // 1 + 1 + 2 attempts of the broken one
		t.Fatalf("requests = %d, want 4", got)
	}

	doc, ok, err := media.GetDocument(context.Background(), pack.DocumentID)
	if err != nil || !ok {
		t.Fatalf("pack document ok=%v err=%v", ok, err)
	}
	if doc.Size != pack.Size || doc.AccessHash != pack.AccessHash || doc.DCID != 2 || doc.MimeType != speechmodels.MimeType {
		t.Fatalf("pack document = %+v", doc)
	}
	if len(doc.Attributes) != 1 || doc.Attributes[0].FileName != pack.FileName {
		t.Fatalf("pack attributes = %+v", doc.Attributes)
	}
	if got := downloadDocument(t, svc, pack.DocumentID); !bytes.Equal(got, packBody) {
		t.Fatalf("pack downloads %d bytes, differ from upstream's (served as-is)", len(got))
	}
	if _, ok, _ := media.GetDocument(context.Background(), broken.DocumentID); ok {
		t.Fatalf("a file whose sha256 does not match was seeded")
	}

	// A restart: stored files are skipped without touching the network; the
	// failed one is tried again.
	upstream.files["/"+broken.Commit+"/"+broken.Path] = []byte("the pinned bytes")
	before := upstream.requests.Load()
	stats, err = svc.SeedSpeechModels(context.Background(), cfg)
	if err != nil {
		t.Fatalf("second seed: %v", err)
	}
	if stats.Skipped != 2 || stats.Imported != 1 || stats.Failed != 0 {
		t.Fatalf("second run stats = %+v, want 2 skipped, 1 imported", stats)
	}
	if got := upstream.requests.Load() - before; got != 1 {
		t.Fatalf("second run requests = %d, want 1 (only the missing file)", got)
	}
	stats, _ = svc.SeedSpeechModels(context.Background(), cfg)
	if stats.Skipped != 3 || upstream.requests.Load()-before != 1 {
		t.Fatalf("third run stats = %+v, requests %d; want all skipped, no requests", stats, upstream.requests.Load()-before)
	}
}

func TestSeedSpeechModelsUsesDirectoryAndHonoursFetchOff(t *testing.T) {
	body := []byte("a speech model file")
	inDir := fakeSpeechRecord("fr-de.tzf.gz", "4444444444444444444444444444444444444444", body, 9101)
	byCommit := fakeSpeechRecord("ar.tzf.gz", "5555555555555555555555555555555555555555", []byte("arabic, older"), 9103)
	wrongInDir := fakeSpeechRecord("zh.tzf.gz", "6666666666666666666666666666666666666666", []byte("chinese bytes"), 9105)
	absent := fakeSpeechRecord("ko.tzf.gz", "7777777777777777777777777777777777777777", []byte("korean"), 9107)

	dir := t.TempDir()
	mustWrite := func(path string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(filepath.Join(dir, inDir.FileName), body)
	// A newer ar.tzf.gz at the top level, the pinned one under its commit.
	mustWrite(filepath.Join(dir, byCommit.FileName), []byte("arabic, newer"))
	mustWrite(filepath.Join(dir, byCommit.Commit, byCommit.FileName), []byte("arabic, older"))
	mustWrite(filepath.Join(dir, wrongInDir.FileName), []byte("chinese bytez")) // same size, other bytes

	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()

	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(media, blobs, 2)
	stats, err := svc.SeedSpeechModels(context.Background(), SpeechModelFetchConfig{
		Fetch:   false,
		BaseURL: srv.URL,
		Dir:     dir,
		Logger:  zaptest.NewLogger(t),
		Records: []speechmodels.Record{inDir, byCommit, wrongInDir, absent},
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if stats.Imported != 2 || stats.Missing != 2 || stats.Failed != 0 {
		t.Fatalf("stats = %+v, want 2 imported from the directory, 2 missing", stats)
	}
	if requests.Load() != 0 {
		t.Fatalf("fetch off made %d requests", requests.Load())
	}
	if got := downloadDocument(t, svc, byCommit.DocumentID); string(got) != "arabic, older" {
		t.Fatalf("ar document = %q, want the pinned file", got)
	}
	for _, r := range []speechmodels.Record{wrongInDir, absent} {
		if ok, _ := svc.SpeechModelSeeded(context.Background(), r); ok {
			t.Fatalf("%s seeded without a matching file", r.FileName)
		}
	}
}

func TestSeedSpeechModelsStopsWithContext(t *testing.T) {
	rec := fakeSpeechRecord("en-km.tzf.gz", "8888888888888888888888888888888888888888", []byte("khmer"), 9201)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	svc := NewService(newFakeMediaStore(), mustLocalFS(t), 2)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	stats, err := svc.SeedSpeechModels(ctx, SpeechModelFetchConfig{
		Fetch:    true,
		BaseURL:  srv.URL,
		Attempts: 5,
		Backoff:  time.Hour,
		Logger:   zaptest.NewLogger(t),
		Records:  []speechmodels.Record{rec},
	})
	if err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("err = %v, want the context's", err)
	}
	if stats.Failed != 1 || time.Since(start) > 5*time.Second {
		t.Fatalf("stats = %+v after %v", stats, time.Since(start))
	}
}

func mustLocalFS(t *testing.T) *LocalFS {
	t.Helper()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return blobs
}
