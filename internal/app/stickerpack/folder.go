package stickerpack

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

// MaxArchiveSize bounds one pack .zip uploaded through the admin panel.
const MaxArchiveSize = 512 << 20

// UploadTTL is how long an uploaded, not yet confirmed pack waits.
const UploadTTL = time.Hour

// uploadsDirName is the folder inside the packs folder for uploads waiting
// for confirmation. ScanDir skips dot-folders.
const uploadsDirName = ".uploads"

var (
	ErrArchiveTooLarge = fmt.Errorf("pack archive is over the %d MB upload limit", MaxArchiveSize>>20)
	ErrUploadNotFound  = errors.New("uploaded pack not found (it expired, was already imported or the server restarted); upload it again")
	ErrPackNotFound    = errors.New("sticker pack not found")
	ErrOlderVersion    = errors.New("the server already has a newer version of this pack")
	// ErrSystemPackRemoval refuses removing the system pack: animated emoji,
	// dice, reactions and effects would stop working.
	ErrSystemPackRemoval = errors.New("the system pack can't be removed: animated emoji, dice, reactions and message effects depend on it; it is built into the server and updates with it")
)

// UploadItem is one document of an uploaded pack, for the panel's preview.
type UploadItem struct {
	DocumentID string   `json:"document_id"`
	Name       string   `json:"name,omitempty"`
	Emoji      []string `json:"emoji,omitempty"`
	Mime       string   `json:"mime"`
	Bytes      int64    `json:"bytes"`
	HasThumb   bool     `json:"has_thumb,omitempty"`
}

// UploadSet is one set of an uploaded pack, for the panel's preview.
type UploadSet struct {
	ID        string       `json:"id"`
	ShortName string       `json:"short_name"`
	Title     string       `json:"title"`
	Type      string       `json:"type"`
	Format    string       `json:"format"`
	SystemKey string       `json:"system_key,omitempty"`
	Featured  bool         `json:"featured,omitempty"`
	Count     int          `json:"count"`
	Items     []UploadItem `json:"items,omitempty"`
}

// Upload is a pack uploaded through the admin panel and checked, waiting for
// the operator to confirm its import. Result is the dry run of that import.
type Upload struct {
	UploadID    string      `json:"upload_id"`
	FileName    string      `json:"file_name"`
	Bytes       int64       `json:"bytes"`
	Author      string      `json:"author,omitempty"`
	Description string      `json:"description,omitempty"`
	License     string      `json:"license,omitempty"`
	LicenseNote string      `json:"license_note,omitempty"`
	Homepage    string      `json:"homepage,omitempty"`
	Result      Result      `json:"result"`
	ExpiresAt   time.Time   `json:"expires_at"`
	Sets        []UploadSet `json:"sets,omitempty"`
}

// InstallResult reports a confirmed upload.
type InstallResult struct {
	Result
	File     string   `json:"file"`
	Replaced []string `json:"replaced,omitempty"`
}

// RemoveResult reports a pack removal.
type RemoveResult struct {
	PackID  string   `json:"pack_id"`
	Name    string   `json:"name"`
	Version int      `json:"version"`
	DryRun  bool     `json:"dry_run,omitempty"`
	Removed int      `json:"removed"`
	Sets    []string `json:"sets"`
	Files   []string `json:"files"`
}

type stagedUpload struct {
	path     string
	fileName string
	bytes    int64
	created  time.Time
}

// Folder is the server's sticker packs folder (TELESRV_STICKER_PACKS_DIR) as
// the admin panel manages it: rescan, upload (check, dry run, confirm),
// remove -- the same flow as GIF packs.
type Folder struct {
	importer   *Importer
	dir        string
	now        func() time.Time
	maxArchive int64

	mu      sync.Mutex
	uploads map[string]stagedUpload
}

// NewFolder binds the importer to dir. Leftover uploads are deleted.
func NewFolder(im *Importer, dir string) *Folder {
	f := &Folder{importer: im, dir: dir, now: time.Now, maxArchive: MaxArchiveSize, uploads: map[string]stagedUpload{}}
	if dir != "" {
		_ = os.RemoveAll(filepath.Join(dir, uploadsDirName))
	}
	return f
}

