package stickerpack

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

func TestImportNewPackCreatesSets(t *testing.T) {
	im, store, media := newTestImporter()
	ctx := context.Background()
	p := animalsPack(1, "Animals").pack(t)

	dry, err := im.Import(ctx, p, true)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if dry.Status != StatusImported || !dry.DryRun || dry.SetsCreated != 1 || dry.Uploaded != 2 {
		t.Fatalf("dry run result = %+v", dry)
	}
	if len(store.sets) != 0 || len(media.puts) != 0 || len(store.packs) != 0 {
		t.Fatalf("dry run wrote: sets=%d puts=%d packs=%d", len(store.sets), len(media.puts), len(store.packs))
	}

	res, err := im.Import(ctx, p, false)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.Status != StatusImported || res.SetsCreated != 1 || res.Uploaded != 2 || res.Items != 2 {
		t.Fatalf("result = %+v", res)
	}
	set := store.sets[1279555253068482821]
	if set.PackID != "owpengram-animals" || set.Title != "Animals" || set.ShortName != "BasicAnimals" ||
		set.AccessHash != 1279555253068482821+7 || set.SortOrder != PackSortBase+100 || set.FeaturedHidden || set.Kind != domain.StickerSetKindStickers {
		t.Fatalf("set = %+v", set)
	}
	if len(set.DocumentIDs) != 2 || set.DocumentIDs[0] != 101 || set.DocumentIDs[1] != 102 || set.Count != 2 || !set.Videos {
		t.Fatalf("set docs = %+v", set)
	}
	if set.Hash != p.Manifest.Sets[0].Hash {
		t.Fatalf("hash = %d want %d", set.Hash, p.Manifest.Sets[0].Hash)
	}
	if store.docs[101].AccessHash != 102 || store.docs[101].BlobSHA256 == "" {
		t.Fatalf("doc 101 = %+v", store.docs[101])
	}
	if _, ok := media.cached[set.ID]; !ok {
		t.Fatal("set not cached")
	}
	if store.packs["owpengram-animals"].Version != 1 {
		t.Fatalf("pack record = %+v", store.packs["owpengram-animals"])
	}
	// The cat item carries two emoji: the set's packs list both.
	found := 0
	for _, pk := range set.Packs {
		for _, id := range pk.DocumentIDs {
			if id == 101 {
				found++
			}
		}
	}
	if found != 2 {
		t.Fatalf("doc 101 in %d emoji packs, want 2: %+v", found, set.Packs)
	}

	again, err := im.Import(ctx, p, false)
	if err != nil || again.Status != StatusUpToDate {
		t.Fatalf("re-import = %+v, %v", again, err)
	}
	if media.uploads != 2 {
		t.Fatalf("re-import uploaded again: %d", media.uploads)
	}
}

func TestImportAdoptsSeedSetKeepingIDs(t *testing.T) {
	im, store, media := newTestImporter()
	ctx := context.Background()
	p := animalsPack(1, "Animals").pack(t)
	// The old seed made the set and its documents with the same pinned ids
	// and the same bytes; a user archived it.
	store.sets[1279555253068482821] = domain.StickerSet{
		ID: 1279555253068482821, AccessHash: 1279555253068482821 + 7, ShortName: "BasicAnimals", Title: "Old title",
		Kind: domain.StickerSetKindStickers, DocumentIDs: []int64{101, 102}, Count: 2, Archived: true, SortOrder: -1000,
	}
	cat, dog := webmBytes("cat"), webmBytes("dog")
	store.docs[101] = domain.StickerPackDocumentState{AccessHash: 102, BlobSHA256: hexSum(cat), BlobSize: int64(len(cat))}
	store.docs[102] = domain.StickerPackDocumentState{AccessHash: 103, BlobSHA256: hexSum(dog), BlobSize: int64(len(dog))}

	res, err := im.Import(ctx, p, false)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.SetsAdopted != 1 || res.SetsCreated != 0 || res.Uploaded != 0 || res.Reused != 2 {
		t.Fatalf("result = %+v", res)
	}
	set := store.sets[1279555253068482821]
	if set.PackID != "owpengram-animals" || set.Title != "Animals" || !set.Archived || set.SortOrder != PackSortBase+100 {
		t.Fatalf("adopted set = %+v", set)
	}
	if media.uploads != 0 || len(media.puts) != 2 {
		t.Fatalf("uploads=%d puts=%d; metadata must be rewritten, bytes reused", media.uploads, len(media.puts))
	}
}

