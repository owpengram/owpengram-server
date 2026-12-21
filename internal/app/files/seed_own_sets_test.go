package files

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"telesrv/internal/domain"
)

const (
	testOwnEmojiSetID     int64 = 1473048761979366659
	testOwnStickersSetID  int64 = 3616390651919801038
	testOwnEmojiDocID     int64 = 1300000000000000001
	testOwnStickerDocID   int64 = 1300000000000000002
	testOwnTelegramSetID  int64 = 9000000000000000001
	testOwnTelegramDocID  int64 = 9000000000000000002
	testOwnTelegramSetID2 int64 = 9000000000000000003
	testOwnTelegramDocID2 int64 = 9000000000000000004
)

// writeVideoSetSeed writes a one-document WebM set in the layout
// media/own-stickers emits (set_info.json + stickers/<id>.webm + a raster thumb).
func writeVideoSetSeed(t *testing.T, root, catalog, shortName string, setID, docID int64, emojis bool) {
	t.Helper()
	writeVideoSetSeedWithHash(t, root, catalog, shortName, setID, docID, emojis, 11)
}

func writeVideoSetSeedWithHash(t *testing.T, root, catalog, shortName string, setID, docID int64, emojis bool, setHash int) {
	t.Helper()
	setDir := filepath.Join(root, catalog, fmt.Sprintf("%s_%d", shortName, setID))
	stickersDir := filepath.Join(setDir, "stickers")
	if err := os.MkdirAll(stickersDir, 0o755); err != nil {
		t.Fatal(err)
	}
	px := 512
	setAttr := fmt.Sprintf(`{"_":"DocumentAttributeSticker","alt":"👋","stickerset":{"id":%d,"access_hash":7}}`, setID)
	if emojis {
		px = 100
		setAttr = fmt.Sprintf(`{"_":"DocumentAttributeCustomEmoji","alt":"👋","free":true,"text_color":false,"stickerset":{"id":%d,"access_hash":7}}`, setID)
	}
	raw := fmt.Sprintf(`{"api_call":"messages.getStickerSet","input_set_type":"*tg.InputStickerSetShortName","result":{"_":"StickerSet",
"set":{"id":%d,"access_hash":7,"title":"T %s","short_name":%q,"count":1,"hash":%d,"official":true,"masks":false,"emojis":%t,"videos":true,"thumb_document_id":%d},
"packs":[{"emoticon":"👋","documents":[%d]}],
"documents":[{"id":%d,"access_hash":8,"file_reference":"","date":"2026-12-20T00:00:00Z","mime_type":"video/webm","size":4,"dc_id":1,
"attributes":[{"_":"DocumentAttributeVideo","w":%d,"h":%d,"duration":2.875,"nosound":true},{"_":"DocumentAttributeFilename","file_name":"sticker.webm"},%s]}]}}`,
		setID, shortName, shortName, setHash, emojis, docID, docID, docID, px, px, setAttr)
	if err := os.WriteFile(filepath.Join(setDir, "set_info.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stickersDir, fmt.Sprintf("%d.webm", docID)), []byte("\x1aE\xdf\xa3"), 0o644); err != nil {
		t.Fatal(err)
	}
	var thumb bytes.Buffer
	if err := png.Encode(&thumb, image.NewRGBA(image.Rect(0, 0, 128, 128))); err != nil {
		t.Fatal(err)
	}
	thumbName := fmt.Sprintf("%d_thumb1_PhotoSize_typem_128x128.jpg", docID)
	if err := os.WriteFile(filepath.Join(stickersDir, thumbName), thumb.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeTGSStickerSetSeed writes a one-document exported Telegram (.tgs) sticker set.
func writeTGSStickerSetSeed(t *testing.T, root, shortName string, setID, docID int64) {
	t.Helper()
	setDir := filepath.Join(root, "telegram_stickers_export", fmt.Sprintf("%s_%d", shortName, setID))
	stickersDir := filepath.Join(setDir, "stickers")
	if err := os.MkdirAll(stickersDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprintf(`{"result":{"set":{"id":%d,"access_hash":1,"title":"T","short_name":%q,"count":1,"hash":3},
"packs":[{"emoticon":"🙂","documents":[%d]}],
"documents":[{"id":%d,"access_hash":2,"file_reference":"","date":"2026-06-29T00:00:00Z","mime_type":"application/x-tgsticker","size":4,"dc_id":4,
"attributes":[{"_":"DocumentAttributeImageSize","w":512,"h":512},{"_":"DocumentAttributeSticker","alt":"🙂","stickerset":{"id":%d,"access_hash":1}},{"_":"DocumentAttributeFilename","file_name":"AnimatedSticker.tgs"}]}]}}`,
		setID, shortName, docID, docID, setID)
	if err := os.WriteFile(filepath.Join(setDir, "set_info.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stickersDir, fmt.Sprintf("sticker_%d.tgs", docID)), []byte("tgs!"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newOwnSetsTestService(t *testing.T) (*Service, *fakeMediaStore) {
	t.Helper()
	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("local fs: %v", err)
	}
	return NewService(media, blobs, 2), media
}

func attrOfKind(attrs []domain.DocumentAttribute, kind domain.DocumentAttributeKind) (domain.DocumentAttribute, bool) {
	for _, a := range attrs {
		if a.Kind == kind {
			return a, true
		}
	}
	return domain.DocumentAttribute{}, false
}

func TestSeedOwnVideoSetsImportAsWebMVideoSets(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeVideoSetSeed(t, root, "owpengram_emoji_export", "BasicEmoji", testOwnEmojiSetID, testOwnEmojiDocID, true)
	writeVideoSetSeed(t, root, "owpengram_stickers_export", "BasicStickers", testOwnStickersSetID, testOwnStickerDocID, false)
	writeStatusPackWithoutThumbSeed(t, root, 5247133031235329609, 17)
	writeTGSStickerSetSeed(t, root, "SomeTelegramPack", testOwnTelegramSetID, testOwnTelegramDocID)

	svc, media := newOwnSetsTestService(t)
	if _, err := svc.SeedMedia(ctx, root, 0); err != nil {
		t.Fatalf("seed media: %v", err)
	}

	cases := []struct {
		short   string
		setID   int64
		docID   int64
		kind    domain.StickerSetKind
		px      int
		attr    domain.DocumentAttributeKind
		emojis  bool
		lowerTo string // a set of the same kind the own set must sort before
	}{
		{"BasicEmoji", testOwnEmojiSetID, testOwnEmojiDocID, domain.StickerSetKindEmoji, 100, domain.DocAttrCustomEmoji, true, "StatusPack"},
		{"BasicStickers", testOwnStickersSetID, testOwnStickerDocID, domain.StickerSetKindStickers, 512, domain.DocAttrSticker, false, "SomeTelegramPack"},
	}
	for _, tc := range cases {
		set, ok, err := media.GetStickerSetByShortName(ctx, tc.short)
		if err != nil || !ok {
			t.Fatalf("%s ok=%v err=%v", tc.short, ok, err)
		}
		if set.ID != tc.setID || set.Kind != tc.kind || set.Emojis != tc.emojis {
			t.Fatalf("%s = id %d kind %q emojis %v, want id %d kind %q emojis %v", tc.short, set.ID, set.Kind, set.Emojis, tc.setID, tc.kind, tc.emojis)
		}
		if !set.Videos || set.Animated {
			t.Fatalf("%s videos=%v animated=%v, want a video (WebM) set, not Lottie", tc.short, set.Videos, set.Animated)
		}
		if set.Installed || set.CreatorUserID != 0 || set.CreatorBotID != 0 || set.SystemKey != "" {
			t.Fatalf("%s installed=%v creator=%d bot=%d system=%q, want a server set installed for nobody", tc.short, set.Installed, set.CreatorUserID, set.CreatorBotID, set.SystemKey)
		}
		if !reflect.DeepEqual(set.DocumentIDs, []int64{tc.docID}) || set.ThumbDocumentID != tc.docID {
			t.Fatalf("%s docs=%v thumb_doc=%d, want [%d]", tc.short, set.DocumentIDs, set.ThumbDocumentID, tc.docID)
		}
		other, ok, _ := media.GetStickerSetByShortName(ctx, tc.lowerTo)
		if !ok || set.SortOrder >= other.SortOrder {
			t.Fatalf("%s sort order %d, want below %s (%d, found=%v)", tc.short, set.SortOrder, tc.lowerTo, other.SortOrder, ok)
		}

		doc, ok, err := media.GetDocument(ctx, tc.docID)
		if err != nil || !ok {
			t.Fatalf("%s document ok=%v err=%v", tc.short, ok, err)
		}
		if doc.MimeType != "video/webm" {
			t.Fatalf("%s mime = %q, want video/webm", tc.short, doc.MimeType)
		}
		if _, ok := attrOfKind(doc.Attributes, domain.DocAttrImageSize); ok {
			t.Fatalf("%s attributes = %+v, want no ImageSize on a video sticker", tc.short, doc.Attributes)
		}
		video, ok := attrOfKind(doc.Attributes, domain.DocAttrVideo)
		if !ok || video.W != tc.px || video.H != tc.px || video.Duration != 2.875 || !video.NoSound {
			t.Fatalf("%s video attribute = %+v (found=%v), want %dx%d 2.875s nosound", tc.short, video, ok, tc.px, tc.px)
		}
		if name, ok := attrOfKind(doc.Attributes, domain.DocAttrFilename); !ok || name.FileName != "sticker.webm" {
			t.Fatalf("%s file name = %+v, want sticker.webm", tc.short, name)
		}
		last := doc.Attributes[len(doc.Attributes)-1]
		if last.Kind != tc.attr || last.Alt != "👋" || last.StickerSetID != tc.setID || last.StickerSetAccessHash != 7 {
			t.Fatalf("%s last attribute = %+v, want the set's %q attribute", tc.short, last, tc.attr)
		}
		if tc.emojis && (!last.Free || last.TextColor) {
			t.Fatalf("%s custom emoji free=%v text_color=%v, want free (no Premium) and not text-coloured", tc.short, last.Free, last.TextColor)
		}
		blob, ok, err := media.GetFileBlob(ctx, blobKeyDoc(doc.ID))
		if err != nil || !ok || blob.MimeType != "video/webm" {
			t.Fatalf("%s main blob = %+v ok=%v err=%v, want video/webm", tc.short, blob, ok, err)
		}
		if thumb, ok := findCachedThumb(doc.Thumbs); !ok || thumb.Type != "m" || thumb.W != 128 {
			t.Fatalf("%s thumbs = %+v, want the bundled 128px preview", tc.short, doc.Thumbs)
		}
	}

	// Exported Telegram sets stay Lottie.
	tgSet, ok, _ := media.GetStickerSetByShortName(ctx, "SomeTelegramPack")
	if !ok || !tgSet.Animated || tgSet.Videos {
		t.Fatalf("telegram set animated=%v videos=%v found=%v, want a .tgs set", tgSet.Animated, tgSet.Videos, ok)
	}
}

func TestSeedOwnStickerSetsIgnoreMaxRegular(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeVideoSetSeed(t, root, "owpengram_stickers_export", "BasicStickers", testOwnStickersSetID, testOwnStickerDocID, false)
	writeTGSStickerSetSeed(t, root, "TelegramPackA", testOwnTelegramSetID, testOwnTelegramDocID)
	writeTGSStickerSetSeed(t, root, "TelegramPackB", testOwnTelegramSetID2, testOwnTelegramDocID2)

	svc, media := newOwnSetsTestService(t)
	if _, err := svc.SeedMedia(ctx, root, 1); err != nil {
		t.Fatalf("seed media: %v", err)
	}
	if _, ok, _ := media.GetStickerSetByShortName(ctx, "BasicStickers"); !ok {
		t.Fatal("own set missing: maxRegular must not limit the server's own sets")
	}
	_, okA, _ := media.GetStickerSetByShortName(ctx, "TelegramPackA")
	_, okB, _ := media.GetStickerSetByShortName(ctx, "TelegramPackB")
	if okA == okB {
		t.Fatalf("telegram packs imported A=%v B=%v, want exactly one with maxRegular=1", okA, okB)
	}
}

func TestSeedSkipsSetWhoseShortNameIsTaken(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeVideoSetSeed(t, root, "owpengram_stickers_export", "BasicStickers", testOwnStickersSetID, testOwnStickerDocID, false)
	writeVideoSetSeed(t, root, "owpengram_emoji_export", "BasicEmoji", testOwnEmojiSetID, testOwnEmojiDocID, true)

	svc, media := newOwnSetsTestService(t)
	userSet := domain.StickerSet{ID: 42, AccessHash: 1, ShortName: "basicstickers", Title: "mine", Kind: domain.StickerSetKindStickers, CreatorUserID: 1000}
	if err := media.PutStickerSet(ctx, userSet); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SeedMedia(ctx, root, 0); err != nil {
		t.Fatalf("seed media must not fail on a taken short name: %v", err)
	}
	got, ok, _ := media.GetStickerSetByShortName(ctx, "BasicStickers")
	if !ok || got.ID != userSet.ID || got.CreatorUserID != 1000 {
		t.Fatalf("short name owner = %+v, want the user's set untouched", got)
	}
	if _, ok, _ := media.GetStickerSetByID(ctx, testOwnStickersSetID); ok {
		t.Fatal("seed set with a taken short name was stored")
	}
	if _, ok, _ := media.GetStickerSetByShortName(ctx, "BasicEmoji"); !ok {
		t.Fatal("the other own set must still be seeded")
	}
}

func TestSeedStickerCatalogDirsOrder(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{
		"telegram_default_stickers_export", "telegram_effects_export", "telegram_reactions_export",
		"telegram_stickers_export", "telegram_emoji_export", "owpengram_stickers_export", "owpengram_emoji_export",
	} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "x_emoji_export"), nil, 0o644); err != nil { // a file, not a catalog
		t.Fatal(err)
	}
	var got []string
	for _, c := range seedStickerCatalogDirs(root) {
		got = append(got, c.name)
	}
	want := []string{"owpengram_emoji_export", "owpengram_stickers_export", "telegram_emoji_export", "telegram_stickers_export"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalogs = %v, want %v", got, want)
	}
}

// TestSeedLeavesPackOwnedSetsAlone: once a sticker pack owns a set (it
// adopted the seed's set id), the old seed never writes it again -- not on
// a normal start, not on a forced repair -- so a pack upgrade is not undone
// by the seed folder that still sits on disk.
func TestSeedLeavesPackOwnedSetsAlone(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeVideoSetSeedWithHash(t, root, "owpengram_stickers_export", "BasicAnimals", testOwnStickersSetID, testOwnStickerDocID, false, 11)
	svc, media := newOwnSetsTestService(t)
	if _, err := svc.SeedMedia(ctx, root, 0); err != nil {
		t.Fatalf("seed: %v", err)
	}
	set, ok, err := media.GetStickerSetByID(ctx, testOwnStickersSetID)
	if err != nil || !ok {
		t.Fatalf("seeded set ok=%v err=%v", ok, err)
	}
	set.PackID, set.Title, set.Hash = "owpengram-animals", "Animals (pack)", 99
	if err := media.PutStickerSet(ctx, set); err != nil {
		t.Fatal(err)
	}
	// The seed folder changes too (new hash): still left alone.
	if err := os.RemoveAll(filepath.Join(root, "owpengram_stickers_export")); err != nil {
		t.Fatal(err)
	}
	writeVideoSetSeedWithHash(t, root, "owpengram_stickers_export", "BasicAnimals", testOwnStickersSetID, testOwnStickerDocID, false, 12)
	for _, force := range []bool{false, true} {
		var stats SeedStats
		dirs, _ := filepath.Glob(filepath.Join(root, "owpengram_stickers_export", "BasicAnimals_*"))
		if len(dirs) != 1 {
			t.Fatalf("set dirs = %v", dirs)
		}
		if err := svc.importStickerSetDir(ctx, dirs[0], "", seedOwnStickerSetSortBase, force, &stats); err != nil {
			t.Fatalf("seed (force=%v): %v", force, err)
		}
		got, _, _ := media.GetStickerSetByID(ctx, testOwnStickersSetID)
		if got.PackID != "owpengram-animals" || got.Title != "Animals (pack)" || got.Hash != 99 || stats.StickerSets != 0 {
			t.Fatalf("force=%v: pack-owned set rewritten by the seed: %+v stats %+v", force, got, stats)
		}
	}
}

// TestSeedRemovedFolderDeletesNothing: the server repo no longer ships its
// own sets (Classic Emoji / Classic Stickers / Animals moved to sticker
// packs). A server that already imported them keeps them when the seed
// folders disappear: the seed only ever adds.
func TestSeedRemovedFolderDeletesNothing(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeVideoSetSeed(t, root, "owpengram_stickers_export", "BasicStickers", testOwnStickersSetID, testOwnStickerDocID, false)
	svc, media := newOwnSetsTestService(t)
	if _, err := svc.SeedMedia(ctx, root, 0); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(root, "owpengram_stickers_export")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SeedMedia(ctx, root, 0); err != nil {
		t.Fatalf("seed without the folder: %v", err)
	}
	set, ok, err := media.GetStickerSetByID(ctx, testOwnStickersSetID)
	if err != nil || !ok || set.Deleted || set.ShortName != "BasicStickers" {
		t.Fatalf("set after the folder went away = %+v ok=%v err=%v", set, ok, err)
	}
	if _, ok, _ := media.GetDocument(ctx, testOwnStickerDocID); !ok {
		t.Fatal("document deleted")
	}
	if _, ok, _ := media.GetFileBlob(ctx, blobKeyDoc(testOwnStickerDocID)); !ok {
		t.Fatal("blob deleted")
	}
}

// TestSeedStickerSetKeywords: set_info.json may carry messages.stickerSet
// keywords. The seed keeps them for the set's own documents only, normalised
// like user-given keywords.
func TestSeedStickerSetKeywords(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeVideoSetSeed(t, root, "owpengram_stickers_export", "BasicAnimals", testOwnStickersSetID, testOwnStickerDocID, false)
	infoPath := filepath.Join(root, "owpengram_stickers_export", fmt.Sprintf("BasicAnimals_%d", testOwnStickersSetID), "set_info.json")
	raw, err := os.ReadFile(infoPath)
	if err != nil {
		t.Fatal(err)
	}
	keywords := fmt.Sprintf(`"keywords":[{"_":"StickerKeyword","document_id":%d,"keyword":["Cat"," kitty ","cat",""]},`+
		`{"_":"StickerKeyword","document_id":42,"keyword":["stranger"]}],"documents":[{`, testOwnStickerDocID)
	raw = bytes.Replace(raw, []byte(`"documents":[{`), []byte(keywords), 1) // the set's documents, not a pack's
	if err := os.WriteFile(infoPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	svc, media := newOwnSetsTestService(t)
	if _, err := svc.SeedMedia(ctx, root, 0); err != nil {
		t.Fatalf("seed media: %v", err)
	}
	set, ok, err := media.GetStickerSetByShortName(ctx, "BasicAnimals")
	if err != nil || !ok {
		t.Fatalf("set ok=%v err=%v", ok, err)
	}
	want := []domain.StickerKeyword{{DocumentID: testOwnStickerDocID, Keywords: []string{"cat", "kitty"}}}
	if !reflect.DeepEqual(set.Keywords, want) {
		t.Fatalf("keywords = %+v, want %+v", set.Keywords, want)
	}
}

// TestSeedReseedWithChangedDocumentsUpdatesSet: a rebuilt own set keeps its set
// id but ships new document ids and a new hash (Basic Stickers lost its
// captions this way). The next startup seed must rewrite the set row -- hash,
// documents, packs, cover -- so installed users and getStickerSet get the new
// stickers, while the old documents stay for messages that already carry them.
func TestSeedReseedWithChangedDocumentsUpdatesSet(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	const newDocID int64 = 1300000000000000099
	writeVideoSetSeedWithHash(t, root, "owpengram_stickers_export", "BasicStickers", testOwnStickersSetID, testOwnStickerDocID, false, 11)

	svc, media := newOwnSetsTestService(t)
	if _, err := svc.SeedMedia(ctx, root, 0); err != nil {
		t.Fatalf("first seed: %v", err)
	}
	ref := domain.StickerSetRef{Kind: domain.StickerSetRefByShortName, ShortName: "BasicStickers"}
	if _, docs, ok, err := svc.ResolveStickerSet(ctx, ref); err != nil || !ok || len(docs) != 1 || docs[0].ID != testOwnStickerDocID {
		t.Fatalf("first resolve ok=%v err=%v docs=%+v", ok, err, docs)
	}

	// Rebuild: same set dir and id, new document, new hash.
	if err := os.RemoveAll(filepath.Join(root, "owpengram_stickers_export")); err != nil {
		t.Fatal(err)
	}
	writeVideoSetSeedWithHash(t, root, "owpengram_stickers_export", "BasicStickers", testOwnStickersSetID, newDocID, false, 12)
	stats, err := svc.SeedMedia(ctx, root, 0)
	if err != nil {
		t.Fatalf("re-seed: %v", err)
	}
	if stats.StickerSets != 1 || stats.Documents != 1 {
		t.Fatalf("re-seed stats = %+v, want the one changed set and its one new document", stats)
	}

	set, ok, err := media.GetStickerSetByID(ctx, testOwnStickersSetID)
	if err != nil || !ok {
		t.Fatalf("set ok=%v err=%v", ok, err)
	}
	if set.Hash != 12 || set.Count != 1 || !reflect.DeepEqual(set.DocumentIDs, []int64{newDocID}) || set.ThumbDocumentID != newDocID {
		t.Fatalf("set after re-seed = hash %d count %d docs %v cover %d, want hash 12, docs [%d]", set.Hash, set.Count, set.DocumentIDs, set.ThumbDocumentID, newDocID)
	}
	if len(set.Packs) != 1 || !reflect.DeepEqual(set.Packs[0].DocumentIDs, []int64{newDocID}) {
		t.Fatalf("packs after re-seed = %+v, want only the new document", set.Packs)
	}
	if !set.Videos || set.Installed || set.ShortName != "BasicStickers" {
		t.Fatalf("set flags after re-seed = %+v", set)
	}
	if _, docs, ok, err := svc.ResolveStickerSet(ctx, ref); err != nil || !ok || len(docs) != 1 || docs[0].ID != newDocID {
		t.Fatalf("resolve after re-seed ok=%v err=%v docs=%+v, want the new document (cache refreshed)", ok, err, docs)
	}
	if _, ok, _ := media.GetDocument(ctx, testOwnStickerDocID); !ok {
		t.Fatal("old document dropped: messages that already carry it must keep working")
	}
	if blob, ok, _ := media.GetFileBlob(ctx, blobKeyDoc(newDocID)); !ok || blob.MimeType != "video/webm" {
		t.Fatalf("new document blob = %+v found=%v", blob, ok)
	}

	// Unchanged on the next start: nothing is re-imported.
	stats, err = svc.SeedMedia(ctx, root, 0)
	if err != nil || stats.StickerSets != 0 {
		t.Fatalf("third seed stats = %+v err=%v, want the unchanged set skipped", stats, err)
	}
}
