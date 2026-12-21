package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"testing"

	"telesrv/internal/domain"
)

func pngThumb(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPutStickerPackDocumentStoresBlobRowAndPreview(t *testing.T) {
	ctx := context.Background()
	svc, media := newOwnSetsTestService(t)
	data := []byte("\x1a\x45\xdf\xa3webm")
	doc, err := svc.PutStickerPackDocument(ctx, domain.StickerPackDocument{
		ID: 77, AccessHash: 78, MimeType: "video/webm", Size: int64(len(data)), Date: 1700000000,
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker, Alt: "🙂"}},
		Data:       data, Thumb: pngThumb(t, 64, 48),
	})
	if err != nil {
		t.Fatal(err)
	}
	stored, ok, _ := media.GetDocument(ctx, 77)
	if !ok || stored.AccessHash != 78 || stored.Date != 1700000000 || stored.Size != int64(len(data)) || len(stored.Attributes) != 1 {
		t.Fatalf("document = %+v ok=%v", stored, ok)
	}
	thumb, ok := findCachedThumb(stored.Thumbs)
	if !ok || thumb.W != 64 || thumb.H != 48 || thumb.Type != "m" {
		t.Fatalf("thumbs = %+v", stored.Thumbs)
	}
	if blob, ok, _ := media.GetFileBlob(ctx, blobKeyDoc(77)); !ok || blob.Size != int64(len(data)) {
		t.Fatalf("blob = %+v ok=%v", blob, ok)
	}
	if doc.ID != 77 {
		t.Fatalf("returned = %+v", doc)
	}

	// Metadata-only rewrite (bytes already stored): the blob stays.
	if _, err := svc.PutStickerPackDocument(ctx, domain.StickerPackDocument{
		ID: 77, AccessHash: 78, MimeType: "video/webm", Size: int64(len(data)),
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker, Alt: "😀"}},
	}); err != nil {
		t.Fatal(err)
	}
	stored, _, _ = media.GetDocument(ctx, 77)
	if stored.Attributes[0].Alt != "😀" {
		t.Fatalf("attributes not rewritten: %+v", stored.Attributes)
	}
	if _, ok, _ := media.GetFileBlob(ctx, blobKeyDoc(77)); !ok {
		t.Fatal("blob dropped by a metadata rewrite")
	}
}

func TestPutStickerPackDocumentRawSystemAttributes(t *testing.T) {
	ctx := context.Background()
	svc, media := newOwnSetsTestService(t)
	raw := []json.RawMessage{
		json.RawMessage(`{"_":"DocumentAttributeImageSize","w":512,"h":512}`),
		json.RawMessage(`{"_":"DocumentAttributeCustomEmoji","alt":"👍","free":true,"stickerset":{"id":5,"access_hash":6}}`),
	}
	if _, err := svc.PutStickerPackDocument(ctx, domain.StickerPackDocument{
		ID: 90, AccessHash: 91, MimeType: "application/x-tgsticker", Size: 4, RawAttributes: &raw, Data: []byte("\x1f\x8b\x08\x00"),
	}); err != nil {
		t.Fatal(err)
	}
	doc, _, _ := media.GetDocument(ctx, 90)
	if len(doc.Attributes) != 2 || doc.Attributes[1].Kind != domain.DocAttrCustomEmoji || doc.Attributes[1].StickerSetID != 5 || !doc.Attributes[1].Free {
		t.Fatalf("attributes = %+v", doc.Attributes)
	}
	empty := []json.RawMessage{}
	if _, err := svc.PutStickerPackDocument(ctx, domain.StickerPackDocument{
		ID: 92, AccessHash: 93, MimeType: "application/x-tgsticker", Size: 4, RawAttributes: &empty,
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrAnimated}}, Data: []byte("\x1f\x8b\x08\x00"),
	}); err != nil {
		t.Fatal(err)
	}
	if doc, _, _ := media.GetDocument(ctx, 92); len(doc.Attributes) != 0 {
		t.Fatalf("an empty attributes list must mean none: %+v", doc.Attributes)
	}
}

func TestAdminRefusesEditsOfPackAndSystemSets(t *testing.T) {
	ctx := context.Background()
	svc, media := newOwnSetsTestService(t)
	sets := map[int64]error{
		1: domain.ErrStickerSetFromPack,
		2: domain.ErrStickerSetSystem,
	}
	for id := range sets {
		set := domain.StickerSet{ID: id, AccessHash: id, ShortName: "set" + string(rune('a'+id)), Title: "T", Kind: domain.StickerSetKindStickers, DocumentIDs: []int64{}}
		if id == 1 {
			set.PackID = "owpengram-animals"
		} else {
			set.Kind, set.SystemKey = domain.StickerSetKindSystem, "animated_emoji"
		}
		if err := media.PutStickerSet(ctx, set); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range sets {
		if _, err := svc.AdminRenameStickerSet(ctx, id, "New"); !errors.Is(err, want) {
			t.Errorf("set %d rename err = %v, want %v", id, err, want)
		}
		if _, err := svc.AdminSetStickerSetSortOrder(ctx, id, 5); !errors.Is(err, want) {
			t.Errorf("set %d sort err = %v, want %v", id, err, want)
		}
		if _, err := svc.AdminDeleteStickerSet(ctx, id); !errors.Is(err, want) {
			t.Errorf("set %d delete err = %v, want %v", id, err, want)
		}
		if err := svc.ValidateAdminAddStickerToSet(ctx, id, "🙂"); !errors.Is(err, want) {
			t.Errorf("set %d add err = %v, want %v", id, err, want)
		}
		if _, _, err := svc.AdminRemoveStickerFromSet(ctx, id, 5); !errors.Is(err, want) {
			t.Errorf("set %d remove err = %v, want %v", id, err, want)
		}
		// Archive (hide from Trending) stays the operator's choice for a pack
		// set; a system set can't be archived (it would leave the emoji index).
		_, err := svc.AdminSetStickerSetArchived(ctx, id, true)
		if id == 1 && err != nil {
			t.Errorf("pack set archive err = %v", err)
		}
		if id == 2 && !errors.Is(err, domain.ErrStickerSetSystem) {
			t.Errorf("system set archive err = %v", err)
		}
	}
}
