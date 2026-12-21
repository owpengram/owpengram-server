package gifpack

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

// MaxArchiveSize bounds one pack .zip uploaded through the admin panel. The
// project's own pack is ~100 MB; every single GIF inside is still capped at
// MaxFileSize.
const MaxArchiveSize = 512 << 20

// UploadTTL is how long an uploaded, not yet confirmed pack waits for its
// import before it is thrown away.
const UploadTTL = time.Hour

// uploadsDirName is the folder inside the packs folder that holds uploaded
// packs waiting for confirmation. ScanDir never imports from it: it has no
// pack.json and ScanDir does not recurse.
const uploadsDirName = ".uploads"

var (
	// ErrArchiveTooLarge marks an uploaded archive over MaxArchiveSize.
	ErrArchiveTooLarge = fmt.Errorf("pack archive is over the %d MB upload limit", MaxArchiveSize>>20)
	// ErrUploadNotFound: the upload id is unknown -- it expired, was already
	// imported, or the server restarted since.
	ErrUploadNotFound = errors.New("uploaded pack not found (it expired, was already imported or the server restarted); upload it again")
	// ErrPackNotFound: no pack with that id was imported.
	ErrPackNotFound = errors.New("gif pack not found")
	// ErrOlderVersion refuses installing a pack older than the imported one.
	ErrOlderVersion = errors.New("the server already has a newer version of this pack")
)

// UploadGif is one GIF of an uploaded pack, for the panel's preview.
type UploadGif struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Category string `json:"category"`
	Bytes    int64  `json:"bytes"`
}

// Upload is a pack uploaded through the admin panel and checked, waiting for
// the operator to confirm its import. Result is the dry run of that import.
type Upload struct {
	UploadID    string         `json:"upload_id"`
	FileName    string         `json:"file_name"`
	Bytes       int64          `json:"bytes"`
	Author      string         `json:"author,omitempty"`
	Description string         `json:"description,omitempty"`
	Categories  map[string]int `json:"categories"`
	Result      Result         `json:"result"`
	ExpiresAt   time.Time      `json:"expires_at"`
	// Gifs is the pack's GIF list (GetUpload only; left out of the upload
	// command's result so the audit log does not carry the whole list).
	Gifs []UploadGif `json:"gifs,omitempty"`
}

// InstallResult reports a confirmed upload: the import Result plus where the
// archive was stored and which older copies of the pack it replaced.
type InstallResult struct {
	Result
	File     string   `json:"file"`
	Replaced []string `json:"replaced,omitempty"`
}

// RemoveResult reports a pack removal: the catalog entries and the folder
// files that went (or, for a dry run, would go).
type RemoveResult struct {
	PackID  string   `json:"pack_id"`
	Name    string   `json:"name"`
	Version int      `json:"version"`
	DryRun  bool     `json:"dry_run,omitempty"`
	Removed int      `json:"removed"`
	Files   []string `json:"files"`
}

type stagedUpload struct {
	path     string
	fileName string
	bytes    int64
	created  time.Time
}

// Folder is the server's packs folder (TELESRV_GIF_PACKS_DIR) as the admin
// panel manages it: rescan it, upload a pack into it (check, dry run,
// confirm), remove a pack from it. Uploaded packs are stored in the folder,
// so the start-up import keeps seeing them; a newer version replaces the
// older archive of the same pack, the way a re-uploaded gift pack replaces
// the stored one.
type Folder struct {
	importer *Importer
	dir      string
	now      func() time.Time
	// maxArchive is MaxArchiveSize (tests lower it).
	maxArchive int64

	mu      sync.Mutex
	uploads map[string]stagedUpload
}

// NewFolder binds the importer to dir. Uploads left over from a previous
// run cannot be confirmed any more and are deleted.
func NewFolder(im *Importer, dir string) *Folder {
	f := &Folder{importer: im, dir: dir, now: time.Now, maxArchive: MaxArchiveSize, uploads: map[string]stagedUpload{}}
	if dir != "" {
		_ = os.RemoveAll(filepath.Join(dir, uploadsDirName))
	}
	return f
}

// ImportGifPacks imports every pack in the folder (see Importer.ImportDir):
// the admin panel's "Rescan folder".
func (f *Folder) ImportGifPacks(ctx context.Context, dryRun bool) ([]Result, error) {
	if f == nil || f.importer == nil {
		return nil, fmt.Errorf("gif pack importer is not configured")
	}
	return f.importer.ImportDir(ctx, f.dir, dryRun)
}

func (f *Folder) ready() error {
	if f == nil || f.importer == nil || f.importer.store == nil || f.importer.media == nil {
		return fmt.Errorf("gif pack importer is not configured")
	}
	if f.dir == "" {
		return fmt.Errorf("no gif packs folder is configured (TELESRV_GIF_PACKS_DIR)")
	}
	return nil
}

// installName is the file name a pack is stored under in the folder.
func installName(m Manifest) string { return fmt.Sprintf("%s-v%d.zip", m.PackID, m.Version) }

