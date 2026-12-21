package stickerpack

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

// maxAssetBytes bounds one file read from a pack: every pack file is far
// smaller (512 KB for the largest kind), the manifest aside.
const maxAssetBytes = 1 << 20

// Assets opens files of one pack by their manifest path.
type Assets interface {
	Open(path string) ([]byte, error)
	// Size reports a file's size without reading it.
	Size(path string) (int64, error)
	// List returns every regular file of the pack (forward-slash paths).
	List() ([]string, error)
}

// Pack is one pack read from disk (or built in memory by a test): its
// manifest plus access to its files.
type Pack struct {
	Manifest Manifest
	Assets   Assets
	// Source names where the pack came from (zip or folder name).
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

func (m MapAssets) List() ([]string, error) {
	out := make([]string, 0, len(m))
	for p := range m {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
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
	limit := int64(maxAssetBytes)
	if clean == ManifestFile {
		limit = maxManifestBytes
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read %q in pack: %w", clean, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is over %d KB: %w", clean, limit>>10, ErrFileTooLarge)
	}
	return data, nil
}

func (a fsAssets) List() ([]string, error) {
	var out []string
	err := fs.WalkDir(a.fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		out = append(out, p)
		return nil
	})
	sort.Strings(out)
	return out, err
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
	fail := func(err error) (*Pack, error) {
		if closer != nil {
			_ = closer()
		}
		return nil, err
	}
	raw, err := assets.Open(ManifestFile)
	if err != nil {
		return fail(err)
	}
	manifest, err := ParseManifest(raw)
	if err != nil {
		return fail(err)
	}
	return &Pack{Manifest: manifest, Assets: assets, Source: filepath.Base(p), close: closer}, nil
}

// ScanDir opens every pack in dir: each *.zip file and each sub-folder with a
// pack.json. When two of them carry the same pack_id only the highest version
// is kept. A missing dir yields no packs and no error. Packs that fail to open
// are returned as errors next to the packs that did open; the caller closes
// the packs. Packs come back system pack first, then by pack id: the system
// pack's documents may be referenced by nothing else, but importing it first
// keeps start-up logs in a stable order.
func ScanDir(dir string) ([]*Pack, []error) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, []error{fmt.Errorf("read sticker packs dir: %w", err)}
	}
	var errs []error
	best := map[string]*Pack{}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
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
	sort.Slice(out, func(i, j int) bool {
		si, sj := out[i].Manifest.Kind == KindSystem, out[j].Manifest.Kind == KindSystem
		if si != sj {
			return si
		}
		return out[i].Manifest.PackID < out[j].Manifest.PackID
	})
	return out, errs
}
