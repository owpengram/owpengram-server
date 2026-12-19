package files

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"testing"

	"telesrv/internal/domain"
)

func testStickerPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testStickerTGS(t *testing.T, side int, frames int) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write([]byte(`{"v":"5.5.2","fr":60,"ip":0,"op":` + strconv.Itoa(frames) + `,"w":` + strconv.Itoa(side) + `,"h":` + strconv.Itoa(side) + `,"layers":[]}`))
	_ = gz.Close()
	return buf.Bytes()
}

// ebml builds one EBML element with a 2-byte size.
func testEBML(id uint32, body ...[]byte) []byte {
	var idBytes []byte
	for shift := 24; shift >= 0; shift -= 8 {
		if b := byte(id >> uint(shift)); b != 0 || len(idBytes) > 0 {
			idBytes = append(idBytes, b)
		}
	}
	payload := bytes.Join(body, nil)
	size := []byte{0x40 | byte(len(payload)>>8), byte(len(payload))}
	return append(append(idBytes, size...), payload...)
}

func testEBMLUint(id uint32, v uint64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	return testEBML(id, b[:])
}

func testStickerWebM(side int, durationMS float64, codec string, audio bool) []byte {
	var d [8]byte
	binary.BigEndian.PutUint64(d[:], math.Float64bits(durationMS))
	tracks := [][]byte{testEBML(0xAE, testEBMLUint(0x83, 1), testEBML(0x86, []byte(codec)),
		testEBML(0xE0, testEBMLUint(0xB0, uint64(side)), testEBMLUint(0xBA, uint64(side))))}
	if audio {
		tracks = append(tracks, testEBML(0xAE, testEBMLUint(0x83, 2), testEBML(0x86, []byte("A_OPUS"))))
	}
	return append(testEBML(0x1A45DFA3, testEBML(0x4282, []byte("webm"))),
		testEBML(0x18538067, testEBML(0x1549A966, testEBMLUint(0x2AD7B1, 1000000), testEBML(0x4489, d[:])), testEBML(0x1654AE6B, tracks...))...)
}

func newStickerTestService(t *testing.T) (*Service, *fakeMediaStore) {
	t.Helper()
	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return NewService(media, blobs, 2), media
}