// Stage stores an uploaded archive next to the folder, checks it completely
// (pack.json, every GIF's size limit, sha256 and container) and dry-runs its
// import. Nothing reaches the catalog or the folder until Install. A pack
// that fails a check is deleted and the error returned.
func (f *Folder) Stage(ctx context.Context, fileName string, archive io.Reader) (Upload, error) {
	if err := f.ready(); err != nil {
		return Upload{}, err
	}
	dir := filepath.Join(f.dir, uploadsDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Upload{}, fmt.Errorf("create uploads folder: %w", err)
	}
	f.sweep()
	id := newUploadID()
	path := filepath.Join(dir, id+".zip")
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return Upload{}, fmt.Errorf("store uploaded pack: %w", err)
	}
	n, err := io.Copy(out, io.LimitReader(archive, f.maxArchive+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
		}
	}()
	switch {
	case err != nil:
		return Upload{}, fmt.Errorf("receive pack archive: %w", err)
	case n > f.maxArchive:
		return Upload{}, ErrArchiveTooLarge
	case n == 0:
		return Upload{}, fmt.Errorf("pack archive is empty")
	}

	name := displayName(fileName)
	up, err := f.inspect(ctx, path, name)
	if err != nil {
		return Upload{}, err
	}
	created := f.now()
	up.UploadID, up.FileName, up.Bytes = id, name, n
	up.ExpiresAt = created.Add(UploadTTL).UTC()
	f.mu.Lock()
	f.uploads[id] = stagedUpload{path: path, fileName: up.FileName, bytes: n, created: created}
	f.mu.Unlock()
	keep = true
	return up, nil
}

// inspect opens, verifies and dry-runs one archive.
func (f *Folder) inspect(ctx context.Context, path, name string) (Upload, error) {
	p, err := OpenPack(path)
	if errors.Is(err, zip.ErrFormat) {
		return Upload{}, fmt.Errorf("%s is not a valid .zip archive", name)
	}
	if err != nil {
		// Name the operator's file, not the staging file's random name.
		return Upload{}, errors.New(strings.ReplaceAll(err.Error(), filepath.Base(path), name))
	}
	defer p.Close()
	p.Source = installName(p.Manifest)
	if err := Verify(ctx, p); err != nil {
		return Upload{}, err
	}
	f.importer.mu.Lock()
	res, err := f.importer.Import(ctx, p, true)
	f.importer.mu.Unlock()
	if err != nil {
		return Upload{}, err
	}
	up := Upload{Author: p.Manifest.Author, Description: p.Manifest.Description, Categories: map[string]int{}, Result: res}
	for _, g := range p.Manifest.Gifs {
		up.Categories[g.Category]++
	}
	return up, nil
}

// displayName is the uploaded file's base name (browsers may send a full
// client path such as C:\fakepath\pack.zip).
func displayName(fileName string) string {
	name := fileName
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "pack.zip"
	}
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

// staged returns a live upload.
func (f *Folder) staged(id string) (stagedUpload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.uploads[id]
	if !ok || f.now().Sub(st.created) > UploadTTL {
		return stagedUpload{}, ErrUploadNotFound
	}
	return st, nil
}

// GetUpload describes a staged upload, including its GIF list.
func (f *Folder) GetUpload(ctx context.Context, id string) (Upload, error) {
	st, err := f.staged(id)
	if err != nil {
		return Upload{}, err
	}
	p, err := OpenPack(st.path)
	if err != nil {
		return Upload{}, err
	}
	defer p.Close()
	up := Upload{
		UploadID: id, FileName: st.fileName, Bytes: st.bytes, Author: p.Manifest.Author,
		Description: p.Manifest.Description, Categories: map[string]int{}, ExpiresAt: st.created.Add(UploadTTL).UTC(),
		Result: Result{PackID: p.Manifest.PackID, Name: p.Manifest.Name, Version: p.Manifest.Version, Source: installName(p.Manifest)},
		Gifs:   make([]UploadGif, 0, len(p.Manifest.Gifs)),
	}
	for _, g := range p.Manifest.Gifs {
		size, _ := p.Assets.Size(g.File)
		up.Categories[g.Category]++
		up.Gifs = append(up.Gifs, UploadGif{ID: g.ID, Title: g.Title, Category: g.Category, Bytes: size})
	}
	return up, nil
}

