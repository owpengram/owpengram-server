package files

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"telesrv/internal/domain"
)

// inUseSweepStore offers two orphaned photos; the store refuses to delete the
// first one because it turned out to be referenced or held.
type inUseSweepStore struct {
	fakeCategorySweepStore
	deleted []int64
}

func (f *inUseSweepStore) ListOrphanedPhotoIDsOlderThan(context.Context, time.Time, int) ([]int64, error) {
	return []int64{1, 2}, nil
}

func (f *inUseSweepStore) DeletePhotoAndBlobs(_ context.Context, id int64) ([]domain.FileBlob, error) {
	if id == 1 {
		return nil, domain.ErrMediaInUse
	}
	f.deleted = append(f.deleted, id)
	return nil, nil
}

// A photo the store keeps (still referenced or held) is neither counted nor
// reported as a failure, and every photo actually deleted is logged by id.
func TestOrphanSweepKeepsMediaStillInUseAndLogsDeletes(t *testing.T) {
	core, logs := observer.New(zapcore.InfoLevel)
	fake := &inUseSweepStore{}
	s := &Service{
		media:                        fake,
		log:                          zap.New(core),
		storageRetentionGlobalMaxAge: time.Hour,
	}
	deleted, err := s.DeleteOrphanedOlderThan(context.Background(), time.Now(), 10)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if deleted != 1 || len(fake.deleted) != 1 || fake.deleted[0] != 2 {
		t.Fatalf("deleted = %d (%v), want only photo 2", deleted, fake.deleted)
	}
	if n := logs.FilterLevelExact(zapcore.WarnLevel).Len(); n != 0 {
		t.Fatalf("warnings = %d, want 0", n)
	}
	kept := logs.FilterMessage("orphaned media kept: still referenced or held").All()
	if len(kept) != 1 || kept[0].ContextMap()["media_id"] != int64(1) {
		t.Fatalf("kept logs = %v", kept)
	}
	gone := logs.FilterMessage("orphaned media deleted").All()
	if len(gone) != 1 || gone[0].ContextMap()["media_id"] != int64(2) {
		t.Fatalf("deleted logs = %v", gone)
	}
}
