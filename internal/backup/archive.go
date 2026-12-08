package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// treeSource is one directory (or single file) written into an archive under
// prefix. skip receives the slash-separated path relative to root.
type treeSource struct {
	root   string
	prefix string
	skip   func(rel string) bool
}

// archiveStats is what writeArchive reports and the manifest records.
type archiveStats struct {
	Files   int64
	Bytes   int64 // sum of regular file sizes inside the archive
	SHA256  string
	Skipped int64 // symlinks/special files and files that vanished mid-walk
}

// writeArchive writes sources into a new tar file at dst (gzip-compressed when
// gz). Only directories and regular files are stored: symlinks and special
// files are counted in Skipped, and a file deleted between the walk and the
// read (online media) is skipped too. The archive file is created 0600 since
// bundles carry secrets.
func writeArchive(ctx context.Context, dst string, gz bool, sources []treeSource) (archiveStats, error) {
	var stats archiveStats
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return stats, err
	}
	hasher := sha256.New()
	sink := io.MultiWriter(out, hasher)
	var gzw *gzip.Writer
	var tw *tar.Writer
	if gz {
		gzw = gzip.NewWriter(sink)
		tw = tar.NewWriter(gzw)
	} else {
		tw = tar.NewWriter(sink)
	}
	writeErr := func() error {
		for _, src := range sources {
			if err := addTree(ctx, tw, src, &stats); err != nil {
				return err
			}
		}
		if err := tw.Close(); err != nil {
			return err
		}
		if gzw != nil {
			if err := gzw.Close(); err != nil {
				return err
			}
		}
		return out.Sync()
	}()
	closeErr := out.Close()
	if writeErr != nil {
		_ = os.Remove(dst)
		return stats, writeErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return stats, closeErr
	}
	stats.SHA256 = hex.EncodeToString(hasher.Sum(nil))
	return stats, nil
}

func addTree(ctx context.Context, tw *tar.Writer, src treeSource, stats *archiveStats) error {
	root := filepath.Clean(src.root)
	info, err := os.Stat(root)
	if err != nil {
		return fmt.Errorf("read %s: %w", root, err)
	}
	prefix := strings.Trim(src.prefix, "/")
	if !info.IsDir() {
		name := prefix
		if name == "" {
			name = filepath.Base(root)
		}
		return addFile(tw, root, name, stats)
	}
	if prefix != "" {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: prefix + "/", Mode: int64(info.Mode().Perm()), ModTime: info.ModTime()}); err != nil {
			return err
		}
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) && p != root {
				stats.Skipped++
				return nil
			}
			return walkErr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if src.skip != nil && src.skip(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := rel
		if prefix != "" {
			name = prefix + "/" + rel
		}
		switch {
		case d.IsDir():
			di, err := d.Info()
			if err != nil {
				return err
			}
			return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: int64(di.Mode().Perm()), ModTime: di.ModTime()})
		case d.Type().IsRegular():
			return addFile(tw, p, name, stats)
		default:
			stats.Skipped++
			return nil
		}
	})
}

func addFile(tw *tar.Writer, p, name string, stats *archiveStats) error {
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			stats.Skipped++
			return nil
		}
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		stats.Skipped++
		return nil
	}
	size := info.Size()
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: int64(info.Mode().Perm()), ModTime: info.ModTime()}); err != nil {
		return err
	}
	// A file that grows while it is read is copied up to the size the header
	// promised; one that shrinks cannot be archived consistently.
	if _, err := io.CopyN(tw, f, size); err != nil {
		return fmt.Errorf("read %s: %w", p, err)
	}
	stats.Files++
	stats.Bytes += size
	return nil
}

// safeEntryName validates an archive member name and returns it cleaned
// (slash-separated, no trailing slash). Absolute paths, drive letters,
// backslashes and ".." components are rejected so extraction can never write
// outside its target directory.
func safeEntryName(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("unsafe archive entry %q", name)
	}
	clean := path.Clean(strings.TrimSuffix(name, "/"))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("unsafe archive entry %q", name)
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".." {
			return "", fmt.Errorf("unsafe archive entry %q", name)
		}
	}
	return clean, nil
}

// archiveEntry is one member seen while reading an archive.
type archiveEntry struct {
	Name string // cleaned, slash-separated
	Dir  bool
	Mode fs.FileMode
	Size int64
}

// walkArchive reads every member of a tar(.gz) archive in order. fn gets the
// entry and, for a regular file, a reader positioned on its content (nil for
// directories); whatever fn does not read is drained, so the gzip and tar
// framing is always fully validated. Members other than directories and
// regular files are an error: writeArchive never produces them.
func walkArchive(file string, gz bool, fn func(e archiveEntry, r io.Reader) error) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	var src io.Reader = f
	if gz {
		gzr, err := gzip.NewReader(f)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		defer gzr.Close()
		src = gzr
	}
	tr := tar.NewReader(src)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		name, err := safeEntryName(hdr.Name)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		e := archiveEntry{Name: name, Mode: fs.FileMode(hdr.Mode).Perm(), Size: hdr.Size}
		switch hdr.Typeflag {
		case tar.TypeDir:
			e.Dir = true
			if err := fn(e, nil); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := fn(e, tr); err != nil {
				return err
			}
			if _, err := io.Copy(io.Discard, tr); err != nil {
				return fmt.Errorf("%s: %s: %w", filepath.Base(file), name, err)
			}
		default:
			return fmt.Errorf("%s: unsupported member %q (type %c)", filepath.Base(file), name, hdr.Typeflag)
		}
	}
	if gz {
		// Drain any trailing bytes so the gzip checksum is verified.
		if _, err := io.Copy(io.Discard, src); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
	}
	return nil
}

// extractArchive extracts file into dir. stripPrefix (slash-separated, may be
// empty) selects and strips a top-level folder; members outside it are
// ignored. existing decides what happens to a file that already exists at the
// destination: it returns an error to abort.
func extractArchive(file string, gz bool, dir, stripPrefix string, existing func(dst string) error) (int64, error) {
	stripPrefix = strings.Trim(stripPrefix, "/")
	var files int64
	err := walkArchive(file, gz, func(e archiveEntry, r io.Reader) error {
		rel := e.Name
		if stripPrefix != "" {
			if rel == stripPrefix {
				return nil
			}
			if !strings.HasPrefix(rel, stripPrefix+"/") {
				return nil
			}
			rel = strings.TrimPrefix(rel, stripPrefix+"/")
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if e.Dir {
			return os.MkdirAll(dst, dirMode(e.Mode))
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if _, err := os.Lstat(dst); err == nil {
			if existing == nil {
				return fmt.Errorf("%s already exists", dst)
			}
			if err := existing(dst); err != nil {
				return err
			}
		}
		mode := e.Mode
		if mode == 0 {
			mode = 0o600
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		if _, err := io.CopyN(out, r, e.Size); err != nil {
			out.Close()
			return fmt.Errorf("write %s: %w", dst, err)
		}
		if err := out.Close(); err != nil {
			return err
		}
		files++
		return nil
	})
	return files, err
}

func dirMode(m fs.FileMode) fs.FileMode {
	if m == 0 {
		return 0o700
	}
	return m | 0o700
}

// fileSHA256 hashes a file on disk.
func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// dirEmpty reports whether dir is missing or has no entries.
func dirEmpty(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return len(entries) == 0, nil
}
