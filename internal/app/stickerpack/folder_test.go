package stickerpack

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func stage(t *testing.T, f *Folder, name string, data []byte) Upload {
	t.Helper()
	up, err := f.Stage(context.Background(), name, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("stage %s: %v", name, err)
	}
	return up
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestFolderUploadInstallUpgradeRemove(t *testing.T) {
	ctx := context.Background()
	im, store, _ := newTestImporter()
	dir := t.TempDir()
	f := NewFolder(im, dir)

	// Upload: checked and dry-run, nothing imported yet.
	up := stage(t, f, "animals.zip", zipBytes(t, animalsPack(1, "Animals").build(t)))
	if up.Result.Status != StatusImported || !up.Result.DryRun || up.Result.SetsCreated != 1 || up.Sets != nil {
		t.Fatalf("staged = %+v", up)
	}
	if len(store.sets) != 0 {
		t.Fatal("staging imported something")
	}
	full, err := f.GetUpload(ctx, up.UploadID)
	if err != nil || len(full.Sets) != 1 || len(full.Sets[0].Items) != 2 || full.Sets[0].ID != "1279555253068482821" {
		t.Fatalf("GetUpload = %+v, %v", full, err)
	}
	if it := full.Sets[0].Items[0]; it.DocumentID != "101" || !it.HasThumb || it.Mime != MimeWebM {
		t.Fatalf("item = %+v", it)
	}
	data, mime, ok, err := f.UploadFile(ctx, up.UploadID, 101, false)
	if err != nil || !ok || mime != MimeWebM || !bytes.Equal(data, webmBytes("cat")) {
		t.Fatalf("UploadFile = %q %v %v", mime, ok, err)
	}
	data, mime, ok, err = f.UploadFile(ctx, up.UploadID, 101, true)
	if err != nil || !ok || mime != MimeWebP || !bytes.Equal(data, webpBytes("cat")) {
		t.Fatalf("UploadFile thumb = %q %v %v", mime, ok, err)
	}
	if _, _, ok, _ := f.UploadFile(ctx, up.UploadID, 999, false); ok {
		t.Fatal("unknown document served")
	}

	// Install dry run changes nothing; confirm imports.
	if res, err := f.Install(ctx, up.UploadID, true); err != nil || res.Status != StatusImported || len(store.sets) != 0 {
		t.Fatalf("install dry run = %+v, %v", res, err)
	}
	res, err := f.Install(ctx, up.UploadID, false)
	if err != nil || res.Status != StatusImported || res.File != "owpengram-animals-v1.zip" {
		t.Fatalf("install = %+v, %v", res, err)
	}
	if got := listDir(t, dir); len(got) != 1 || got[0] != "owpengram-animals-v1.zip" {
		t.Fatalf("folder = %v", got)
	}
	if _, err := f.Install(ctx, up.UploadID, false); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("second install err = %v", err)
	}

	// The same pack again: up to date.
	again := stage(t, f, "animals.zip", zipBytes(t, animalsPack(1, "Animals").build(t)))
	if again.Result.Status != StatusUpToDate {
		t.Fatalf("re-upload status = %s", again.Result.Status)
	}

	// Upgrade: v2 replaces the v1 archive and renames the set in place.
	v2 := stage(t, f, "animals-v2.zip", zipBytes(t, animalsPack(2, "Animals renamed").build(t)))
	if v2.Result.Status != StatusUpgraded || v2.Result.SetsUpdated != 1 {
		t.Fatalf("v2 staged = %+v", v2.Result)
	}
	res, err = f.Install(ctx, v2.UploadID, false)
	if err != nil || res.Status != StatusUpgraded || len(res.Replaced) != 1 || res.Replaced[0] != "owpengram-animals-v1.zip" {
		t.Fatalf("v2 install = %+v, %v", res, err)
	}
	if store.sets[1279555253068482821].Title != "Animals renamed" {
		t.Fatal("set not renamed")
	}
	if got := listDir(t, dir); len(got) != 1 || got[0] != "owpengram-animals-v2.zip" {
		t.Fatalf("folder = %v", got)
	}

	// Older version: staged as ignored, refused on install.
	old := stage(t, f, "animals.zip", zipBytes(t, animalsPack(1, "Animals").build(t)))
	if old.Result.Status != StatusOlder {
		t.Fatalf("old status = %s", old.Result.Status)
	}
	if _, err := f.Install(ctx, old.UploadID, false); !errors.Is(err, ErrOlderVersion) {
		t.Fatalf("old install err = %v", err)
	}

	// Remove: dry run lists, confirm soft-deletes the set and the archive.
	rm, err := f.Remove(ctx, "owpengram-animals", true)
	if err != nil || rm.Removed != 1 || len(rm.Files) != 1 || store.sets[1279555253068482821].Deleted {
		t.Fatalf("remove dry run = %+v, %v", rm, err)
	}
	if _, err := f.Remove(ctx, "owpengram-animals", false); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if !store.sets[1279555253068482821].Deleted || len(listDir(t, dir)) != 0 || len(store.packs) != 0 {
		t.Fatalf("after remove: set=%+v dir=%v packs=%v", store.sets[1279555253068482821], listDir(t, dir), store.packs)
	}
	if _, ok := store.docs[101]; !ok {
		t.Fatal("remove deleted a document")
	}
	if _, err := f.Remove(ctx, "owpengram-animals", true); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("remove again err = %v", err)
	}

	// Installing it again brings the same set id back.
	back := stage(t, f, "animals.zip", zipBytes(t, animalsPack(1, "Animals").build(t)))
	if _, err := f.Install(ctx, back.UploadID, false); err != nil {
		t.Fatal(err)
	}
	if set := store.sets[1279555253068482821]; set.Deleted || set.Title != "Animals" {
		t.Fatalf("reinstalled set = %+v", set)
	}
}