func TestImportUpgradeChangesTitleAndRemovesItem(t *testing.T) {
	im, store, media := newTestImporter()
	ctx := context.Background()
	if _, err := im.Import(ctx, animalsPack(1, "Animals").pack(t), false); err != nil {
		t.Fatal(err)
	}
	oldHash := store.sets[1279555253068482821].Hash
	v2 := animalsPack(2, "Animals 2")
	v2.sets[0].items = v2.sets[0].items[:1]
	res, err := im.Import(ctx, v2.pack(t), false)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if res.Status != StatusUpgraded || res.FromVersion != 1 || res.SetsUpdated != 1 || res.ItemsRemoved != 1 || res.Uploaded != 0 {
		t.Fatalf("result = %+v", res)
	}
	set := store.sets[1279555253068482821]
	if set.Title != "Animals 2" || set.Count != 1 || set.Hash == oldHash {
		t.Fatalf("upgraded set = %+v", set)
	}
	// The removed item's document stays.
	if _, ok := store.docs[102]; !ok {
		t.Fatal("document of the removed item was deleted")
	}
	if media.uploads != 2 {
		t.Fatalf("uploads = %d", media.uploads)
	}

	older, err := im.Import(ctx, animalsPack(1, "Animals").pack(t), false)
	if err != nil || older.Status != StatusOlder {
		t.Fatalf("older = %+v, %v", older, err)
	}
	if store.sets[1279555253068482821].Title != "Animals 2" {
		t.Fatal("older version changed the set")
	}
}

func TestImportUpgradeRemovesDroppedSet(t *testing.T) {
	im, store, _ := newTestImporter()
	ctx := context.Background()
	v1 := animalsPack(1, "Animals")
	v1.sets = append(v1.sets, testSet{id: 42, short: "MoreAnimals", title: "More", items: []testItem{{docID: 201, tag: "fox"}}})
	if _, err := im.Import(ctx, v1.pack(t), false); err != nil {
		t.Fatal(err)
	}
	res, err := im.Import(ctx, animalsPack(2, "Animals").pack(t), false)
	if err != nil || res.SetsRemoved != 1 {
		t.Fatalf("upgrade = %+v, %v", res, err)
	}
	if !store.sets[42].Deleted || store.sets[1279555253068482821].Deleted {
		t.Fatalf("sets = %+v", store.sets)
	}
	if _, ok := store.docs[201]; !ok {
		t.Fatal("document of the removed set was deleted")
	}
}

func TestImportSameVersionChangedContentRefused(t *testing.T) {
	im, _, _ := newTestImporter()
	ctx := context.Background()
	if _, err := im.Import(ctx, animalsPack(1, "Animals").pack(t), false); err != nil {
		t.Fatal(err)
	}
	if _, err := im.Import(ctx, animalsPack(1, "Renamed").pack(t), false); !errors.Is(err, ErrVersionContentChanged) {
		t.Fatalf("err = %v, want ErrVersionContentChanged", err)
	}
}

func TestImportRepairsMissingBlob(t *testing.T) {
	im, store, media := newTestImporter()
	ctx := context.Background()
	p := animalsPack(1, "Animals").pack(t)
	if _, err := im.Import(ctx, p, false); err != nil {
		t.Fatal(err)
	}
	st := store.docs[102]
	st.BlobSHA256, st.BlobSize = "", 0
	store.docs[102] = st
	res, err := im.Import(ctx, p, false)
	if err != nil || res.Status != StatusRepaired || res.Uploaded != 1 {
		t.Fatalf("repair = %+v, %v", res, err)
	}
	if media.uploads != 3 {
		t.Fatalf("uploads = %d", media.uploads)
	}
}

