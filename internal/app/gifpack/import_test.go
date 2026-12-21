package gifpack

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

// memStore is an in-memory Store: catalog entries, document digests (the
// "file_blobs"), and pack version records.
type memStore struct {
	entries map[int64]domain.GifCatalogEntry
	digests map[int64]string
	packs   map[string]domain.GifPack
	deleted []int64
}

func newMemStore() *memStore {
	return &memStore{entries: map[int64]domain.GifCatalogEntry{}, digests: map[int64]string{}, packs: map[string]domain.GifPack{}}
}

func (s *memStore) GifPack(_ context.Context, id string) (domain.GifPack, bool, error) {
	p, ok := s.packs[id]
	return p, ok, nil
}
func (s *memStore) SaveGifPack(_ context.Context, p domain.GifPack) error {
	s.packs[p.PackID] = p
	return nil
}
func (s *memStore) ListGifCatalog(_ context.Context, onlyEnabled bool, _ int) ([]domain.GifCatalogEntry, error) {
	out := make([]domain.GifCatalogEntry, 0, len(s.entries))
	for _, e := range s.entries {
		if !onlyEnabled || e.Enabled {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
func (s *memStore) GifCatalogDocumentSHA256(_ context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	for _, id := range ids {
		if d, ok := s.digests[id]; ok {
			out[id] = d
		}
	}
	return out, nil
}
func (s *memStore) PutGifCatalogPackEntry(_ context.Context, e domain.GifCatalogEntry) (domain.GifCatalogEntry, error) {
	if old, ok := s.entries[e.ID]; ok {
		e.Enabled, e.CreatedBy = old.Enabled, old.CreatedBy
	}
	s.entries[e.ID] = e
	return e, nil
}
func (s *memStore) DeleteGifCatalogEntry(_ context.Context, id int64) (bool, error) {
	_, ok := s.entries[id]
	delete(s.entries, id)
	s.deleted = append(s.deleted, id)
	return ok, nil
}

func (s *memStore) DeleteGifPack(_ context.Context, id string) (bool, error) {
	_, ok := s.packs[id]
	delete(s.packs, id)
	return ok, nil
}

// byItem returns the pack's entries keyed by item id.
func (s *memStore) byItem(packID string) map[string]domain.GifCatalogEntry {
	out := map[string]domain.GifCatalogEntry{}
	for _, e := range s.entries {
		if e.PackID == packID {
			out[e.PackItemID] = e
		}
	}
	return out
}

// memMedia records uploaded documents into the store's digest table, the way
// files.Service + file_blobs do.
type memMedia struct {
	store   *memStore
	nextID  int64
	uploads []string
}

func (m *memMedia) ImportGifPackDocument(_ context.Context, name string, data []byte, w, h int, d float64) (domain.Document, error) {
	m.nextID++
	id := 1000 + m.nextID
	sum := sha256.Sum256(data)
	m.store.digests[id] = hex.EncodeToString(sum[:])
	m.uploads = append(m.uploads, name)
	return domain.Document{ID: id}, nil
}

// fakeMP4 is enough of an MP4 for the importer's container check.
func fakeMP4(tag string) []byte { return []byte("\x00\x00\x00\x18ftypisom" + tag) }

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type gifSpec struct{ id, title, category, content string }

// buildPack makes a pack (manifest bytes parsed through ParseManifest, the
// same path a real pack takes) plus its files.
func buildPack(t *testing.T, version int, gifs ...gifSpec) (*Pack, []byte) {
	t.Helper()
	assets := MapAssets{}
	list := make([]map[string]any, 0, len(gifs))
	for _, g := range gifs {
		data := fakeMP4(g.content)
		file := "gifs/" + g.id + ".mp4"
		assets[file] = data
		list = append(list, map[string]any{
			"id": g.id, "title": g.title, "category": g.category, "file": file,
			"sha256": digest(data), "width": 320, "height": 240, "duration": 2.5,
		})
	}
	raw, err := json.Marshal(map[string]any{
		"format": 1, "pack_id": "reactions", "name": "Reactions", "version": version, "gifs": list,
	})
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	return &Pack{Manifest: m, Assets: assets, Source: "reactions.zip"}, raw
}

func newTestImporter() (*Importer, *memStore, *memMedia) {
	st := newMemStore()
	md := &memMedia{store: st}
	return NewImporter(st, md, nil), st, md
}

func TestImportFreshPack(t *testing.T) {
	ctx := context.Background()
	im, st, md := newTestImporter()
	pack, _ := buildPack(t, 1,
		gifSpec{"hug", "Hug", "Love", "a"},
		gifSpec{"rage", "Rage", "Anger", "b"},
		gifSpec{"lol", "LOL", "Laughter", "c"})
	res, err := im.Import(ctx, pack, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusImported || res.Uploaded != 3 || res.Reused != 0 || len(md.uploads) != 3 {
		t.Fatalf("result = %+v uploads=%v", res, md.uploads)
	}
	got := st.byItem("reactions")
	for i, want := range []struct{ id, title, cat string }{{"hug", "Hug", "Love"}, {"rage", "Rage", "Anger"}, {"lol", "LOL", "Laughter"}} {
		e := got[want.id]
		if e.Title != want.title || e.Category != want.cat || e.SortOrder != i || !e.Enabled || e.DocumentID == 0 {
			t.Fatalf("entry %s = %+v", want.id, e)
		}
	}
	if p := st.packs["reactions"]; p.Version != 1 || p.GifCount != 3 || p.ManifestSHA256 != pack.Manifest.SHA256() || p.Source != "reactions.zip" {
		t.Fatalf("pack record = %+v", p)
	}
}

func TestReimportSameVersionIsNoOp(t *testing.T) {
	ctx := context.Background()
	im, st, md := newTestImporter()
	pack, _ := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"}, gifSpec{"rage", "Rage", "Anger", "b"})
	if _, err := im.Import(ctx, pack, false); err != nil {
		t.Fatal(err)
	}
	before := st.byItem("reactions")
	res, err := im.Import(ctx, pack, false)
	if err != nil || res.Status != StatusUpToDate || res.Uploaded+res.Reused+res.Removed != 0 {
		t.Fatalf("re-import = %+v err=%v", res, err)
	}
	if len(md.uploads) != 2 || len(st.deleted) != 0 {
		t.Fatalf("re-import touched media/catalog: uploads=%v deleted=%v", md.uploads, st.deleted)
	}
	for id, e := range st.byItem("reactions") {
		if before[id] != e {
			t.Fatalf("entry %s changed: %+v -> %+v", id, before[id], e)
		}
	}
}

func TestSameVersionDifferentContentIsRefused(t *testing.T) {
	ctx := context.Background()
	im, st, _ := newTestImporter()
	v1, _ := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"})
	if _, err := im.Import(ctx, v1, false); err != nil {
		t.Fatal(err)
	}
	changed, _ := buildPack(t, 1, gifSpec{"hug", "Big hug", "Love", "a"})
	if _, err := im.Import(ctx, changed, false); !errors.Is(err, ErrVersionContentChanged) {
		t.Fatalf("err = %v, want ErrVersionContentChanged", err)
	}
	if st.byItem("reactions")["hug"].Title != "Hug" {
		t.Fatal("refused pack still changed the catalog")
	}
}

func TestUpgradeAddsUpdatesAndRemoves(t *testing.T) {
	ctx := context.Background()
	im, st, md := newTestImporter()
	v1, _ := buildPack(t, 1,
		gifSpec{"hug", "Hug", "Love", "a"},
		gifSpec{"rage", "Rage", "Anger", "b"},
		gifSpec{"meh", "Meh", "Neutral", "c"},
		gifSpec{"lol", "LOL", "Laughter", "d"})
	if _, err := im.Import(ctx, v1, false); err != nil {
		t.Fatal(err)
	}
	old := st.byItem("reactions")
	// The operator hid one GIF; an upgrade must keep that choice.
	e := old["rage"]
	e.Enabled = false
	st.entries[e.ID] = e

	v2, _ := buildPack(t, 2,
		gifSpec{"lol", "LOL", "Laughter", "d"},      // moved to the front
		gifSpec{"hug", "Hugs", "Love", "a"},         // retitled
		gifSpec{"rage", "Rage", "Disapproval", "b"}, // recategorised
		gifSpec{"meh", "Meh", "Neutral", "c2"},      // new file
		gifSpec{"wow", "Wow", "Astonishment", "e"})  // new GIF
	res, err := im.Import(ctx, v2, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusUpgraded || res.FromVersion != 1 || res.Uploaded != 2 || res.Removed != 0 {
		t.Fatalf("upgrade = %+v", res)
	}
	got := st.byItem("reactions")
	if got["lol"].SortOrder != 0 || got["hug"].Title != "Hugs" || got["rage"].Category != "Disapproval" || got["rage"].Enabled {
		t.Fatalf("upgraded entries = %+v", got)
	}
	if got["meh"].ID != old["meh"].ID || got["meh"].DocumentID == old["meh"].DocumentID {
		t.Fatalf("changed file must keep the entry and swap the document: %+v -> %+v", old["meh"], got["meh"])
	}
	if got["hug"].DocumentID != old["hug"].DocumentID {
		t.Fatal("unchanged file got a new document")
	}

	v3, _ := buildPack(t, 3, gifSpec{"lol", "LOL", "Laughter", "d"})
	res, err = im.Import(ctx, v3, false)
	if err != nil || res.Removed != 4 || res.Uploaded != 0 {
		t.Fatalf("shrink = %+v err=%v", res, err)
	}
	if len(st.byItem("reactions")) != 1 || len(md.uploads) != 6 {
		t.Fatalf("after shrink entries=%d uploads=%d", len(st.byItem("reactions")), len(md.uploads))
	}

	// An older pack never downgrades the catalog.
	res, err = im.Import(ctx, v1, false)
	if err != nil || res.Status != StatusOlder || len(st.byItem("reactions")) != 1 {
		t.Fatalf("older = %+v err=%v", res, err)
	}
}

// A server whose catalog was filled before packs existed: the pack adopts the
// entries that hold its GIFs (same id, enabled state, document -- nobody's
// saved GIF changes), drops a duplicate and a dead entry, and uploads only
// what the catalog does not have.
func TestImportAdoptsLegacyCatalog(t *testing.T) {
	ctx := context.Background()
	im, st, md := newTestImporter()
	a, b := fakeMP4("a"), fakeMP4("b")
	st.entries[1] = domain.GifCatalogEntry{ID: 1, Title: "hug.gif", DocumentID: 11, Enabled: true, Category: "Love", SourceFilename: "hug.gif"}
	st.entries[2] = domain.GifCatalogEntry{ID: 2, Title: "Rage!", DocumentID: 12, Enabled: false, Category: "Silly"}
	st.entries[3] = domain.GifCatalogEntry{ID: 3, Title: "Rage dup", DocumentID: 13, Enabled: true}
	st.entries[4] = domain.GifCatalogEntry{ID: 4, Title: "Lost", DocumentID: 14, Enabled: true, Category: "Cheers"}
	st.entries[5] = domain.GifCatalogEntry{ID: 5, Title: "Panel upload", DocumentID: 15, Enabled: true}
	st.digests[11], st.digests[12], st.digests[13] = digest(a), digest(b), digest(b)
	st.digests[15] = digest(fakeMP4("other"))

	pack, _ := buildPack(t, 1,
		gifSpec{"hug", "Hug", "Love", "a"},
		gifSpec{"rage", "Rage", "Anger", "b"},
		gifSpec{"lost", "Lost", "Cheers", "c"})
	dry, err := im.Import(ctx, pack, true)
	if err != nil || dry.Adopted != 2 || dry.Uploaded != 1 || dry.Reused != 2 || dry.LegacyRemoved != 2 {
		t.Fatalf("dry run = %+v err=%v", dry, err)
	}
	if len(md.uploads) != 0 || len(st.deleted) != 0 || len(st.packs) != 0 || st.entries[1].PackID != "" {
		t.Fatal("dry run wrote something")
	}

	res, err := im.Import(ctx, pack, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Adopted != 2 || res.Uploaded != 1 || res.Reused != 2 || res.LegacyRemoved != 2 || len(md.uploads) != 1 {
		t.Fatalf("result = %+v uploads=%v", res, md.uploads)
	}
	got := st.byItem("reactions")
	if got["hug"].ID != 1 || got["hug"].DocumentID != 11 || got["hug"].Title != "Hug" {
		t.Fatalf("hug not adopted in place: %+v", got["hug"])
	}
	if got["rage"].ID != 2 || got["rage"].DocumentID != 12 || got["rage"].Enabled || got["rage"].Category != "Anger" {
		t.Fatalf("rage not adopted with its enabled state: %+v", got["rage"])
	}
	if got["lost"].ID == 4 || got["lost"].DocumentID < 1000 {
		t.Fatalf("lost GIF must be re-uploaded as a new entry: %+v", got["lost"])
	}
	if _, ok := st.entries[3]; ok {
		t.Fatal("duplicate legacy entry kept")
	}
	if _, ok := st.entries[4]; ok {
		t.Fatal("dead legacy entry kept")
	}
	if e, ok := st.entries[5]; !ok || e.PackID != "" {
		t.Fatal("unrelated panel upload must stay untouched")
	}
	again, err := im.Import(ctx, pack, false)
	if err != nil || again.Status != StatusUpToDate {
		t.Fatalf("re-import after adoption = %+v err=%v", again, err)
	}
}

// An adopted entry keeps its own document even when another catalog entry
// (here another pack's) holds a byte-identical copy under a different id:
// users who saved that document still find it in the catalog.
func TestImportAdoptionKeepsOwnDocument(t *testing.T) {
	ctx := context.Background()
	im, st, md := newTestImporter()
	a := fakeMP4("a")
	st.entries[1] = domain.GifCatalogEntry{ID: 1, Title: "Hug", DocumentID: 21, Enabled: true, Category: "Love", PackID: "other-pack", PackItemID: "hug"}
	st.entries[2] = domain.GifCatalogEntry{ID: 2, Title: "hug.gif", DocumentID: 22, Enabled: true, Category: "Love"}
	st.digests[21], st.digests[22] = digest(a), digest(a)
	pack, _ := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"})
	res, err := im.Import(ctx, pack, false)
	if err != nil || res.Adopted != 1 || len(md.uploads) != 0 {
		t.Fatalf("result = %+v err=%v uploads=%d", res, err, len(md.uploads))
	}
	if got := st.byItem("reactions")["hug"]; got.ID != 2 || got.DocumentID != 22 {
		t.Fatalf("adopted entry = %+v, want id 2 with its own document 22", got)
	}
	if e := st.entries[1]; e.PackID != "other-pack" || e.DocumentID != 21 {
		t.Fatalf("other pack's entry changed: %+v", e)
	}
}

// Storage eviction can purge a catalog document (which also drops its
// entry); the same pack version restores it on the next import.
func TestImportRepairsMissingGifs(t *testing.T) {
	ctx := context.Background()
	im, st, md := newTestImporter()
	pack, _ := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"}, gifSpec{"rage", "Rage", "Anger", "b"})
	if _, err := im.Import(ctx, pack, false); err != nil {
		t.Fatal(err)
	}
	gone := st.byItem("reactions")["rage"]
	delete(st.entries, gone.ID)
	delete(st.digests, gone.DocumentID)
	res, err := im.Import(ctx, pack, false)
	if err != nil || res.Status != StatusRepaired || res.Uploaded != 1 || len(md.uploads) != 3 {
		t.Fatalf("repair = %+v err=%v uploads=%d", res, err, len(md.uploads))
	}
	if e := st.byItem("reactions")["rage"]; e.Category != "Anger" || e.SortOrder != 1 {
		t.Fatalf("restored entry = %+v", e)
	}
}

func TestImportRejectsFileNotMatchingDigest(t *testing.T) {
	ctx := context.Background()
	im, st, _ := newTestImporter()
	pack, _ := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"})
	pack.Assets.(MapAssets)["gifs/hug.mp4"] = fakeMP4("tampered")
	if _, err := im.Import(ctx, pack, false); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("err = %v, want a sha256 mismatch", err)
	}
	if len(st.packs) != 0 {
		t.Fatal("a failed import must not record the pack version")
	}
	notMP4 := []byte("GIF89a not an mp4")
	pack.Manifest.Gifs[0].SHA256 = digest(notMP4)
	pack.Assets.(MapAssets)["gifs/hug.mp4"] = notMP4
	if _, err := im.Import(ctx, pack, false); err == nil || !strings.Contains(err.Error(), "not an MP4") {
		t.Fatalf("err = %v, want not an MP4", err)
	}
}

// oversizedAssets reports one file as bigger than it is, so the 50 MB limit
// can be tested without allocating 50 MB.
type oversizedAssets struct {
	MapAssets
	file string
	size int64
}

func (a oversizedAssets) Size(p string) (int64, error) {
	if p == a.file {
		return a.size, nil
	}
	return a.MapAssets.Size(p)
}

// A pack carrying a GIF file over MaxFileSize is refused whole before
// anything is written, with an error naming the file and the limit; a file
// of exactly MaxFileSize is fine.
func TestImportRejectsOversizedFile(t *testing.T) {
	ctx := context.Background()
	im, st, md := newTestImporter()
	pack, _ := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"}, gifSpec{"rage", "Rage", "Anger", "b"})
	files := pack.Assets.(MapAssets)
	pack.Assets = oversizedAssets{MapAssets: files, file: "gifs/rage.mp4", size: MaxFileSize + 1}
	_, err := im.Import(ctx, pack, false)
	if !errors.Is(err, ErrFileTooLarge) || !strings.Contains(err.Error(), "gifs/rage.mp4") || !strings.Contains(err.Error(), "50 MB") {
		t.Fatalf("err = %v, want ErrFileTooLarge naming gifs/rage.mp4 and the 50 MB limit", err)
	}
	if len(md.uploads) != 0 || len(st.entries) != 0 || len(st.packs) != 0 {
		t.Fatal("an oversized pack must not be partly imported")
	}
	pack.Assets = oversizedAssets{MapAssets: files, file: "gifs/rage.mp4", size: MaxFileSize}
	if _, err := im.Import(ctx, pack, false); err != nil {
		t.Fatalf("a file of exactly the limit was refused: %v", err)
	}
}

// The same limit holds for packs read from disk: the folder's file size is
// checked without reading the file.
func TestOpenPackReportsOversizedFolderFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "gifs"), 0o755); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "gifs", "big.mp4")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxFileSize + 1); err != nil { // sparse: no 50 MB written
		t.Fatal(err)
	}
	f.Close()
	assets := fsAssets{fsys: os.DirFS(dir)}
	if size, err := assets.Size("gifs/big.mp4"); err != nil || size != MaxFileSize+1 {
		t.Fatalf("Size = %d, %v", size, err)
	}
	if _, err := assets.Open("gifs/big.mp4"); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("Open err = %v, want ErrFileTooLarge", err)
	}
}