func TestFolderRejectsBadUploads(t *testing.T) {
	im, _, _ := newTestImporter()
	dir := t.TempDir()
	f := NewFolder(im, dir)
	ctx := context.Background()
	if _, err := f.Stage(ctx, "junk.zip", strings.NewReader("this is not a zip")); err == nil || !strings.Contains(err.Error(), "not a valid .zip") {
		t.Fatalf("bad zip err = %v", err)
	}
	if _, err := f.Stage(ctx, "empty.zip", strings.NewReader("")); err == nil {
		t.Fatal("empty upload accepted")
	}
	files := animalsPack(1, "Animals").build(t)
	files["BasicAnimals/101.webm"] = webmBytes("dog")
	if _, err := f.Stage(ctx, "tampered.zip", bytes.NewReader(zipBytes(t, files))); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("sha mismatch err = %v", err)
	}
	f.maxArchive = 100
	if _, err := f.Stage(ctx, "big.zip", bytes.NewReader(zipBytes(t, animalsPack(1, "Animals").build(t)))); !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("oversize err = %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(dir, uploadsDirName)); len(left) != 0 {
		t.Fatalf("rejected uploads left files: %v", left)
	}
}

// writeFolder unpacks files into dir (how the server ships its system pack).
func writeFolder(t *testing.T, dir string, files MapAssets) {
	t.Helper()
	for name, data := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestImportDirScansFolderAndZips(t *testing.T) {
	ctx := context.Background()
	im, store, _ := newTestImporter()
	dir := t.TempDir()
	// An unpacked folder pack, a newer zip of the same pack (it wins), a
	// broken zip, and a system pack -- which belongs to the server, not here.
	writeFolder(t, filepath.Join(dir, "owpengram-animals"), animalsPack(1, "Animals").build(t))
	writeZip(t, dir, "owpengram-animals-v2.zip", animalsPack(2, "Animals 2").build(t))
	writeFolder(t, filepath.Join(dir, "owpengram-system"), systemPack(1, "owpengram-system").build(t))
	if err := os.WriteFile(filepath.Join(dir, "broken.zip"), []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}

	results, err := im.ImportDir(ctx, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].PackID != "owpengram-system" || results[1].Version != 2 {
		t.Fatalf("results = %+v", results)
	}
	if results[0].Error != ErrSystemPackBuiltIn.Error() || results[1].Error != "" || results[1].Status != StatusImported {
		t.Fatalf("results = %+v", results)
	}
	if store.sets[1279555253068482821].Title != "Animals 2" {
		t.Fatalf("sets = %+v", store.sets)
	}
	if _, ok := store.sets[500]; ok {
		t.Fatal("a system pack in the packs folder was imported")
	}
	again, err := im.ImportDir(ctx, dir, false)
	if err != nil || again[1].Status != StatusUpToDate {
		t.Fatalf("second scan = %+v, %v", again, err)
	}
	// A missing folder is no packs, not an error.
	if res, err := im.ImportDir(ctx, filepath.Join(dir, "missing"), false); err != nil || len(res) != 0 {
		t.Fatalf("missing dir = %+v, %v", res, err)
	}
}

func TestImportSystemBuiltInFolder(t *testing.T) {
	ctx := context.Background()
	im, store, media := newTestImporter()
	dir := filepath.Join(t.TempDir(), "system-pack")
	writeFolder(t, dir, systemPack(1, "owpengram-system").build(t))

	res, err := im.ImportSystem(ctx, dir)
	if err != nil || res.Status != StatusImported || res.Source != BuiltInSource {
		t.Fatalf("first start = %+v, %v", res, err)
	}
	if store.sets[500].PackID != "owpengram-system" || len(store.reactions) != 1 || len(media.effects) != 1 {
		t.Fatalf("sets = %+v reactions = %+v effects = %+v", store.sets, store.reactions, media.effects)
	}
	if res, err := im.ImportSystem(ctx, dir); err != nil || res.Status != StatusUpToDate {
		t.Fatalf("second start = %+v, %v", res, err)
	}
	// A set that went missing comes back on the next start.
	delete(store.sets, 500)
	if res, err := im.ImportSystem(ctx, dir); err != nil || res.Status != StatusRepaired || store.sets[500].PackID != "owpengram-system" {
		t.Fatalf("repair = %+v, %v", res, err)
	}

	// Only a system pack belongs there.
	other := filepath.Join(t.TempDir(), "animals")
	writeFolder(t, other, animalsPack(1, "Animals").build(t))
	if _, err := im.ImportSystem(ctx, other); err == nil || !strings.Contains(err.Error(), "not system") {
		t.Fatalf("non-system pack err = %v", err)
	}
	if _, err := im.ImportSystem(ctx, filepath.Join(t.TempDir(), "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing err = %v", err)
	}

	// Nor can an admin upload one.
	f := NewFolder(im, t.TempDir())
	if _, err := f.Stage(ctx, "system.zip", bytes.NewReader(zipBytes(t, systemPack(2, "owpengram-system").build(t)))); !errors.Is(err, ErrSystemPackBuiltIn) {
		t.Fatalf("upload system pack err = %v", err)
	}
}
