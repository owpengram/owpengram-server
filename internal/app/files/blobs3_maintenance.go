package files

import (
	"context"
	"fmt"

	minio "github.com/minio/minio-go/v7"
)

// ListObjects lists the whole bucket. Object keys are bare content hashes, so
// a full recursive listing is the only way to reconcile it against file_blobs.
func (s *S3FS) ListObjects(ctx context.Context) ([]BlobObjectInfo, error) {
	var out []BlobObjectInfo
	for object := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Recursive: true}) {
		if object.Err != nil {
			return nil, fmt.Errorf("list s3 objects: %w", object.Err)
		}
		out = append(out, BlobObjectInfo{Key: object.Key, Size: object.Size, ModTime: object.LastModified})
	}
	return out, nil
}

// StatObject returns one object's size and last-write time.
func (s *S3FS) StatObject(ctx context.Context, objectKey string) (BlobObjectInfo, error) {
	if !validBlobObjectKey(objectKey) {
		return BlobObjectInfo{}, fmt.Errorf("invalid blob object key %q", objectKey)
	}
	info, err := s.client.StatObject(ctx, s.bucket, objectKey, minio.StatObjectOptions{})
	if err != nil {
		return BlobObjectInfo{}, err
	}
	return BlobObjectInfo{Key: objectKey, Size: info.Size, ModTime: info.LastModified}, nil
}

// DeleteObject removes one object; only canonical keys are accepted.
func (s *S3FS) DeleteObject(ctx context.Context, objectKey string) error {
	if !validBlobObjectKey(objectKey) {
		return fmt.Errorf("invalid blob object key %q", objectKey)
	}
	return s.Delete(ctx, objectKey)
}
