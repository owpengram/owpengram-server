package stickerpack

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

// memStore is an in-memory Store.
type memStore struct {
	packs     map[string]domain.InstalledStickerPack
	effects   map[string][]domain.AvailableEffect
	sets      map[int64]domain.StickerSet
	docs      map[int64]domain.StickerPackDocumentState
	reactions []domain.AvailableReaction
}

func newMemStore() *memStore {
	return &memStore{
		packs: map[string]domain.InstalledStickerPack{}, effects: map[string][]domain.AvailableEffect{},
		sets: map[int64]domain.StickerSet{}, docs: map[int64]domain.StickerPackDocumentState{},
	}
}

func (s *memStore) StickerPack(_ context.Context, id string) (domain.InstalledStickerPack, bool, error) {
	p, ok := s.packs[id]
	return p, ok, nil
}
func (s *memStore) ListStickerPacks(context.Context) ([]domain.InstalledStickerPack, error) {
	var out []domain.InstalledStickerPack
	for _, p := range s.packs {
		out = append(out, p)
	}
	return out, nil
}
func (s *memStore) SaveStickerPack(_ context.Context, p domain.InstalledStickerPack, effects []domain.AvailableEffect) error {
	s.packs[p.PackID] = p
	s.effects[p.PackID] = effects
	return nil
}
func (s *memStore) DeleteStickerPack(_ context.Context, id string) (bool, error) {
	_, ok := s.packs[id]
	delete(s.packs, id)
	delete(s.effects, id)
	return ok, nil
}
func (s *memStore) SystemPackEffects(context.Context) ([]domain.AvailableEffect, bool, error) {
	for id, p := range s.packs {
		if p.Kind == KindSystem {
			return s.effects[id], true, nil
		}
	}
	return nil, false, nil
}
func (s *memStore) StickerSetsByID(_ context.Context, ids []int64) (map[int64]domain.StickerSet, error) {
	out := map[int64]domain.StickerSet{}
	for _, id := range ids {
		if set, ok := s.sets[id]; ok {
			out[id] = set
		}
	}
	return out, nil
}
func (s *memStore) StickerSetsOfPack(_ context.Context, packID string) ([]domain.StickerSet, error) {
	var out []domain.StickerSet
	for _, set := range s.sets {
		if set.PackID == packID && !set.Deleted {
			out = append(out, set)
		}
	}
	return out, nil
}
func (s *memStore) LiveShortNameOwners(_ context.Context, names []string) (map[string]int64, error) {
	out := map[string]int64{}
	for _, n := range names {
		for _, set := range s.sets {
			if !set.Deleted && strings.EqualFold(set.ShortName, n) {
				out[strings.ToLower(n)] = set.ID
			}
		}
	}
	return out, nil
}
func (s *memStore) SystemKeyOwners(_ context.Context, keys []string) (map[string]int64, error) {
	out := map[string]int64{}
	for _, k := range keys {
		for _, set := range s.sets {
			if set.SystemKey == k {
				out[k] = set.ID
			}
		}
	}
	return out, nil
}
func (s *memStore) Documents(_ context.Context, ids []int64) (map[int64]domain.StickerPackDocumentState, error) {
	out := map[int64]domain.StickerPackDocumentState{}
	for _, id := range ids {
		if d, ok := s.docs[id]; ok {
			out[id] = d
		}
	}
	return out, nil
}
func (s *memStore) PutPackStickerSet(_ context.Context, set domain.StickerSet) error {
	for _, other := range s.sets {
		if other.ID != set.ID && !other.Deleted && strings.EqualFold(other.ShortName, set.ShortName) {
			return domain.ErrStickerSetShortNameOccupied
		}
	}
	set.Deleted = false
	s.sets[set.ID] = set
	return nil
}
func (s *memStore) SoftDeleteStickerSet(_ context.Context, id int64) error {
	set := s.sets[id]
	set.Deleted = true
	s.sets[id] = set
	return nil
}
func (s *memStore) ReplaceAvailableReactions(_ context.Context, r []domain.AvailableReaction) error {
	s.reactions = append([]domain.AvailableReaction(nil), r...)
	return nil
}

// memMedia is an in-memory Media writing document states into the store.
type memMedia struct {
	store    *memStore
	puts     []domain.StickerPackDocument
	uploads  int
	cached   map[int64]domain.StickerSet
	dropped  map[int64]bool
	effects  []domain.AvailableEffect
	lastDocs map[int64]domain.Document
}

func newMemMedia(store *memStore) *memMedia {
	return &memMedia{store: store, cached: map[int64]domain.StickerSet{}, dropped: map[int64]bool{}, lastDocs: map[int64]domain.Document{}}
}

func (m *memMedia) PutStickerPackDocument(_ context.Context, in domain.StickerPackDocument) (domain.Document, error) {
	m.puts = append(m.puts, in)
	st := m.store.docs[in.ID]
	st.AccessHash = in.AccessHash
	if in.Data != nil {
		m.uploads++
		sum := sha256.Sum256(in.Data)
		st.BlobSHA256, st.BlobSize = hex.EncodeToString(sum[:]), int64(len(in.Data))
	}
	m.store.docs[in.ID] = st
	doc := domain.Document{ID: in.ID, AccessHash: in.AccessHash, MimeType: in.MimeType, Size: in.Size, Attributes: in.Attributes}
	m.lastDocs[in.ID] = doc
	return doc, nil
}
func (m *memMedia) CacheStickerPackSet(set domain.StickerSet, _ []domain.Document) {
	m.cached[set.ID] = set
}
func (m *memMedia) DropCachedStickerSet(set domain.StickerSet) { m.dropped[set.ID] = true }
func (m *memMedia) SetAvailableEffects(e []domain.AvailableEffect) {
	m.effects = append([]domain.AvailableEffect(nil), e...)
}

