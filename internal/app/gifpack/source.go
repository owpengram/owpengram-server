package gifpack

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Assets opens files of one pack by their manifest path.
type Assets interface {
	Open(path string) ([]byte, error)
	// Size reports a file's size without reading it.
	Size(path string) (int64, error)
}

// Pack is one pack read from disk (or built in memory by a test): its
// manifest plus access to its files.
type Pack struct {
	Manifest Manifest
	Assets   Assets
	// Source names where the pack came from (zip or folder name), for logs
	// and the admin panel.
	Source string
	close  func() error
}

// Close releases the pack's archive, if any.
func (p *Pack) Close() error {
	if p == nil || p.close == nil {
		return nil
	}
	return p.close()
}

// MapAssets serves files from memory (tests, tools).
type MapAssets map[string][]byte

func (m MapAssets) Size(p string) (int64, error) {
	data, ok := m[p]
	if !ok {
		return 0, fmt.Errorf("%q is not in the pack", p)
	}
	return int64(len(data)), nil
}

func (m MapAssets) Open(p string) ([]byte, error) {
	data, ok := m[p]
	if !ok {
		return nil, fmt.Errorf("%q is not in the pack", p)
	}
	return data, nil
}

type fsAssets struct{ fsys fs.FS }

func (a fsAssets) Size(p string) (int64, error) {
	clean, err := cleanAssetPath(p)
	if err != nil {
		return 0, err
	}
	info, err := fs.Stat(a.fsys, clean)
	if err != nil {
		return 0, fmt.Errorf("open %q in pack: %w", clean, err)
	}
	return info.Size(), nil
}

func (a fsAssets) Open(p string) ([]byte, error) {
	clean, err := cleanAssetPath(p)
	if err != nil {
		return nil, err
	}
	f, err := a.fsys.Open(clean)
	if err != nil {
		return nil, fmt.Errorf("open %q in pack: %w", clean, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("read %q in pack: %w", clean, err)
	}
	if len(data) > MaxFileSize {
		return nil, fileTooLarge(clean, int64(len(data)))
	}
	return data, nil
}

// OpenPack opens a pack from a .zip file or from a folder holding pack.json.
// The caller must Close the returned pack.
func OpenPack(p string) (*Pack, error) {
	info, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	var (
		assets fsAssets
		closer func() error
	)
	if info.IsDir() {
		assets = fsAssets{fsys: os.DirFS(p)}
	} else {
		zr, err := zip.OpenReader(p)
		if err != nil {
			return nil, fmt.Errorf("open pack zip %s: %w", filepath.Base(p), err)
		}
		assets, closer = fsAssets{fsys: zr}, zr.Close
	}
	raw, err := assets.Open(ManifestFile)
	if err != nil {
		if closer != nil {
			_ = closer()
		}
		return nil, err
	}
	manifest, err := ParseManifest(raw)
	if err != nil {
		if closer != nil {
			_ = closer()
		}
		return nil, err
	}
	return &Pack{Manifest: manifest, Assets: assets, Source: filepath.Base(p), close: closer}, nil
}

// ScanDir opens every pack in dir: each *.zip file and each sub-folder with a
// pack.json. When two of them carry the same pack_id only the highest version
// is kept. A missing dir yields no packs and no error. Packs that fail to open
// are returned as errors next to the packs that did open; the caller closes
// the packs.
func ScanDir(dir string) ([]*Pack, []error) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, []error{fmt.Errorf("read gif packs dir: %w", err)}
	}
	var errs []error
	best := map[string]*Pack{}
	for _, e := range entries {
		name := e.Name()
		full := filepath.Join(dir, name)
		switch {
		case e.IsDir():
			if _, err := os.Stat(filepath.Join(full, ManifestFile)); err != nil {
				continue
			}
		case strings.EqualFold(filepath.Ext(name), ".zip"):
		default:
			continue
		}
		pack, err := OpenPack(full)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		prev, ok := best[pack.Manifest.PackID]
		if ok && prev.Manifest.Version >= pack.Manifest.Version {
			errs = append(errs, fmt.Errorf("%s: pack %s v%d ignored, %s has v%d",
				name, pack.Manifest.PackID, pack.Manifest.Version, prev.Source, prev.Manifest.Version))
			_ = pack.Close()
			continue
		}
		if ok {
			errs = append(errs, fmt.Errorf("%s: pack %s v%d ignored, %s has v%d",
				prev.Source, prev.Manifest.PackID, prev.Manifest.Version, pack.Source, pack.Manifest.Version))
			_ = prev.Close()
		}
		best[pack.Manifest.PackID] = pack
	}
	out := make([]*Pack, 0, len(best))
	for _, p := range best {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.PackID < out[j].Manifest.PackID })
	return out, errs
}