func TestParseManifestRejectsInvalidPacks(t *testing.T) {
	good := func() map[string]any {
		return map[string]any{
			"format": 1, "pack_id": "reactions", "name": "Reactions", "version": 1,
			"gifs": []any{map[string]any{
				"id": "hug", "title": "Hug", "category": "Love", "file": "gifs/hug.mp4",
				"sha256": strings.Repeat("ab", 32), "width": 320, "height": 240, "duration": 2.0,
			}},
		}
	}
	gif := func(m map[string]any) map[string]any { return m["gifs"].([]any)[0].(map[string]any) }
	cases := map[string]func(m map[string]any){
		"format 2":      func(m map[string]any) { m["format"] = 2 },
		"bad pack id":   func(m map[string]any) { m["pack_id"] = "Reactions!" },
		"no name":       func(m map[string]any) { m["name"] = " " },
		"version 0":     func(m map[string]any) { m["version"] = 0 },
		"no gifs":       func(m map[string]any) { m["gifs"] = []any{} },
		"unknown field": func(m map[string]any) { gif(m)["catgory"] = "Love" },
		"bad category":  func(m map[string]any) { gif(m)["category"] = "Happy" },
		"no category":   func(m map[string]any) { gif(m)["category"] = "" },
		"path escape":   func(m map[string]any) { gif(m)["file"] = "../hug.mp4" },
		"absolute path": func(m map[string]any) { gif(m)["file"] = "/etc/hug.mp4" },
		"not mp4":       func(m map[string]any) { gif(m)["file"] = "gifs/hug.gif" },
		"bad sha":       func(m map[string]any) { gif(m)["sha256"] = "XYZ" },
		"zero size":     func(m map[string]any) { gif(m)["width"] = 0 },
		"zero duration": func(m map[string]any) { gif(m)["duration"] = 0 },
		"long title":    func(m map[string]any) { gif(m)["title"] = strings.Repeat("x", 129) },
		"duplicate id": func(m map[string]any) {
			m["gifs"] = append(m["gifs"].([]any), copyGif(gif(m), "file", "gifs/b.mp4", "sha256", strings.Repeat("cd", 32)))
		},
		"duplicate file": func(m map[string]any) {
			m["gifs"] = append(m["gifs"].([]any), copyGif(gif(m), "id", "b", "sha256", strings.Repeat("cd", 32)))
		},
		"duplicate digest": func(m map[string]any) {
			m["gifs"] = append(m["gifs"].([]any), copyGif(gif(m), "id", "b", "file", "gifs/b.mp4"))
		},
	}
	raw, _ := json.Marshal(good())
	if _, err := ParseManifest(raw); err != nil {
		t.Fatalf("good manifest rejected: %v", err)
	}
	for name, mutate := range cases {
		m := good()
		mutate(m)
		raw, _ := json.Marshal(m)
		if _, err := ParseManifest(raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func copyGif(g map[string]any, kv ...string) map[string]any {
	out := map[string]any{}
	for k, v := range g {
		out[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

// ImportDir reads zips and folders, keeps the highest version of a pack, and
// imports the real files through the same checks.
func TestImportDirReadsZipAndFolderPacks(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	v1, raw1 := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"})
	v2, raw2 := buildPack(t, 2, gifSpec{"hug", "Hug", "Love", "a"}, gifSpec{"rage", "Rage", "Anger", "b"})
	writeZip(t, filepath.Join(dir, "reactions-v1.zip"), raw1, v1.Assets.(MapAssets))
	folder := filepath.Join(dir, "reactions-v2")
	for name, data := range v2.Assets.(MapAssets) {
		p := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, ManifestFile), raw2, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.zip"), []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	im, st, _ := newTestImporter()
	results, err := im.ImportDir(ctx, dir, false)
	if err != nil || len(results) != 1 || results[0].Version != 2 || results[0].Source != "reactions-v2" || results[0].Error != "" {
		t.Fatalf("results = %+v err=%v", results, err)
	}
	if len(st.byItem("reactions")) != 2 {
		t.Fatalf("catalog = %+v", st.entries)
	}
	// A zip is read the same way.
	im2, st2, _ := newTestImporter()
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if results, err := im2.ImportDir(ctx, dir, false); err != nil || len(results) != 1 || results[0].Source != "reactions-v1.zip" {
		t.Fatalf("zip results = %+v err=%v", results, err)
	}
	if len(st2.byItem("reactions")) != 1 {
		t.Fatalf("zip catalog = %+v", st2.entries)
	}
	if results, err := im2.ImportDir(ctx, filepath.Join(dir, "missing"), false); err != nil || len(results) != 0 {
		t.Fatalf("missing dir = %+v err=%v", results, err)
	}
}

func writeZip(t *testing.T, path string, manifest []byte, files MapAssets) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	add := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	add(ManifestFile, manifest)
	for name, data := range files {
		add(name, data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}