// ---- pack builders ----

var webmMagic = []byte{0x1a, 0x45, 0xdf, 0xa3}

func webmBytes(tag string) []byte {
	return append(append([]byte(nil), webmMagic...), []byte("webm-"+tag)...)
}
func tgsBytes(tag string) []byte { return append([]byte{0x1f, 0x8b, 8, 0}, []byte("tgs-"+tag)...) }
func webpBytes(tag string) []byte {
	return append([]byte("RIFF\x00\x00\x00\x00WEBP"), []byte("thumb-"+tag)...)
}

func hexSum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

type testItem struct {
	docID int64
	tag   string
	emoji []string
	kw    []string
}

type testSet struct {
	id        int64
	short     string
	title     string
	typ       string // stickers / emoji
	featured  bool
	order     int
	systemKey string
	items     []testItem
}

type testPack struct {
	id        string
	kind      string
	version   int
	sets      []testSet
	reactions []map[string]any
	effects   []map[string]any
	loose     []testItem
	extra     map[string][]byte
}

// build returns pack.json plus the files of p.
func (p testPack) build(t *testing.T) MapAssets {
	t.Helper()
	files := MapAssets{}
	var sets []map[string]any
	itemJSON := func(dir string, it testItem, typ string) map[string]any {
		var data []byte
		var mime, ext string
		w, h := 512, 512
		switch typ {
		case TypeEmoji:
			data, mime, ext, w, h = webmBytes(it.tag), MimeWebM, "webm", 100, 100
		case "tgs":
			data, mime, ext = tgsBytes(it.tag), MimeTGS, "tgs"
		default:
			data, mime, ext = webmBytes(it.tag), MimeWebM, "webm"
		}
		file := fmt.Sprintf("%s/%d.%s", dir, it.docID, ext)
		files[file] = data
		thumb := webpBytes(it.tag)
		thumbFile := fmt.Sprintf("%s/%d.thumb.webp", dir, it.docID)
		files[thumbFile] = thumb
		out := map[string]any{
			"document_id": it.docID, "access_hash": it.docID + 1, "file": file, "sha256": hexSum(data),
			"size": len(data), "mime": mime, "width": w, "height": h,
			"thumb": thumbFile, "thumb_sha256": hexSum(thumb), "date": "2026-12-21T00:00:00Z",
		}
		if mime == MimeWebM {
			out["duration"] = 2.5
		}
		if it.emoji != nil {
			out["emoji"] = it.emoji
		}
		if len(it.kw) > 0 {
			out["keywords"] = it.kw
		}
		return out
	}
	for _, s := range p.sets {
		typ := s.typ
		if typ == "" {
			typ = TypeStickers
		}
		format := FormatVideo
		itemType := typ
		if s.systemKey != "" {
			format, itemType = FormatAnimated, "tgs"
		}
		var items []map[string]any
		for _, it := range s.items {
			if it.emoji == nil {
				it.emoji = []string{"🙂"}
			}
			items = append(items, itemJSON(s.short, it, itemType))
		}
		set := map[string]any{
			"id": s.id, "access_hash": s.id + 7, "short_name": s.short, "title": s.title,
			"type": typ, "format": format, "items": items,
		}
		if s.featured {
			set["featured"] = true
			set["featured_order"] = s.order
		}
		if s.systemKey != "" {
			set["system_key"] = s.systemKey
		}
		sets = append(sets, set)
	}
	var loose []map[string]any
	for _, it := range p.loose {
		m := itemJSON("documents", it, "tgs")
		m["attributes"] = []map[string]any{{"_": "DocumentAttributeAnimated"}}
		loose = append(loose, m)
	}
	kind := p.kind
	if kind == "" {
		kind = KindStickers
	}
	manifest := map[string]any{
		"format": 1, "pack_id": p.id, "kind": kind, "name": "Pack " + p.id, "version": p.version,
		"license": "MIT", "sets": sets,
	}
	if loose != nil {
		manifest["documents"] = loose
	}
	if p.reactions != nil {
		manifest["reactions"] = p.reactions
	}
	if p.effects != nil {
		manifest["effects"] = p.effects
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	files[ManifestFile] = raw
	for k, v := range p.extra {
		files[k] = v
	}
	return files
}

func (p testPack) pack(t *testing.T) *Pack {
	t.Helper()
	files := p.build(t)
	m, err := ParseManifest(files[ManifestFile])
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return &Pack{Manifest: m, Assets: files, Source: p.id + ".zip"}
}

func zipBytes(t *testing.T, files MapAssets) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names, _ := files.List()
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeZip(t *testing.T, dir, name string, files MapAssets) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, zipBytes(t, files), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func animalsPack(version int, title string) testPack {
	return testPack{id: "owpengram-animals", version: version, sets: []testSet{{
		id: 1279555253068482821, short: "BasicAnimals", title: title, featured: true, order: 100,
		items: []testItem{{docID: 101, tag: "cat", emoji: []string{"😹", "🐱"}, kw: []string{"cat"}}, {docID: 102, tag: "dog", emoji: []string{"🐶"}}},
	}}}
}

func newTestImporter() (*Importer, *memStore, *memMedia) {
	store := newMemStore()
	media := newMemMedia(store)
	return NewImporter(store, media, nil), store, media
}