func TestPrepareStickerFileChecksFormats(t *testing.T) {
	ctx := context.Background()
	svc, _ := newStickerTestService(t)

	doc, err := svc.PrepareStickerFile(ctx, domain.StickerFileInput{Data: testStickerPNG(t, 512, 300), Format: domain.StickerFormatStatic})
	if err != nil {
		t.Fatalf("static: %v", err)
	}
	if doc.MimeType != "image/webp" || doc.ID == 0 {
		t.Fatalf("static doc = %+v", doc)
	}
	w, h := 0, 0
	for _, a := range doc.Attributes {
		if a.Kind == domain.DocAttrImageSize {
			w, h = a.W, a.H
		}
	}
	if w != 512 || h != 300 {
		t.Fatalf("static size = %dx%d", w, h)
	}
	// A file_id of the uploaded file is accepted again.
	again, err := svc.PrepareStickerFile(ctx, domain.StickerFileInput{DocumentID: doc.ID, Format: domain.StickerFormatStatic})
	if err != nil || again.MimeType != "image/webp" {
		t.Fatalf("reuse: %+v %v", again, err)
	}

	cases := []struct {
		name string
		in   domain.StickerFileInput
		want error
	}{
		{"small png", domain.StickerFileInput{Data: testStickerPNG(t, 300, 300), Format: domain.StickerFormatStatic}, domain.ErrStickerPNGDimensions},
		{"not an image", domain.StickerFileInput{Data: []byte("hello"), Format: domain.StickerFormatStatic}, domain.ErrStickerPNGNoPNG},
		{"emoji 512", domain.StickerFileInput{Data: testStickerPNG(t, 512, 512), Format: domain.StickerFormatStatic, StickerType: domain.StickerTypeCustomEmoji}, domain.ErrStickerPNGDimensions},
		{"thumb 512", domain.StickerFileInput{Data: testStickerPNG(t, 512, 512), Format: domain.StickerFormatStatic, Thumbnail: true}, domain.ErrStickerThumbInvalid},
		{"not tgs", domain.StickerFileInput{Data: []byte("nope"), Format: domain.StickerFormatAnimated}, domain.ErrStickerTGSNoTGS},
		{"long tgs", domain.StickerFileInput{Data: testStickerTGS(t, 512, 240), Format: domain.StickerFormatAnimated}, domain.ErrStickerTGSNoTGS},
		{"thumb tgs", domain.StickerFileInput{Data: testStickerTGS(t, 512, 60), Format: domain.StickerFormatAnimated, Thumbnail: true}, domain.ErrStickerThumbTGSInvalid},
		{"not webm", domain.StickerFileInput{Data: []byte("nope"), Format: domain.StickerFormatVideo}, domain.ErrStickerVideoNoWebM},
		{"vp8", domain.StickerFileInput{Data: testStickerWebM(512, 1000, "V_VP8", false), Format: domain.StickerFormatVideo}, domain.ErrStickerVideoNoWebM},
		{"audio", domain.StickerFileInput{Data: testStickerWebM(512, 1000, "V_VP9", true), Format: domain.StickerFormatVideo}, domain.ErrStickerVideoNoWebM},
		{"long webm", domain.StickerFileInput{Data: testStickerWebM(512, 4000, "V_VP9", false), Format: domain.StickerFormatVideo}, domain.ErrStickerVideoLong},
		{"big webm", domain.StickerFileInput{Data: append(testStickerWebM(512, 1000, "V_VP9", false), make([]byte, domain.MaxVideoStickerFileSize)...), Format: domain.StickerFormatVideo}, domain.ErrStickerVideoBig},
	}
	for _, tc := range cases {
		if _, err := svc.PrepareStickerFile(ctx, tc.in); !errors.Is(err, tc.want) {
			t.Fatalf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}

	for name, in := range map[string]domain.StickerFileInput{
		"emoji png":  {Data: testStickerPNG(t, 100, 100), Format: domain.StickerFormatStatic, StickerType: domain.StickerTypeCustomEmoji},
		"tgs":        {Data: testStickerTGS(t, 512, 120), Format: domain.StickerFormatAnimated},
		"webm":       {Data: testStickerWebM(512, 2900, "V_VP9", false), Format: domain.StickerFormatVideo},
		"thumb webm": {Data: testStickerWebM(100, 1000, "V_VP9", false), Format: domain.StickerFormatVideo, Thumbnail: true},
	} {
		if _, err := svc.PrepareStickerFile(ctx, in); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestBotStickerSetLifecycle(t *testing.T) {
	ctx := context.Background()
	svc, media := newStickerTestService(t)
	const owner, bot, otherBot = int64(1000000001), int64(7000000001), int64(7000000002)
	prepare := func() domain.Document {
		doc, err := svc.PrepareStickerFile(ctx, domain.StickerFileInput{Data: testStickerPNG(t, 512, 512), Format: domain.StickerFormatStatic, StickerType: domain.StickerTypeMask})
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	first, second := prepare(), prepare()
	request := domain.CreateStickerSetRequest{
		CreatorUserID: owner, CreatorBotID: bot, BotUsername: "TestBot",
		Title: "Masks", ShortName: "Masks_by_testbot", Kind: domain.StickerSetKindMasks,
		Items: []domain.StickerSetItemInput{{
			DocumentID: first.ID, DocumentAccessHash: first.AccessHash, Emojis: []string{"😎", "🕶"},
			MaskCoords: &domain.MaskCoords{N: 1, X: 0.5, Y: -0.5, Zoom: 2},
		}},
	}
	bad := request
	bad.ShortName = "masks_by_otherbot"
	if _, _, err := svc.CreateStickerSet(ctx, bad); !errors.Is(err, domain.ErrStickerSetShortNameInvalid) {
		t.Fatalf("wrong suffix err = %v", err)
	}
	set, docs, err := svc.CreateStickerSet(ctx, request)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if set.CreatorBotID != bot || set.CreatorUserID != owner || set.ShortName != "Masks_by_testbot" || len(docs) != 1 {
		t.Fatalf("set = %+v", set)
	}
	if len(set.Packs) != 2 {
		t.Fatalf("packs = %+v, want one per emoji", set.Packs)
	}
	var coords *domain.MaskCoords
	for _, a := range docs[0].Attributes {
		if a.Kind == domain.DocAttrSticker {
			coords = a.MaskCoords
		}
	}
	if coords == nil || coords.N != 1 || coords.Zoom != 2 {
		t.Fatalf("mask coords = %+v", coords)
	}
	ref := domain.StickerSetRef{Kind: domain.StickerSetRefByShortName, ShortName: "masks_by_TESTBOT"}
	botEditor := domain.StickerSetEditor{BotID: bot}

	// Another bot and another user cannot touch the set; the owner can.
	if _, _, err := svc.RenameStickerSetAs(ctx, domain.StickerSetEditor{BotID: otherBot}, ref, "x"); !errors.Is(err, domain.ErrStickerSetNotOwned) {
		t.Fatalf("other bot err = %v", err)
	}
	if _, _, err := svc.RenameStickerSetAs(ctx, domain.StickerSetEditor{UserID: owner + 1}, ref, "x"); !errors.Is(err, domain.ErrStickerSetNotOwned) {
		t.Fatalf("other user err = %v", err)
	}
	if _, _, err := svc.RenameStickerSetAs(ctx, domain.StickerSetEditor{BotID: bot, UserID: owner + 1}, ref, "x"); !errors.Is(err, domain.ErrStickerSetNotOwned) {
		t.Fatalf("bot with wrong owner err = %v", err)
	}
	if set, _, err = svc.RenameStickerSetAs(ctx, domain.StickerSetEditor{UserID: owner}, ref, "Owner Title"); err != nil || set.Title != "Owner Title" {
		t.Fatalf("owner rename: %+v %v", set, err)
	}

	set, docs, err = svc.AddStickerToSetAs(ctx, domain.StickerSetEditor{BotID: bot, UserID: owner}, ref, domain.StickerSetItemInput{
		DocumentID: second.ID, DocumentAccessHash: second.AccessHash, Emojis: []string{"🎭"}, Keywords: "theatre",
	})
	if err != nil || set.Count != 2 || len(docs) != 2 {
		t.Fatalf("add: %+v %v", set, err)
	}
	added := docs[1]
	hash := set.Hash

	set, docs, err = svc.ChangeStickerAs(ctx, botEditor, added.ID, added.AccessHash, domain.StickerChange{
		SetEmojis: true, Emojis: []string{"🤡"},
		SetKeywords: true, Keywords: "clown,circus",
		SetMaskCoords: true, MaskCoords: &domain.MaskCoords{N: 3, X: 0, Y: 1, Zoom: 1},
	})
	if err != nil || set.Hash == hash {
		t.Fatalf("change: %v hash=%d/%d", err, set.Hash, hash)
	}
	for _, d := range docs {
		if d.ID != added.ID {
			continue
		}
		for _, a := range d.Attributes {
			if a.Kind == domain.DocAttrSticker && (a.Alt != "🤡" || a.MaskCoords == nil || a.MaskCoords.N != 3) {
				t.Fatalf("changed attr = %+v", a)
			}
		}
	}
	keywordsFound := false
	for _, k := range set.Keywords {
		if k.DocumentID == added.ID && len(k.Keywords) == 2 {
			keywordsFound = true
		}
	}
	if !keywordsFound {
		t.Fatalf("keywords = %+v", set.Keywords)
	}

	third := prepare()
	set, docs, err = svc.ReplaceStickerAs(ctx, domain.StickerSetEditor{BotID: bot, UserID: owner}, added.ID, added.AccessHash, domain.StickerSetItemInput{
		DocumentID: third.ID, DocumentAccessHash: third.AccessHash, Emojis: []string{"👺"},
	})
	if err != nil || len(set.DocumentIDs) != 2 || set.DocumentIDs[1] != third.ID {
		t.Fatalf("replace: %v ids=%v", err, set.DocumentIDs)
	}

	thumb, err := svc.PrepareStickerFile(ctx, domain.StickerFileInput{Data: testStickerPNG(t, 100, 100), Format: domain.StickerFormatStatic, Thumbnail: true})
	if err != nil {
		t.Fatalf("thumb file: %v", err)
	}
	version := set.ThumbVersion
	set, _, err = svc.SetStickerSetThumbAs(ctx, botEditor, ref, domain.StickerSetThumbInput{DocumentID: thumb.ID, AccessHash: thumb.AccessHash})
	if err != nil || set.ThumbFileDocumentID != thumb.ID || set.ThumbVersion <= version || len(set.Thumbs) != 1 || set.Thumbs[0].Type != "s" {
		t.Fatalf("thumb: %v set=%+v", err, set)
	}
	// Moving stickers keeps the thumbnail file.
	set, _, err = svc.ChangeStickerPositionAs(ctx, botEditor, third.ID, third.AccessHash, 0)
	if err != nil || set.ThumbFileDocumentID != thumb.ID || set.DocumentIDs[0] != third.ID {
		t.Fatalf("move: %v set=%+v", err, set)
	}
	if _, _, err := svc.SetStickerSetThumbAs(ctx, botEditor, ref, domain.StickerSetThumbInput{CustomEmojiID: third.ID}); !errors.Is(err, domain.ErrStickerThumbInvalid) {
		t.Fatalf("custom emoji thumb on stickers err = %v", err)
	}
	version = set.ThumbVersion
	set, _, err = svc.SetStickerSetThumbAs(ctx, botEditor, ref, domain.StickerSetThumbInput{})
	if err != nil || set.ThumbFileDocumentID != 0 || set.ThumbVersion <= version || set.ThumbDocumentID != third.ID {
		t.Fatalf("drop thumb: %v set=%+v", err, set)
	}

	if _, _, err := svc.ChangeStickerAs(ctx, botEditor, third.ID, third.AccessHash, domain.StickerChange{SetEmojis: true}); !errors.Is(err, domain.ErrStickerSetEmojiInvalid) {
		t.Fatalf("empty emoji list err = %v", err)
	}

	deleted, err := svc.DeleteStickerSetAs(ctx, botEditor, ref)
	if err != nil || deleted.ID != set.ID {
		t.Fatalf("delete: %v", err)
	}
	if stored := media.sets[set.ID]; !stored.Deleted {
		if _, ok := media.sets[set.ID]; ok {
			t.Fatalf("set not deleted: %+v", stored)
		}
	}
}

func TestChangeStickerRejectsMaskCoordsOutsideMaskSets(t *testing.T) {
	ctx := context.Background()
	svc, _ := newStickerTestService(t)
	doc, err := svc.PrepareStickerFile(ctx, domain.StickerFileInput{Data: testStickerPNG(t, 512, 512), Format: domain.StickerFormatStatic})
	if err != nil {
		t.Fatal(err)
	}
	set, docs, err := svc.CreateStickerSet(ctx, domain.CreateStickerSetRequest{
		CreatorUserID: 1000000001, Title: "Plain", ShortName: "plain_pack",
		Items: []domain.StickerSetItemInput{{DocumentID: doc.ID, DocumentAccessHash: doc.AccessHash, Emoji: "🙂"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = svc.ChangeStickerAs(ctx, domain.StickerSetEditor{UserID: set.CreatorUserID}, docs[0].ID, docs[0].AccessHash,
		domain.StickerChange{SetMaskCoords: true, MaskCoords: &domain.MaskCoords{}})
	if !errors.Is(err, domain.ErrStickerMaskCoordsNotSupported) {
		t.Fatalf("err = %v", err)
	}
	// The user's own (non-bot) set cannot be edited by a bot.
	if _, _, err := svc.RenameStickerSetAs(ctx, domain.StickerSetEditor{BotID: 7000000001}, domain.StickerSetRef{Kind: domain.StickerSetRefByID, ID: set.ID, AccessHash: set.AccessHash}, "x"); err == nil {
		t.Fatal("bot edited a user's set")
	}
}
