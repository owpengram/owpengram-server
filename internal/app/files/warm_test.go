package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// slowBlobBackend is an in-memory BlobBackend whose reads take latency (like
// a remote S3) and that records how many reads were in flight at once.
type slowBlobBackend struct {
	latency time.Duration
	mu      sync.Mutex
	objects map[string][]byte
	fail    map[string]bool

	calls       atomic.Int64
	inFlight    atomic.Int64
	maxInFlight atomic.Int64
}

func newSlowBlobBackend(latency time.Duration) *slowBlobBackend {
	return &slowBlobBackend{latency: latency, objects: map[string][]byte{}, fail: map[string]bool{}}
}

func (b *slowBlobBackend) Name() string { return string(domain.MediaBackendLocalFS) }

func (b *slowBlobBackend) Put(_ context.Context, data []byte) (string, error) {
	return "", errors.New("not used")
}

func (b *slowBlobBackend) PutReader(_ context.Context, _ io.Reader) (string, int64, []byte, error) {
	return "", 0, nil, errors.New("not used")
}

func (b *slowBlobBackend) Get(ctx context.Context, key string) ([]byte, error) {
	data, _, err := b.GetRange(ctx, key, 0, 0)
	return data, err
}

func (b *slowBlobBackend) GetRange(ctx context.Context, key string, offset, limit int64) ([]byte, int64, error) {
	b.calls.Add(1)
	n := b.inFlight.Add(1)
	defer b.inFlight.Add(-1)
	for {
		max := b.maxInFlight.Load()
		if n <= max || b.maxInFlight.CompareAndSwap(max, n) {
			break
		}
	}
	select {
	case <-time.After(b.latency):
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
	b.mu.Lock()
	data, ok := b.objects[key]
	failing := b.fail[key]
	b.mu.Unlock()
	if failing {
		return nil, 0, fmt.Errorf("backend error for %s", key)
	}
	if !ok {
		return nil, 0, errors.New("no such object")
	}
	total := int64(len(data))
	if offset >= total {
		return []byte{}, total, nil
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return append([]byte(nil), data[offset:end]...), total, nil
}

func (b *slowBlobBackend) Delete(context.Context, string) error { return nil }

// warmFixture stores one sticker set of n documents in media, each with a
// main blob of size bytes held by backend under its own object key.
func warmFixture(t *testing.T, media *fakeMediaStore, backend *slowBlobBackend, setID int64, kind domain.StickerSetKind, firstDocID int64, n, size int) []domain.FileBlob {
	t.Helper()
	ctx := context.Background()
	ids := make([]int64, 0, n)
	blobs := make([]domain.FileBlob, 0, n)
	for i := 0; i < n; i++ {
		id := firstDocID + int64(i)
		doc := domain.Document{ID: id, AccessHash: 1, DCID: 2, MimeType: "application/x-tgsticker", Size: int64(size)}
		if err := media.PutDocument(ctx, doc); err != nil {
			t.Fatalf("put doc: %v", err)
		}
		objectKey := fmt.Sprintf("obj-%d", id)
		backend.objects[objectKey] = bytes.Repeat([]byte{byte(id)}, size)
		blob := domain.FileBlob{LocationKey: fmt.Sprintf("doc:%d", id), Backend: domain.MediaBackendLocalFS, ObjectKey: objectKey, Size: int64(size), MimeType: doc.MimeType}
		if err := media.PutFileBlob(ctx, blob); err != nil {
			t.Fatalf("put blob: %v", err)
		}
		ids = append(ids, id)
		blobs = append(blobs, blob)
	}
	set := domain.StickerSet{ID: setID, AccessHash: 2, ShortName: fmt.Sprintf("set%d", setID), Title: "Set", Kind: kind, Count: n, DocumentIDs: ids}
	if err := media.PutStickerSet(ctx, set); err != nil {
		t.Fatalf("put set: %v", err)
	}
	return blobs
}

func TestWarmBlobsRunsBoundedParallelReads(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	backend := newSlowBlobBackend(20 * time.Millisecond)
	warmFixture(t, media, backend, 1, domain.StickerSetKindStickers, 1000, 64, 100)
	svc := NewService(media, backend, 2)

	started := time.Now()
	stats, err := svc.WarmCaches(ctx)
	took := time.Since(started)
	if err != nil {
		t.Fatalf("WarmCaches: %v", err)
	}
	if stats.Blobs != 64 || stats.Failed != 0 || stats.Bytes != 64*100 {
		t.Fatalf("stats = %+v, want 64 blobs, 6400 bytes, no failures", stats)
	}
	if got := backend.calls.Load(); got != 64 {
		t.Fatalf("backend reads = %d, want one per blob (64)", got)
	}
	if max := backend.maxInFlight.Load(); max > warmBlobWorkers || max < 2 {
		t.Fatalf("max reads in flight = %d, want 2..%d", max, warmBlobWorkers)
	}
	// Sequential would be 64 x 20ms = 1.28s; 8 workers make it ~160ms.
	if took > 800*time.Millisecond {
		t.Fatalf("warm-up took %v, reads look sequential", took)
	}
}

func TestWarmBlobsSkipsFailedReads(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	backend := newSlowBlobBackend(time.Millisecond)
	blobs := warmFixture(t, media, backend, 1, domain.StickerSetKindStickers, 1000, 10, 50)
	// The first blob fails: it used to abort the whole warm-up.
	backend.fail[blobs[0].ObjectKey] = true
	backend.fail[blobs[4].ObjectKey] = true
	backend.fail[blobs[9].ObjectKey] = true
	svc := NewService(media, backend, 2)

	stats, err := svc.WarmCaches(ctx)
	if err != nil {
		t.Fatalf("WarmCaches: %v (a failed blob must not abort it)", err)
	}
	if stats.Failed != 3 || stats.Blobs != 7 {
		t.Fatalf("stats = %+v, want 3 failed, 7 warmed", stats)
	}
	for i, blob := range blobs {
		want := !backend.fail[blob.ObjectKey]
		if got := svc.byteCache.has(blob.ObjectKey); got != want {
			t.Fatalf("blob %d cached = %v, want %v", i, got, want)
		}
	}
}

func TestPrepareWarmupStopsAtByteCacheBudgetInPriorityOrder(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	backend := newSlowBlobBackend(0)
	stickers := warmFixture(t, media, backend, 1, domain.StickerSetKindStickers, 1000, 3, 100)
	system := warmFixture(t, media, backend, 2, domain.StickerSetKindSystem, 2000, 2, 100)
	// A reaction whose animation is doc 3000.
	reactionBlobs := warmFixture(t, media, backend, 3, domain.StickerSetKindMasks, 3000, 1, 100)
	if err := media.PutAvailableReaction(ctx, domain.AvailableReaction{Reaction: "👍", Title: "Like", SelectAnimationID: 3000}); err != nil {
		t.Fatalf("put reaction: %v", err)
	}
	svc := NewService(media, backend, 2)
	// Room for three 100-byte blobs.
	svc.byteCache = newBlobBytesCache(350)

	w, err := svc.PrepareWarmup(ctx)
	if err != nil {
		t.Fatalf("PrepareWarmup: %v", err)
	}
	if w.Planned() != 3 || w.Stats().OverBudget != 3 {
		t.Fatalf("planned %d, over budget %d; want 3 and 3", w.Planned(), w.Stats().OverBudget)
	}
	stats, err := w.WarmBlobs(ctx)
	if err != nil {
		t.Fatalf("WarmBlobs: %v", err)
	}
	if stats.Blobs != 3 {
		t.Fatalf("warmed %d blobs, want 3", stats.Blobs)
	}
	// Reactions first, then the system set; the sticker set didn't fit.
	for _, blob := range append(reactionBlobs, system...) {
		if !svc.byteCache.has(blob.ObjectKey) {
			t.Fatalf("%s not warmed; reactions and system sets come first", blob.LocationKey)
		}
	}
	for _, blob := range stickers {
		if svc.byteCache.has(blob.ObjectKey) {
			t.Fatalf("%s warmed past the budget", blob.LocationKey)
		}
	}
	// Metadata is still cached for every blob, warmed or not.
	for _, blob := range stickers {
		if _, ok := svc.blobCache.get(blob.LocationKey); !ok {
			t.Fatalf("metadata for %s not cached", blob.LocationKey)
		}
	}
	if backend.calls.Load() != 3 {
		t.Fatalf("backend reads = %d, want 3", backend.calls.Load())
	}
}

func TestWarmBlobsStopsOnCancel(t *testing.T) {
	media := newFakeMediaStore()
	backend := newSlowBlobBackend(50 * time.Millisecond)
	warmFixture(t, media, backend, 1, domain.StickerSetKindStickers, 1000, 200, 10)
	svc := NewService(media, backend, 2)
	w, err := svc.PrepareWarmup(context.Background())
	if err != nil {
		t.Fatalf("PrepareWarmup: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	started := time.Now()
	stats, err := w.WarmBlobs(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("WarmBlobs err = %v, want context.Canceled", err)
	}
	if took := time.Since(started); took > time.Second {
		t.Fatalf("WarmBlobs took %v after cancel", took)
	}
	if stats.Failed != 0 {
		t.Fatalf("cancelled reads counted as failures: %+v", stats)
	}
	if calls := backend.calls.Load(); calls > 2*warmBlobWorkers {
		t.Fatalf("backend reads after cancel = %d, want at most a round or two", calls)
	}
}
