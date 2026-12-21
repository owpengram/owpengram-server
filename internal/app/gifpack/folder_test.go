package gifpack

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// zipBytes builds a pack archive in memory (via writeZip).
func zipBytes(t *testing.T, manifest []byte, files MapAssets) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pack.zip")
	writeZip(t, path, manifest, files)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// zipWithout builds an archive holding only files, no pack.json.
func zipWithout(t *testing.T, files MapAssets) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newTestFolder(t *testing.T) (*Folder, *memStore, *memMedia, string) {
	t.Helper()
	im, st, md := newTestImporter()
	dir := t.TempDir()
	return NewFolder(im, dir), st, md, dir
}

func folderFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func uploadsLeft(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, uploadsDirName))
	if err != nil {
		return 0
	}
	return len(entries)
}

// Upload -> preview -> confirm: nothing reaches the catalog or the folder
// before Install; Install stores <pack_id>-v<version>.zip and imports it; the
// same archive uploaded again is reported up to date.
func TestFolderUploadInstallAndReupload(t *testing.T) {
	ctx := context.Background()
	f, st, md, dir := newTestFolder(t)
	pack, raw := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"}, gifSpec{"rage", "Rage", "Anger", "b"})
	archive := zipBytes(t, raw, pack.Assets.(MapAssets))

	up, err := f.Stage(ctx, `C:\fakepath\reactions.zip`, bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	if up.UploadID == "" || up.FileName != "reactions.zip" || up.Bytes != int64(len(archive)) {
		t.Fatalf("upload = %+v", up)
	}
	r := up.Result
	if !r.DryRun || r.Status != StatusImported || r.Uploaded != 2 || r.PackID != "reactions" || r.Version != 1 || r.Source != "reactions-v1.zip" {
		t.Fatalf("dry run = %+v", r)
	}
	if up.Categories["Love"] != 1 || up.Categories["Anger"] != 1 {
		t.Fatalf("categories = %v", up.Categories)
	}
	if len(st.entries) != 0 || len(st.packs) != 0 || len(md.uploads) != 0 || len(folderFiles(t, dir)) != 0 {
		t.Fatal("a staged upload must not touch the catalog or the packs folder")
	}

	full, err := f.GetUpload(ctx, up.UploadID)
	if err != nil || len(full.Gifs) != 2 || full.Gifs[0].ID != "hug" || full.Gifs[1].Category != "Anger" {
		t.Fatalf("GetUpload = %+v err=%v", full, err)
	}
	mp4, found, err := f.UploadGif(ctx, up.UploadID, "rage")
	if err != nil || !found || !bytes.Equal(mp4, fakeMP4("b")) {
		t.Fatalf("UploadGif = %q found=%v err=%v", mp4, found, err)
	}
	if _, found, _ := f.UploadGif(ctx, up.UploadID, "nope"); found {
		t.Fatal("unknown gif id found")
	}

	dry, err := f.Install(ctx, up.UploadID, true)
	if err != nil || dry.Status != StatusImported || len(st.entries) != 0 {
		t.Fatalf("install dry run = %+v err=%v", dry, err)
	}
	res, err := f.Install(ctx, up.UploadID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusImported || res.Uploaded != 2 || res.File != "reactions-v1.zip" {
		t.Fatalf("install = %+v", res)
	}
	if got := folderFiles(t, dir); len(got) != 1 || got[0] != "reactions-v1.zip" {
		t.Fatalf("folder = %v", got)
	}
	if len(st.byItem("reactions")) != 2 || st.packs["reactions"].Source != "reactions-v1.zip" {
		t.Fatalf("catalog = %+v pack = %+v", st.entries, st.packs)
	}
	if uploadsLeft(t, dir) != 0 {
		t.Fatal("the staged file must move into the folder")
	}
	if _, err := f.Install(ctx, up.UploadID, false); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("second install err = %v, want ErrUploadNotFound", err)
	}

	again, err := f.Stage(ctx, "reactions.zip", bytes.NewReader(archive))
	if err != nil || again.Result.Status != StatusUpToDate || again.Result.Uploaded+again.Result.Reused != 0 {
		t.Fatalf("re-upload = %+v err=%v", again, err)
	}
	// The start-up import still sees the stored pack, and it is up to date.
	results, err := f.ImportGifPacks(ctx, false)
	if err != nil || len(results) != 1 || results[0].Status != StatusUpToDate {
		t.Fatalf("rescan = %+v err=%v", results, err)
	}
}

// A newer version replaces the older archive in the folder; an older one is
// refused at install.
func TestFolderInstallReplacesOlderAndRefusesOlder(t *testing.T) {
	ctx := context.Background()
	f, st, _, dir := newTestFolder(t)
	v1, raw1 := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"})
	v2, raw2 := buildPack(t, 2, gifSpec{"hug", "Hug", "Love", "a"}, gifSpec{"lol", "LOL", "Laughter", "c"})
	zip1 := zipBytes(t, raw1, v1.Assets.(MapAssets))
	zip2 := zipBytes(t, raw2, v2.Assets.(MapAssets))
	// An older copy of the pack dropped into the folder by hand, under
	// another name, is replaced too.
	if err := os.WriteFile(filepath.Join(dir, "my-reactions.zip"), zip1, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ImportGifPacks(ctx, false); err != nil {
		t.Fatal(err)
	}

	up, err := f.Stage(ctx, "reactions-v2.zip", bytes.NewReader(zip2))
	if err != nil || up.Result.Status != StatusUpgraded || up.Result.FromVersion != 1 || up.Result.Uploaded != 1 {
		t.Fatalf("stage v2 = %+v err=%v", up, err)
	}
	res, err := f.Install(ctx, up.UploadID, false)
	if err != nil || res.Status != StatusUpgraded || len(res.Replaced) != 1 || res.Replaced[0] != "my-reactions.zip" {
		t.Fatalf("install v2 = %+v err=%v", res, err)
	}
	if got := folderFiles(t, dir); len(got) != 1 || got[0] != "reactions-v2.zip" {
		t.Fatalf("folder = %v", got)
	}
	if st.packs["reactions"].Version != 2 || len(st.byItem("reactions")) != 2 {
		t.Fatalf("pack = %+v", st.packs["reactions"])
	}

	old, err := f.Stage(ctx, "reactions-v1.zip", bytes.NewReader(zip1))
	if err != nil || old.Result.Status != StatusOlder {
		t.Fatalf("stage v1 = %+v err=%v", old, err)
	}
	if _, err := f.Install(ctx, old.UploadID, false); !errors.Is(err, ErrOlderVersion) {
		t.Fatalf("install v1 err = %v, want ErrOlderVersion", err)
	}
	if got := folderFiles(t, dir); len(got) != 1 || got[0] != "reactions-v2.zip" {
		t.Fatalf("folder after refused install = %v", got)
	}
}

// Broken uploads are refused with a clear error and leave nothing behind.
func TestFolderStageRejectsBadArchives(t *testing.T) {
	ctx := context.Background()
	f, st, _, dir := newTestFolder(t)
	pack, raw := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"})
	files := pack.Assets.(MapAssets)

	tampered := MapAssets{"gifs/hug.mp4": fakeMP4("tampered")}
	for _, tc := range []struct {
		name    string
		archive []byte
		want    string
	}{
		{"not a zip", []byte("this is not a zip file"), "x.zip is not a valid .zip archive"},
		{"empty", nil, "empty"},
		{"no pack.json", zipWithout(t, files), "pack.json"},
		{"bad manifest", zipBytes(t, []byte(`{"format":1}`), files), "pack_id"},
		{"digest mismatch", zipBytes(t, raw, tampered), "sha256"},
		{"missing gif", zipBytes(t, raw, MapAssets{}), "gifs/hug.mp4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.Stage(ctx, "x.zip", bytes.NewReader(tc.archive))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
			if uploadsLeft(t, dir) != 0 {
				t.Fatal("a refused upload must be deleted")
			}
		})
	}

	f.maxArchive = 64
	_, err := f.Stage(ctx, "big.zip", bytes.NewReader(zipBytes(t, raw, files)))
	if !errors.Is(err, ErrArchiveTooLarge) || !strings.Contains(err.Error(), "512 MB") {
		t.Fatalf("err = %v, want ErrArchiveTooLarge", err)
	}
	if uploadsLeft(t, dir) != 0 || len(st.entries) != 0 {
		t.Fatal("an oversized upload must leave nothing behind")
	}
}

// A pack carrying a GIF over the 50 MB limit is refused at upload.
func TestFolderStageRejectsOversizedGif(t *testing.T) {
	ctx := context.Background()
	f, _, _, dir := newTestFolder(t)
	_, raw := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"})
	big := MapAssets{"gifs/hug.mp4": make([]byte, MaxFileSize+1)}
	_, err := f.Stage(ctx, "big.zip", bytes.NewReader(zipBytes(t, raw, big)))
	if !errors.Is(err, ErrFileTooLarge) || !strings.Contains(err.Error(), "50 MB") {
		t.Fatalf("err = %v, want ErrFileTooLarge", err)
	}
	if uploadsLeft(t, dir) != 0 {
		t.Fatal("a refused upload must be deleted")
	}
}

// An upload not confirmed within UploadTTL is gone.
func TestFolderUploadExpires(t *testing.T) {
	ctx := context.Background()
	f, _, _, dir := newTestFolder(t)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	f.now = func() time.Time { return now }
	pack, raw := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"})
	archive := zipBytes(t, raw, pack.Assets.(MapAssets))
	up, err := f.Stage(ctx, "r.zip", bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(UploadTTL + time.Minute)
	if _, err := f.Install(ctx, up.UploadID, false); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("expired install err = %v", err)
	}
	// The next upload sweeps the expired file.
	if _, err := f.Stage(ctx, "r.zip", bytes.NewReader(archive)); err != nil {
		t.Fatal(err)
	}
	if n := uploadsLeft(t, dir); n != 1 {
		t.Fatalf("uploads left = %d, want 1", n)
	}
	// A restart forgets uploads and deletes their files.
	NewFolder(f.importer, dir)
	if n := uploadsLeft(t, dir); n != 0 {
		t.Fatalf("uploads after restart = %d", n)
	}
}

// Remove takes the pack's GIFs out of the catalog, deletes its archives and
// its version record, and leaves other GIFs alone.
func TestFolderRemovePack(t *testing.T) {
	ctx := context.Background()
	f, st, _, dir := newTestFolder(t)
	pack, raw := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"}, gifSpec{"rage", "Rage", "Anger", "b"})
	if err := os.WriteFile(filepath.Join(dir, "reactions-v1.zip"), zipBytes(t, raw, pack.Assets.(MapAssets)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ImportGifPacks(ctx, false); err != nil {
		t.Fatal(err)
	}
	st.entries[7] = domain.GifCatalogEntry{ID: 7, Title: "Own upload", DocumentID: 7, Enabled: true}

	if _, err := f.Remove(ctx, "nope", true); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("unknown pack err = %v", err)
	}
	dry, err := f.Remove(ctx, "reactions", true)
	if err != nil || dry.Removed != 2 || len(dry.Files) != 1 || len(st.entries) != 3 {
		t.Fatalf("dry run = %+v err=%v", dry, err)
	}
	res, err := f.Remove(ctx, "reactions", false)
	if err != nil || res.Removed != 2 {
		t.Fatalf("remove = %+v err=%v", res, err)
	}
	if _, ok := st.entries[7]; !ok || len(st.entries) != 1 || len(st.packs) != 0 || len(folderFiles(t, dir)) != 0 {
		t.Fatalf("after remove entries=%v packs=%v folder=%v", st.entries, st.packs, folderFiles(t, dir))
	}
	// Nothing comes back on the next start.
	if results, _ := f.ImportGifPacks(ctx, false); len(results) != 0 {
		t.Fatalf("rescan after remove = %+v", results)
	}
}

// A pack that is an unpacked sub-folder of the packs folder is not removed:
// the server does not delete folders, and the start-up import would bring
// the pack straight back.
func TestFolderRemoveRefusesFolderPack(t *testing.T) {
	ctx := context.Background()
	f, st, _, dir := newTestFolder(t)
	pack, raw := buildPack(t, 1, gifSpec{"hug", "Hug", "Love", "a"})
	sub := filepath.Join(dir, "reactions")
	if err := os.MkdirAll(filepath.Join(sub, "gifs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ManifestFile), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "gifs", "hug.mp4"), pack.Assets.(MapAssets)["gifs/hug.mp4"], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ImportGifPacks(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Remove(ctx, "reactions", false); err == nil || !strings.Contains(err.Error(), "folder") {
		t.Fatalf("err = %v, want a refusal naming the folder", err)
	}
	if len(st.entries) != 1 || len(st.packs) != 1 {
		t.Fatal("a refused remove must change nothing")
	}
}
