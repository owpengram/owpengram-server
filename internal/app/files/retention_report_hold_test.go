package files

import (
	"context"
	"slices"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"telesrv/internal/domain"
)

// reportHoldStore is fakeManualPurgeStore whose blob purges refuse the ids a
// moderation report holds (domain.ErrMediaInUse), the way the Postgres store's
// DeleteFileBlobsForDocument/Photo do when a report was filed after the
// candidate list was read.
type reportHoldStore struct {
	fakeManualPurgeStore
	held       map[int64]bool
	evictable  []domain.EvictionCandidate
	totalBytes int64
}

func (f *reportHoldStore) DeleteFileBlobsForDocument(ctx context.Context, id int64) ([]domain.FileBlob, error) {
	if f.held[id] {
		return nil, domain.ErrMediaInUse
	}
	return f.fakeManualPurgeStore.DeleteFileBlobsForDocument(ctx, id)
}

func (f *reportHoldStore) DeleteFileBlobsForPhoto(ctx context.Context, id int64) ([]domain.FileBlob, error) {
	if f.held[id] {
		return nil, domain.ErrMediaInUse
	}
	return f.fakeManualPurgeStore.DeleteFileBlobsForPhoto(ctx, id)
}

func (f *reportHoldStore) SumFileBlobBytes(context.Context) (int64, error) { return f.totalBytes, nil }

func (f *reportHoldStore) ListOldestMediaForEviction(context.Context, int) ([]domain.EvictionCandidate, error) {
	return f.evictable, nil
}

func newReportHoldTestService(fake *reportHoldStore) (*Service, *observer.ObservedLogs) {
	core, logs := observer.New(zapcore.InfoLevel)
	s := newManualPurgeTestService(&fake.fakeManualPurgeStore)
	s.media = fake
	s.log = zap.New(core)
	return s, logs
}

func assertHoldSkipLogged(t *testing.T, logs *observer.ObservedLogs, ids ...int64) {
	t.Helper()
	if n := logs.FilterLevelExact(zapcore.WarnLevel).Len(); n != 0 {
		t.Fatalf("warnings = %d (%v), want 0: a held media is not a failure", n, logs.FilterLevelExact(zapcore.WarnLevel).All())
	}
	skipped := logs.FilterMessage("media blob purge skipped: held by a moderation report").All()
	var got []int64
	for _, e := range skipped {
		got = append(got, e.ContextMap()["media_id"].(int64))
	}
	slices.Sort(got)
	if !slices.Equal(got, ids) {
		t.Fatalf("held skips logged for %v, want %v", got, ids)
	}
}

// "Hard" retention: a document/photo a report holds is not purged, counted or
// reported as a failure; the unheld ones next to it still are.
func TestHardRetentionSkipsReportHeldMedia(t *testing.T) {
	old := time.Now().Add(-48 * time.Hour)
	fake := &reportHoldStore{
		fakeManualPurgeStore: fakeManualPurgeStore{
			docsByCategory: map[domain.MediaCategory][]int64{domain.MediaCategoryNone: {11, 12}},
			docCreatedAt:   map[int64]time.Time{11: old, 12: old},
			photos:         []int64{21, 22},
			photoCreatedAt: map[int64]time.Time{21: old, 22: old},
		},
		held: map[int64]bool{11: true, 22: true},
	}
	s, logs := newReportHoldTestService(fake)
	s.storageRetentionGlobalMaxAge = time.Hour
	purged, err := s.DeleteBlobBytesForMediaOlderThan(context.Background(), time.Now(), 10)
	if err != nil {
		t.Fatalf("hard retention: %v", err)
	}
	if purged != 2 || !slices.Equal(fake.deletedDocs, []int64{12}) || !slices.Equal(fake.deletedPhotos, []int64{21}) {
		t.Fatalf("purged = %d docs=%v photos=%v, want 2 / [12] / [21]", purged, fake.deletedDocs, fake.deletedPhotos)
	}
	assertHoldSkipLogged(t, logs, 11, 22)
}

// The manual purge admin action keeps held media too, even with no cutoff.
func TestManualPurgeSkipsReportHeldMedia(t *testing.T) {
	fake := &reportHoldStore{
		fakeManualPurgeStore: fakeManualPurgeStore{
			docsByCategory: map[domain.MediaCategory][]int64{domain.MediaCategoryVideo: {31, 32}},
			photos:         []int64{41},
		},
		held: map[int64]bool{32: true, 41: true},
	}
	s, logs := newReportHoldTestService(fake)
	docs, photos, _, err := s.ManualPurge(context.Background(),
		[]domain.MediaCategory{domain.MediaCategoryVideo, domain.MediaCategoryPhoto}, false, nil, 10)
	if err != nil {
		t.Fatalf("manual purge: %v", err)
	}
	if docs != 1 || photos != 0 || !slices.Equal(fake.deletedDocs, []int64{31}) || len(fake.deletedPhotos) != 0 {
		t.Fatalf("purged docs=%d photos=%d (%v/%v), want 1/0", docs, photos, fake.deletedDocs, fake.deletedPhotos)
	}
	assertHoldSkipLogged(t, logs, 32, 41)
}

// Eviction over the byte budget passes over a held candidate and evicts the
// next one instead.
func TestEvictionSkipsReportHeldMedia(t *testing.T) {
	now := time.Now()
	fake := &reportHoldStore{
		evictable: []domain.EvictionCandidate{
			{Kind: domain.MediaKindDocument, MediaID: 51, CreatedAt: now.Add(-3 * time.Hour)},
			{Kind: domain.MediaKindPhoto, MediaID: 52, CreatedAt: now.Add(-2 * time.Hour)},
		},
		held:       map[int64]bool{51: true},
		totalBytes: 1000,
	}
	s, logs := newReportHoldTestService(fake)
	s.storageMaxTotalBytes = 990
	evicted, err := s.EvictOldestMediaOverBudget(context.Background(), 10)
	if err != nil {
		t.Fatalf("eviction: %v", err)
	}
	if evicted != 1 || len(fake.deletedDocs) != 0 || !slices.Equal(fake.deletedPhotos, []int64{52}) {
		t.Fatalf("evicted = %d docs=%v photos=%v, want only photo 52", evicted, fake.deletedDocs, fake.deletedPhotos)
	}
	assertHoldSkipLogged(t, logs, 51)
}
