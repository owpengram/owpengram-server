package files

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// maintenancePath resolves a canonical object key to its on-disk path and
// re-checks it stays under the blob root. pathFor trusts keys from
// file_blobs; this is the boundary for the maintenance surface instead.
func (l *LocalFS) maintenancePath(objectKey string) (string, error) {
	if !validBlobObjectKey(objectKey) {
		return "", fmt.Errorf("invalid blob object key %q", objectKey)
	}
	path := filepath.Join(l.root, objectKey[:2], objectKey[2:4], objectKey)
	rel, err := filepath.Rel(l.root, path)
	if err != nil || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("blob object key %q escapes the blob root", objectKey)
	}
	return path, nil
}

// objectKeyFromBlobPath maps a slash-separated path relative to the blob root
// to the object key it holds, or ok=false for anything that is not a permanent
// object: the upload_parts and _tmp staging trees, stray files, or a shard
// that does not match its key. It mirrors pathFor's two layouts,
// <aa>/<bb>/<key> and _/<key>.
func objectKeyFromBlobPath(rel string) (string, bool) {
	parts := strings.Split(rel, "/")
	switch len(parts) {
	case 2:
		if parts[0] == "_" && parts[1] != "" && len(parts[1]) < 4 {
			return parts[1], true
		}
	case 3:
		key := parts[2]
		if len(parts[0]) == 2 && len(parts[1]) == 2 && len(key) >= 4 && key[:2] == parts[0] && key[2:4] == parts[1] {
			return key, true
		}
	}
	return "", false
}

// ListObjects walks the permanent blob tree. Staging trees are skipped whole.
func (l *LocalFS) ListObjects(ctx context.Context) ([]BlobObjectInfo, error) {
	var out []BlobObjectInfo
	err := filepath.WalkDir(l.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(l.root, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "_tmp" || rel == "upload_parts" {
				return filepath.SkipDir
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		key, ok := objectKeyFromBlobPath(rel)
		if !ok {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if os.IsNotExist(err) {
				return nil // deleted mid-walk
			}
			return err
		}
		out = append(out, BlobObjectInfo{Key: key, Size: info.Size(), ModTime: info.ModTime()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// StatObject returns one permanent object's size and modification time.
func (l *LocalFS) StatObject(_ context.Context, objectKey string) (BlobObjectInfo, error) {
	path, err := l.maintenancePath(objectKey)
	if err != nil {
		return BlobObjectInfo{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return BlobObjectInfo{}, err
	}
	return BlobObjectInfo{Key: objectKey, Size: info.Size(), ModTime: info.ModTime()}, nil
}

// DeleteObject removes one permanent object. An object somebody is reading
// right now is left alone: an open handle means it is in use after all (and
// Windows could not unlink it anyway).
func (l *LocalFS) DeleteObject(_ context.Context, objectKey string) error {
	path, err := l.maintenancePath(objectKey)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, open := l.openBlobFiles[objectKey]; open {
		return fmt.Errorf("blob object %s is being read", objectKey)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("delete blob object %s: %w", objectKey, err)
	}
	return nil
}