// Dir is the packs folder.
func (f *Folder) Dir() string {
	if f == nil {
		return ""
	}
	return f.dir
}

// ImportStickerPacks imports every pack in the folder ("Rescan folder").
func (f *Folder) ImportStickerPacks(ctx context.Context, dryRun bool) ([]Result, error) {
	if f == nil || f.importer == nil {
		return nil, fmt.Errorf("sticker pack importer is not configured")
	}
	return f.importer.ImportDir(ctx, f.dir, dryRun)
}

func (f *Folder) ready() error {
	if f == nil {
		return fmt.Errorf("sticker pack importer is not configured")
	}
	if err := f.importer.configured(); err != nil {
		return err
	}
	if f.dir == "" {
		return fmt.Errorf("no sticker packs folder is configured (TELESRV_STICKER_PACKS_DIR)")
	}
	return nil
}

func installName(m Manifest) string { return fmt.Sprintf("%s-v%d.zip", m.PackID, m.Version) }

// Stage stores an uploaded archive, checks it completely and dry-runs its
// import. Nothing changes until Install.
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
	f.uploads[id] = stagedUpload{path: path, fileName: name, bytes: n, created: created}
	f.mu.Unlock()
	keep = true
	up.Sets = nil // the command result (audit log) carries only the summary
	return up, nil
}

func (f *Folder) inspect(ctx context.Context, path, name string) (Upload, error) {
	p, err := OpenPack(path)
	if errors.Is(err, zip.ErrFormat) {
		return Upload{}, fmt.Errorf("%s is not a valid .zip archive", name)
	}
	if err != nil {
		return Upload{}, errors.New(strings.ReplaceAll(err.Error(), filepath.Base(path), name))
	}
	defer p.Close()
	if p.Manifest.Kind == KindSystem {
		return Upload{}, ErrSystemPackBuiltIn
	}
	p.Source = installName(p.Manifest)
	if err := Verify(ctx, p); err != nil {
		return Upload{}, err
	}
	res, err := f.importer.Import(ctx, p, true)
	if err != nil {
		return Upload{}, err
	}
	return describe(p, res), nil
}

func describe(p *Pack, res Result) Upload {
	m := p.Manifest
	up := Upload{Author: m.Author, Description: m.Description, License: m.License, LicenseNote: m.LicenseNote,
		Homepage: m.Homepage, Result: res}
	for _, s := range m.Sets {
		us := UploadSet{ID: fmt.Sprint(s.ID), ShortName: s.ShortName, Title: s.Title, Type: s.Type, Format: s.Format,
			SystemKey: s.SystemKey, Featured: s.Featured, Count: len(s.Items), Items: make([]UploadItem, 0, len(s.Items))}
		for _, it := range s.Items {
			us.Items = append(us.Items, UploadItem{DocumentID: fmt.Sprint(it.DocumentID), Name: it.Name, Emoji: it.Emoji,
				Mime: it.Mime, Bytes: it.Size, HasThumb: it.Thumb != ""})
		}
		up.Sets = append(up.Sets, us)
	}
	return up
}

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

func (f *Folder) staged(id string) (stagedUpload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.uploads[id]
	if !ok || f.now().Sub(st.created) > UploadTTL {
		return stagedUpload{}, ErrUploadNotFound
	}
	return st, nil
}

// GetUpload describes a staged upload, including its sets and items.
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
	m := p.Manifest
	up := describe(p, Result{PackID: m.PackID, Kind: m.Kind, Name: m.Name, Version: m.Version,
		Source: installName(m), Sets: len(m.Sets), Items: m.ItemCount()})
	up.UploadID, up.FileName, up.Bytes = id, st.fileName, st.bytes
	up.ExpiresAt = st.created.Add(UploadTTL).UTC()
	return up, nil
}

