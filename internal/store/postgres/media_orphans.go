package postgres

import (
	"context"
	"fmt"

	"telesrv/internal/domain"
)

// ListFileBlobObjectKeys returns every distinct object key file_blobs
// references on one backend. It backs the storage orphan report; many
// locations share one object, hence DISTINCT. Served by
// idx_file_blobs_object_key_backend (backend, object_key).
func (s *MediaStore) ListFileBlobObjectKeys(ctx context.Context, backend domain.MediaBackend) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT object_key FROM file_blobs WHERE backend = $1`, string(backend))
	if err != nil {
		return nil, fmt.Errorf("list %s file blob object keys: %w", backend, err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("scan file blob object key: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate file blob object keys: %w", err)
	}
	return keys, nil
}

// CountFileBlobReferences counts the file_blobs rows that reference an object
// on one backend. The orphan purge calls it right before each delete.
func (s *MediaStore) CountFileBlobReferences(ctx context.Context, backend domain.MediaBackend, objectKey string) (int64, error) {
	var n int64
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM file_blobs WHERE backend = $1 AND object_key = $2`, string(backend), objectKey).Scan(&n); err != nil {
		return 0, fmt.Errorf("count %s file blob references: %w", backend, err)
	}
	return n, nil
}
