package files

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// A Bot API upload's thumbnail (DocumentSpec.ThumbBytes) is stored as the
// document's thumb, like an MTProto upload's thumb; bytes that are not an
// image are dropped instead of failing the send.
func TestCreateDocumentFromBytesStoresBotAPIThumbnail(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(media, blobs, 2, WithVideoThumbnailer(nil))
	spec := domain.DocumentSpec{
		MimeType:   "application/pdf",
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: "a.pdf"}},
		ThumbBytes: testJPEG(t, 90, 60),
	}
	doc, err := svc.CreateDocumentFromBytes(ctx, []byte("pdf body"), spec)
	if err != nil {
		t.Fatalf("CreateDocumentFromBytes: %v", err)
	}
	if len(doc.Thumbs) != 1 || doc.Thumbs[0].W == 0 {
		t.Fatalf("thumbs = %+v, want the uploaded thumbnail", doc.Thumbs)
	}
	spec.ThumbBytes = []byte("not an image")
	doc, err = svc.CreateDocumentFromBytes(ctx, []byte("pdf body 2"), spec)
	if err != nil || len(doc.Thumbs) != 0 {
		t.Fatalf("bad thumbnail: doc=%+v err=%v", doc, err)
	}
}
