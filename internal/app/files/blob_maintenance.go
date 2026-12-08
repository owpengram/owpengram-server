package files

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Orphan reclaim: permanent blob objects that no file_blobs row references
// (a crash between blobs.Put and PutFileBlob, a retention bug, a restored
// backup). The report is read-only; the purge deletes backend bytes only and
// never writes the database.

// orphanPurgeMinAge is how long an object must have existed before the purge
// removes it. blobs.Put writes the bytes before PutFileBlob inserts the row,
// so a younger object may still be mid-upload. LocalFS refreshes the mtime
// when an upload deduplicates onto an existing object, so a re-upload of the
// same bytes is protected the same way.
const orphanPurgeMinAge = time.Hour

const (
	orphanReportDefaultLimit = 200
	orphanReportMaxLimit     = 1000
	orphanPurgeDefaultLimit  = 1000
	orphanPurgeMaxLimit      = 10000
)

// ErrBlobMaintenanceUnsupported reports a backend or media store that cannot
// enumerate or delete permanent objects.
var ErrBlobMaintenanceUnsupported = errors.New("blob backend does not support storage maintenance")

// BlobObjectInfo is one permanent object as the backend lists it.
type BlobObjectInfo struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// BlobMaintenanceBackend is the optional capability behind the orphan report
// and purge. It is separate from BlobBackend so the read/write test doubles do
// not have to implement it.
type BlobMaintenanceBackend interface {
	// ListObjects returns every permanent object (never staging trees).
	ListObjects(ctx context.Context) ([]BlobObjectInfo, error)
	// StatObject returns one object's size and last-write time. Only
	// canonical keys are accepted.
	StatObject(ctx context.Context, objectKey string) (BlobObjectInfo, error)
	// DeleteObject removes one object's bytes. Only canonical keys are
	// accepted; callers must first prove no file_blobs row references it.
	DeleteObject(ctx context.Context, objectKey string) error
}

// blobReferenceStore is implemented by the PostgreSQL media store.
type blobReferenceStore interface {
	ListFileBlobObjectKeys(ctx context.Context, backend domain.MediaBackend) ([]string, error)
	CountFileBlobReferences(ctx context.Context, backend domain.MediaBackend, objectKey string) (int64, error)
}

// blobObjectKeyPattern is a canonical content-addressed key: lowercase sha256
// hex, exactly what Put/PutReader produce. The maintenance surface accepts
// nothing else, in particular no separators or traversal fragments.
var blobObjectKeyPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validBlobObjectKey(objectKey string) bool {
	return blobObjectKeyPattern.MatchString(objectKey)
}

func (s *Service) maintenance() (BlobMaintenanceBackend, blobReferenceStore, domain.MediaBackend, error) {
	backend := domain.MediaBackend(s.blobs.Name())
	m, ok := s.blobs.(BlobMaintenanceBackend)
	if !ok {
		return nil, nil, backend, ErrBlobMaintenanceUnsupported
	}
	refs, ok := s.media.(blobReferenceStore)
	if !ok {
		return nil, nil, backend, ErrBlobMaintenanceUnsupported
	}
	return m, refs, backend, nil
}

// scanOrphans lists the active backend and returns its objects that no
// file_blobs row on that backend references.
func (s *Service) scanOrphans(ctx context.Context, m BlobMaintenanceBackend, refs blobReferenceStore, backend domain.MediaBackend) (onDisk, referenced int64, orphans []BlobObjectInfo, err error) {
	keys, err := refs.ListFileBlobObjectKeys(ctx, backend)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("list referenced object keys: %w", err)
	}
	known := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		known[key] = struct{}{}
	}
	objects, err := m.ListObjects(ctx)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("list backend objects: %w", err)
	}
	for _, obj := range objects {
		if _, ok := known[obj.Key]; !ok {
			orphans = append(orphans, obj)
		}
	}
	return int64(len(objects)), int64(len(known)), orphans, nil
}

// StorageOrphanReport reconciles the active backend against file_blobs.
// Read-only. limit bounds the returned list; the counts cover the full scan.
func (s *Service) StorageOrphanReport(ctx context.Context, limit int) (domain.StorageOrphanReport, error) {
	m, refs, backend, err := s.maintenance()
	report := domain.StorageOrphanReport{Backend: string(backend)}
	if errors.Is(err, ErrBlobMaintenanceUnsupported) {
		return report, nil
	}
	report.Supported = true
	if limit <= 0 {
		limit = orphanReportDefaultLimit
	}
	if limit > orphanReportMaxLimit {
		limit = orphanReportMaxLimit
	}
	onDisk, referenced, orphans, err := s.scanOrphans(ctx, m, refs, backend)
	if err != nil {
		return report, err
	}
	report.OnDiskCount, report.ReferencedCount = onDisk, referenced
	cutoff := time.Now().Add(-orphanPurgeMinAge)
	for _, obj := range orphans {
		report.OrphanCount++
		report.OrphanBytes += obj.Size
		if obj.ModTime.After(cutoff) {
			report.YoungCount++
		}
		if len(report.Orphans) < limit {
			report.Orphans = append(report.Orphans, domain.StorageOrphan{ObjectKey: obj.Key, SizeBytes: obj.Size})
		} else {
			report.Truncated = true
		}
	}
	return report, nil
}

// PurgeStorageOrphans rescans and deletes up to limit orphaned objects. Each
// one is re-checked immediately before its delete: a non-canonical key is
// refused, a reference that appeared since the scan saves it, and so does an
// age under orphanPurgeMinAge. The check and the delete are not one atomic
// step; the minimum age is what covers an upload landing in between. dryRun
// runs every check and deletes nothing.
func (s *Service) PurgeStorageOrphans(ctx context.Context, dryRun bool, limit int) (domain.PurgeStorageOrphansResult, error) {
	var result domain.PurgeStorageOrphansResult
	m, refs, backend, err := s.maintenance()
	if err != nil {
		return result, err
	}
	if limit <= 0 {
		limit = orphanPurgeDefaultLimit
	}
	if limit > orphanPurgeMaxLimit {
		limit = orphanPurgeMaxLimit
	}
	_, _, orphans, err := s.scanOrphans(ctx, m, refs, backend)
	if err != nil {
		return result, err
	}
	fail := func(err error) {
		result.Failed++
		if result.FirstError == "" && err != nil {
			result.FirstError = err.Error()
		}
	}
	for _, obj := range orphans {
		if result.Scanned >= int64(limit) {
			break
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.Scanned++
		if !validBlobObjectKey(obj.Key) {
			fail(fmt.Errorf("non-canonical object key %q left in place", obj.Key))
			continue
		}
		n, err := refs.CountFileBlobReferences(ctx, backend, obj.Key)
		if err != nil {
			fail(err)
			continue
		}
		if n > 0 {
			result.Skipped++
			continue
		}
		info, err := m.StatObject(ctx, obj.Key)
		if err != nil {
			fail(err)
			continue
		}
		if !info.ModTime.IsZero() && time.Since(info.ModTime) < orphanPurgeMinAge {
			result.Skipped++
			continue
		}
		if !dryRun {
			if err := m.DeleteObject(ctx, obj.Key); err != nil {
				fail(err)
				continue
			}
		}
		result.Deleted++
		result.FreedBytes += info.Size
	}
	if !dryRun && result.Deleted > 0 {
		s.log.Info("storage orphan purge",
			zap.String("backend", string(backend)), zap.Int64("deleted", result.Deleted), zap.Int64("freed_bytes", result.FreedBytes))
	}
	return result, nil
}