func TestImportConflicts(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(*memStore){
		"user set id": func(s *memStore) {
			s.sets[1279555253068482821] = domain.StickerSet{ID: 1279555253068482821, AccessHash: 1279555253068482821 + 7, CreatorUserID: 5, ShortName: "x"}
		},
		"other pack": func(s *memStore) {
			s.sets[1279555253068482821] = domain.StickerSet{ID: 1279555253068482821, AccessHash: 1279555253068482821 + 7, PackID: "someone-else", ShortName: "x"}
		},
		"set access hash": func(s *memStore) {
			s.sets[1279555253068482821] = domain.StickerSet{ID: 1279555253068482821, AccessHash: 9, ShortName: "BasicAnimals"}
		},
		"document content": func(s *memStore) {
			s.docs[101] = domain.StickerPackDocumentState{AccessHash: 102, BlobSHA256: hexSum([]byte("other")), BlobSize: 5}
		},
		"document access hash": func(s *memStore) {
			s.docs[101] = domain.StickerPackDocumentState{AccessHash: 77}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			im, store, media := newTestImporter()
			setup(store)
			before := len(store.sets)
			if _, err := im.Import(ctx, animalsPack(1, "Animals").pack(t), false); !errors.Is(err, ErrConflict) {
				t.Fatalf("err = %v, want ErrConflict", err)
			}
			if len(store.sets) != before || len(media.puts) != 0 || len(store.packs) != 0 {
				t.Fatal("a refused pack wrote something")
			}
		})
	}
}

func TestImportSkipsTakenShortName(t *testing.T) {
	im, store, _ := newTestImporter()
	store.sets[9] = domain.StickerSet{ID: 9, ShortName: "basicanimals", CreatorUserID: 3, Title: "A user's set"}
	res, err := im.Import(context.Background(), animalsPack(1, "Animals").pack(t), false)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].ShortName != "BasicAnimals" || res.SetsCreated != 0 {
		t.Fatalf("result = %+v", res)
	}
	if _, ok := store.sets[1279555253068482821]; ok {
		t.Fatal("skipped set was written")
	}
	if store.sets[9].Title != "A user's set" {
		t.Fatal("the user's set changed")
	}
}

func TestImportNotFeaturedIsHidden(t *testing.T) {
	im, store, _ := newTestImporter()
	p := animalsPack(1, "Animals")
	p.sets[0].featured = false
	if _, err := im.Import(context.Background(), p.pack(t), false); err != nil {
		t.Fatal(err)
	}
	set := store.sets[1279555253068482821]
	if !set.FeaturedHidden || set.SortOrder != PackSortBase+defaultFeaturedOrd {
		t.Fatalf("set = %+v", set)
	}
}

func systemPack(version int, id string) testPack {
	return testPack{
		id: id, kind: KindSystem, version: version,
		sets: []testSet{{id: 500, short: "AnimatedEmojies", title: "Animated emojies", systemKey: "animated_emoji",
			items: []testItem{{docID: 501, tag: "smile", emoji: []string{"😀"}}}}},
		loose: []testItem{{docID: 601, tag: "react"}, {docID: 602, tag: "effect"}},
		reactions: []map[string]any{{"reaction": "👍", "title": "Thumbs up", "static_icon": 601, "appear_animation": 601,
			"select_animation": 601, "activate_animation": 601, "effect_animation": 601}},
		effects: []map[string]any{{"id": 7001, "emoticon": "🔥", "static_icon": 601, "effect_sticker": 602}},
	}
}