// UploadFile returns a staged upload's item file (thumb=false) or its thumb,
// with its content type, for the preview grid.
func (f *Folder) UploadFile(ctx context.Context, id string, documentID int64, thumb bool) ([]byte, string, bool, error) {
	st, err := f.staged(id)
	if err != nil {
		if errors.Is(err, ErrUploadNotFound) {
			return nil, "", false, nil
		}
		return nil, "", false, err
	}
	p, err := OpenPack(st.path)
	if err != nil {
		return nil, "", false, err
	}
	defer p.Close()
	for _, it := range allItems(p.Manifest) {
		if it.DocumentID != documentID {
			continue
		}
		if thumb {
			if it.Thumb == "" {
				return nil, "", false, nil
			}
			data, err := readVerified(p.Assets, it.Thumb, it.ThumbSHA256)
			if err != nil {
				return nil, "", false, err
			}
			return data, imageMime(data), true, nil
		}
		data, err := readItem(p.Assets, it)
		if err != nil {
			return nil, "", false, err
		}
		return data, it.Mime, true, nil
	}
	return nil, "", false, nil
}

func imageMime(data []byte) string {
	switch {
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8:
		return "image/jpeg"
	case sniffMime(data) == MimePNG:
		return MimePNG
	default:
		return MimeWebP
	}
}

// Install imports a staged upload; see gifpack.Folder.Install for the flow.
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
	res, err := im.importLocked(ctx, p, true)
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
	res, err = im.importLocked(ctx, p, false)
	packID, version := p.Manifest.PackID, p.Manifest.Version
	_ = p.Close()
	out.Result = res
	if err != nil {
		return out, err
	}
	for _, c := range packCopies(f.dir, packID) {
		if c.dir || c.name == name || c.version > version {
			continue
		}
		if err := os.Remove(filepath.Join(f.dir, c.name)); err != nil {
			im.log.Warn("sticker pack: older archive not removed", zap.String("file", c.name), zap.Error(err))
			continue
		}
		out.Replaced = append(out.Replaced, c.name)
	}
	return out, nil
}

// Remove takes an imported pack off the server: its sets are soft-deleted
// (documents stay, so stickers in messages and favourites keep working), its
// archives leave the folder and its version record is dropped. The system
// pack, and a pack that is an unpacked folder, are refused.
func (f *Folder) Remove(ctx context.Context, packID string, dryRun bool) (RemoveResult, error) {
	if err := f.ready(); err != nil {
		return RemoveResult{}, err
	}
	im := f.importer
	im.mu.Lock()
	defer im.mu.Unlock()
	rec, found, err := im.store.StickerPack(ctx, packID)
	if err != nil {
		return RemoveResult{}, err
	}
	if !found {
		return RemoveResult{}, ErrPackNotFound
	}
	res := RemoveResult{PackID: rec.PackID, Name: rec.Name, Version: rec.Version, DryRun: dryRun, Files: []string{}, Sets: []string{}}
	if rec.Kind == KindSystem {
		return res, ErrSystemPackRemoval
	}
	copies := packCopies(f.dir, packID)
	for _, c := range copies {
		if c.dir {
			return res, fmt.Errorf("pack %s is the folder %q in the packs folder; delete that folder on the server first", packID, c.name)
		}
		res.Files = append(res.Files, c.name)
	}
	sets, err := im.store.StickerSetsOfPack(ctx, packID)
	if err != nil {
		return res, err
	}
	for _, s := range sets {
		res.Sets = append(res.Sets, s.ShortName)
	}
	res.Removed = len(sets)
	if dryRun {
		return res, nil
	}
	for _, c := range copies {
		if err := os.Remove(filepath.Join(f.dir, c.name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, fmt.Errorf("delete %s: %w", c.name, err)
		}
	}
	for _, s := range sets {
		if err := im.store.SoftDeleteStickerSet(ctx, s.ID); err != nil {
			return res, err
		}
		im.media.DropCachedStickerSet(s)
	}
	if _, err := im.store.DeleteStickerPack(ctx, packID); err != nil {
		return res, err
	}
	im.log.Info("sticker pack removed", zap.String("pack", packID), zap.Int("sets", len(sets)))
	return res, nil
}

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