// UploadGif returns one GIF (MP4 bytes) of a staged upload, for the preview.
func (f *Folder) UploadGif(ctx context.Context, id, gifID string) ([]byte, bool, error) {
	st, err := f.staged(id)
	if err != nil {
		if errors.Is(err, ErrUploadNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	p, err := OpenPack(st.path)
	if err != nil {
		return nil, false, err
	}
	defer p.Close()
	for _, g := range p.Manifest.Gifs {
		if g.ID == gifID {
			data, err := readGif(g, p.Assets)
			if err != nil {
				return nil, false, err
			}
			return data, true, nil
		}
	}
	return nil, false, nil
}

// Install imports a staged upload. A dry run repeats the check against the
// catalog as it is now. Otherwise the archive moves into the folder as
// <pack_id>-v<version>.zip (so every later start sees it), the pack is
// imported, and older archives of the same pack in the folder are deleted.
// A pack older than the imported version is refused.
func (f *Folder) Install(ctx context.Context, id string, dryRun bool) (InstallResult, error) {
	if err := f.ready(); err != nil {
		return InstallResult{}, err
	}
	st, err := f.staged(id)
	if err != nil {
		return InstallResult{}, err
	}
	im := f.importer
	im.mu.Lock()
	defer im.mu.Unlock()

	p, err := OpenPack(st.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return InstallResult{}, ErrUploadNotFound
		}
		return InstallResult{}, err
	}
	name := installName(p.Manifest)
	p.Source = name
	res, err := im.Import(ctx, p, true)
	_ = p.Close()
	out := InstallResult{Result: res, File: name}
	if err != nil {
		return out, err
	}
	if res.Status == StatusOlder {
		return out, fmt.Errorf("pack %s v%d: %w (v%d)", res.PackID, res.Version, ErrOlderVersion, res.FromVersion)
	}
	if dryRun {
		return out, nil
	}

	target := filepath.Join(f.dir, name)
	if err := os.Rename(st.path, target); err != nil {
		return out, fmt.Errorf("store pack in the packs folder: %w", err)
	}
	f.mu.Lock()
	delete(f.uploads, id)
	f.mu.Unlock()

	p, err = OpenPack(target)
	if err != nil {
		return out, err
	}
	p.Source = name
	res, err = im.Import(ctx, p, false)
	packID, version := p.Manifest.PackID, p.Manifest.Version
	_ = p.Close()
	out.Result = res
	if err != nil {
		// The archive stays in the folder: the next start (or a rescan)
		// retries the import.
		return out, err
	}
	for _, c := range packCopies(f.dir, packID) {
		if c.dir || c.name == name || c.version > version {
			continue
		}
		if err := os.Remove(filepath.Join(f.dir, c.name)); err != nil {
			im.log.Warn("gif pack: older archive not removed", zap.String("file", c.name), zap.Error(err))
			continue
		}
		out.Replaced = append(out.Replaced, c.name)
	}
	return out, nil
}

// Remove takes an imported pack off the server: its GIFs leave the catalog
// (their documents stay, so saved GIFs keep working), its archives leave the
// packs folder and its version record is dropped. A pack that is an unpacked
// sub-folder of the packs folder is refused -- the server does not delete
// folders; the operator removes it there first.
func (f *Folder) Remove(ctx context.Context, packID string, dryRun bool) (RemoveResult, error) {
	if err := f.ready(); err != nil {
		return RemoveResult{}, err
	}
	im := f.importer
	im.mu.Lock()
	defer im.mu.Unlock()
	rec, found, err := im.store.GifPack(ctx, packID)
	if err != nil {
		return RemoveResult{}, err
	}
	if !found {
		return RemoveResult{}, ErrPackNotFound
	}
	res := RemoveResult{PackID: rec.PackID, Name: rec.Name, Version: rec.Version, DryRun: dryRun, Files: []string{}}
	copies := packCopies(f.dir, packID)
	for _, c := range copies {
		if c.dir {
			return res, fmt.Errorf("pack %s is the folder %q in the packs folder; delete that folder on the server first", packID, c.name)
		}
		res.Files = append(res.Files, c.name)
	}
	entries, err := im.store.ListGifCatalog(ctx, false, 0)
	if err != nil {
		return res, err
	}
	var ids []int64
	for _, e := range entries {
		if e.PackID == packID {
			ids = append(ids, e.ID)
		}
	}
	res.Removed = len(ids)
	if dryRun {
		return res, nil
	}
	// Files first: should a step below fail, the pack record is still there
	// and Remove can simply be run again.
	for _, c := range copies {
		if err := os.Remove(filepath.Join(f.dir, c.name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, fmt.Errorf("delete %s: %w", c.name, err)
		}
	}
	for _, id := range ids {
		if _, err := im.store.DeleteGifCatalogEntry(ctx, id); err != nil {
			return res, err
		}
	}
	if _, err := im.store.DeleteGifPack(ctx, packID); err != nil {
		return res, err
	}
	return res, nil
}

// sweep deletes expired uploads.
func (f *Folder) sweep() {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	for id, st := range f.uploads {
		if now.Sub(st.created) > UploadTTL {
			_ = os.Remove(st.path)
			delete(f.uploads, id)
		}
	}
}

type packCopy struct {
	name    string
	dir     bool
	version int
}

// packCopies lists the archives and folders in dir that hold packID.
func packCopies(dir, packID string) []packCopy {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []packCopy
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if !e.IsDir() && !strings.EqualFold(filepath.Ext(name), ".zip") {
			continue
		}
		p, err := OpenPack(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if p.Manifest.PackID == packID {
			out = append(out, packCopy{name: name, dir: e.IsDir(), version: p.Manifest.Version})
		}
		_ = p.Close()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func newUploadID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