func TestImportSystemPackReactionsEffectsAndRemovalRefused(t *testing.T) {
	im, store, media := newTestImporter()
	ctx := context.Background()
	p := systemPack(1, "owpengram-system").pack(t)
	res, err := im.Import(ctx, p, false)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.Reactions != 1 || res.Effects != 1 || res.Uploaded != 3 {
		t.Fatalf("result = %+v", res)
	}
	set := store.sets[500]
	if set.Kind != domain.StickerSetKindSystem || set.SystemKey != "animated_emoji" || set.PackID != "owpengram-system" {
		t.Fatalf("system set = %+v", set)
	}
	if len(store.reactions) != 1 || store.reactions[0].Reaction != "👍" {
		t.Fatalf("reactions = %+v", store.reactions)
	}
	if len(media.effects) != 1 || media.effects[0].ID != 7001 {
		t.Fatalf("effects = %+v", media.effects)
	}
	media.effects = nil
	ok, err := im.LoadSystemEffects(ctx)
	if err != nil || !ok || len(media.effects) != 1 {
		t.Fatalf("LoadSystemEffects = %v, %v, %+v", ok, err, media.effects)
	}

	if _, err := im.Import(ctx, systemPack(1, "another-system").pack(t), false); !errors.Is(err, ErrSecondSystemPack) {
		t.Fatalf("second system pack err = %v", err)
	}

	f := NewFolder(im, t.TempDir())
	if _, err := f.Remove(ctx, "owpengram-system", true); !errors.Is(err, ErrSystemPackRemoval) {
		t.Fatalf("remove system pack err = %v", err)
	}
}

func TestLoadSystemEffectsWithoutSystemPack(t *testing.T) {
	im, _, media := newTestImporter()
	ok, err := im.LoadSystemEffects(context.Background())
	if err != nil || ok || media.effects != nil {
		t.Fatalf("LoadSystemEffects = %v, %v, %+v", ok, err, media.effects)
	}
}

func TestVerifyRejectsBadFiles(t *testing.T) {
	ctx := context.Background()
	t.Run("sha mismatch", func(t *testing.T) {
		p := animalsPack(1, "Animals").pack(t)
		files := p.Assets.(MapAssets)
		files["BasicAnimals/101.webm"] = webmBytes("dog") // same size, other bytes
		if err := Verify(ctx, p); err == nil || !strings.Contains(err.Error(), "sha256") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("wrong content type", func(t *testing.T) {
		tp := animalsPack(1, "Animals")
		p := tp.pack(t)
		files := p.Assets.(MapAssets)
		bad := append([]byte("GIF89a"), webmBytes("cat")[6:]...)
		files["BasicAnimals/101.webm"] = bad
		p.Manifest.Sets[0].Items[0].SHA256 = hexSum(bad)
		if err := Verify(ctx, p); err == nil || !strings.Contains(err.Error(), "is not video/webm") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("oversize", func(t *testing.T) {
		tp := animalsPack(1, "Animals")
		files := tp.build(t)
		big := append(webmBytes("cat"), make([]byte, 300<<10)...)
		files["BasicAnimals/101.webm"] = big
		raw := strings.Replace(string(files[ManifestFile]), hexSum(webmBytes("cat")), hexSum(big), 1)
		raw = strings.Replace(raw, fmt.Sprintf(`"size":%d`, len(webmBytes("cat"))), fmt.Sprintf(`"size":%d`, len(big)), 1)
		if _, err := ParseManifest([]byte(raw)); !errors.Is(err, ErrFileTooLarge) {
			t.Fatalf("err = %v, want ErrFileTooLarge", err)
		}
	})
	t.Run("oversize thumb", func(t *testing.T) {
		p := animalsPack(1, "Animals").pack(t)
		p.Assets.(MapAssets)["BasicAnimals/101.thumb.webp"] = append(webpBytes("cat"), make([]byte, MaxThumbBytes)...)
		if err := Verify(ctx, p); !errors.Is(err, ErrFileTooLarge) {
			t.Fatalf("err = %v, want ErrFileTooLarge", err)
		}
	})
	t.Run("unlisted file", func(t *testing.T) {
		p := animalsPack(1, "Animals").pack(t)
		p.Assets.(MapAssets)["BasicAnimals/extra.exe"] = []byte("MZ")
		if err := Verify(ctx, p); err == nil {
			t.Fatal("unlisted file accepted")
		}
	})
	t.Run("license text allowed", func(t *testing.T) {
		p := animalsPack(1, "Animals").pack(t)
		p.Assets.(MapAssets)["LICENSE.txt"] = []byte("MIT")
		if err := Verify(ctx, p); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
}
