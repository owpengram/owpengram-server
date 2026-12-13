package files

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"telesrv/internal/domain"
)

// TestAdminCreateWallpaperDocument covers the gallery upload: the same
// pipeline as account.uploadWallPaper (JPEG document + 'm' thumbnail, PNG
// re-encoded), no owner, trailing bytes dropped, bad input refused.
func TestAdminCreateWallpaperDocument(t *testing.T) {
	svc, _ := newWallpaperTestService(t)
	ctx := context.Background()

	png := encodeTestPNG(t, gradientImage(640, 1280, false))
	doc, err := svc.AdminCreateWallpaperDocument(ctx, append(append([]byte(nil), png...), []byte("PK\x03\x04trailer")...))
	if err != nil {
		t.Fatalf("AdminCreateWallpaperDocument(png): %v", err)
	}
	if doc.ID == 0 || doc.MimeType != "image/jpeg" || doc.OwnerUserID != 0 || doc.DCID != 2 {
		t.Fatalf("doc = %+v", doc)
	}
	var w, h int
	for _, attr := range doc.Attributes {
		if attr.Kind == domain.DocAttrImageSize {
			w, h = attr.W, attr.H
		}
	}
	if w != 640 || h != 1280 {
		t.Fatalf("image size = %dx%d, want 640x1280", w, h)
	}
	if len(doc.Thumbs) != 1 || doc.Thumbs[0].Type != "m" {
		t.Fatalf("thumbs = %+v", doc.Thumbs)
	}
	if got := downloadAll(t, svc, fmt.Sprintf("doc:%d", doc.ID)); len(got) != int(doc.Size) {
		t.Fatalf("stored image = %d bytes, want %d", len(got), doc.Size)
	}
	if got := downloadAll(t, svc, fmt.Sprintf("doc:%d:m", doc.ID)); len(got) == 0 {
		t.Fatal("thumbnail not stored")
	}

	for name, data := range map[string][]byte{
		"empty":   nil,
		"garbage": []byte("not an image at all"),
	} {
		if _, err := svc.AdminCreateWallpaperDocument(ctx, data); !errors.Is(err, domain.ErrWallpaperFileInvalid) {
			t.Fatalf("%s: err = %v, want ErrWallpaperFileInvalid", name, err)
		}
	}
	strip := encodeTestJPEG(t, gradientImage(2000, 40, false))
	if _, err := svc.AdminCreateWallpaperDocument(ctx, strip); !errors.Is(err, domain.ErrWallpaperDimensionsInvalid) {
		t.Fatalf("50:1 strip: err = %v, want ErrWallpaperDimensionsInvalid", err)
	}
}
