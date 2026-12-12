package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"telesrv/internal/domain"
)

func newWallpaperTestService(t *testing.T) (*Service, *fakeMediaStore) {
	t.Helper()
	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	return NewService(media, blobs, 2, WithGIFTranscoder(nil), WithVideoThumbnailer(nil)), media
}

func gradientImage(w, h int, alpha bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if alpha && x < w/2 {
				a = 0
			}
			img.Set(x, y, color.NRGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 128, A: a})
		}
	}
	return img
}

func encodeTestJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeTestPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// uploadTestFile saves data as upload parts of (owner, fileID) and returns
// the reference account.uploadWallPaper would carry.
func uploadTestFile(t *testing.T, svc *Service, owner, fileID int64, data []byte) domain.UploadedFileRef {
	t.Helper()
	parts := 0
	for off := 0; off < len(data); off += MaxUploadPartBytes {
		end := min(off+MaxUploadPartBytes, len(data))
		if _, err := svc.SaveFilePart(context.Background(), owner, fileID, parts, data[off:end]); err != nil {
			t.Fatalf("SaveFilePart %d: %v", parts, err)
		}
		parts++
	}
	return domain.UploadedFileRef{OwnerUserID: owner, FileID: fileID, Parts: parts, Name: "wallpaper.jpg"}
}

func downloadAll(t *testing.T, svc *Service, key string) []byte {
	t.Helper()
	var out []byte
	for {
		chunk, found, err := svc.GetFile(context.Background(), domain.FileDownloadRequest{LocationKey: key, Offset: int64(len(out)), Limit: 512 << 10})
		if err != nil || !found {
			t.Fatalf("GetFile %s offset %d: found=%v err=%v", key, len(out), found, err)
		}
		out = append(out, chunk.Bytes...)
		if len(chunk.Bytes) == 0 || int64(len(out)) >= chunk.Total {
			return out
		}
	}
}

func decodeJPEGConfig(t *testing.T, label string, data []byte) image.Config {
	t.Helper()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" {
		t.Fatalf("%s: format %q err %v, want jpeg", label, format, err)
	}
	return cfg
}

func wantWallpaperDocument(t *testing.T, svc *Service, doc domain.Document, w, h int) {
	t.Helper()
	if doc.ID == 0 || doc.AccessHash == 0 || doc.MimeType != "image/jpeg" || doc.DCID != 2 || doc.OwnerUserID != 10 {
		t.Fatalf("document = %+v, want an owned image/jpeg document", doc)
	}
	var sawSize, sawName bool
	for _, attr := range doc.Attributes {
		switch attr.Kind {
		case domain.DocAttrImageSize:
			sawSize = attr.W == w && attr.H == h
		case domain.DocAttrFilename:
			sawName = attr.FileName == "wallpaper.jpg"
		}
	}
	if !sawSize || !sawName {
		t.Fatalf("attributes = %+v, want image_size %dx%d + filename", doc.Attributes, w, h)
	}
	if len(doc.Thumbs) != 1 || doc.Thumbs[0].Type != "m" || doc.Thumbs[0].Kind != domain.PhotoSizeKindDefault {
		t.Fatalf("thumbs = %+v, want one 'm' size", doc.Thumbs)
	}
	thumb := doc.Thumbs[0]
	if max(thumb.W, thumb.H) != 320 && (thumb.W != w || thumb.H != h) {
		t.Fatalf("thumb %dx%d, want a 320 box", thumb.W, thumb.H)
	}
	body := downloadAll(t, svc, fmt.Sprintf("doc:%d", doc.ID))
	if int64(len(body)) != doc.Size {
		t.Fatalf("downloaded %d bytes, document size %d", len(body), doc.Size)
	}
	if cfg := decodeJPEGConfig(t, "image", body); cfg.Width != w || cfg.Height != h {
		t.Fatalf("stored image %dx%d, want %dx%d", cfg.Width, cfg.Height, w, h)
	}
	thumbBody := downloadAll(t, svc, fmt.Sprintf("doc:%d:m", doc.ID))
	if len(thumbBody) != thumb.Size {
		t.Fatalf("thumb %d bytes, advertised %d", len(thumbBody), thumb.Size)
	}
	if cfg := decodeJPEGConfig(t, "thumb", thumbBody); cfg.Width != thumb.W || cfg.Height != thumb.H {
		t.Fatalf("thumb %dx%d, advertised %dx%d", cfg.Width, cfg.Height, thumb.W, thumb.H)
	}
}

func TestCreateWallpaperDocumentKeepsFittingJPEG(t *testing.T) {
	svc, _ := newWallpaperTestService(t)
	data := encodeTestJPEG(t, gradientImage(720, 1480, false))
	ref := uploadTestFile(t, svc, 10, 1001, data)
	doc, err := svc.CreateWallpaperDocumentFromUpload(context.Background(), ref, "image/jpeg")
	if err != nil {
		t.Fatalf("CreateWallpaperDocumentFromUpload: %v", err)
	}
	wantWallpaperDocument(t, svc, doc, 720, 1480)
	if body := downloadAll(t, svc, fmt.Sprintf("doc:%d", doc.ID)); !bytes.Equal(body, data) {
		t.Fatalf("a fitting JPEG must be stored as sent")
	}
	if doc.Thumbs[0].W != 155 || doc.Thumbs[0].H != 320 {
		t.Fatalf("thumb %dx%d, want 155x320", doc.Thumbs[0].W, doc.Thumbs[0].H)
	}

	// A retry with the same file id (parts already consumed) replays it.
	again, err := svc.CreateWallpaperDocumentFromUpload(context.Background(), ref, "image/jpeg")
	if err != nil || again.ID != doc.ID {
		t.Fatalf("retry = %d %v, want document %d", again.ID, err, doc.ID)
	}
}

func TestCreateWallpaperDocumentScalesLargeImageAndConvertsPNG(t *testing.T) {
	svc, _ := newWallpaperTestService(t)
	big := uploadTestFile(t, svc, 10, 1101, encodeTestJPEG(t, gradientImage(3200, 1800, false)))
	doc, err := svc.CreateWallpaperDocumentFromUpload(context.Background(), big, "image/jpeg")
	if err != nil {
		t.Fatalf("large JPEG: %v", err)
	}
	wantWallpaperDocument(t, svc, doc, WallpaperMaxSide, 1665)

	pngRef := uploadTestFile(t, svc, 10, 1102, encodeTestPNG(t, gradientImage(400, 800, true)))
	doc, err = svc.CreateWallpaperDocumentFromUpload(context.Background(), pngRef, "image/png")
	if err != nil {
		t.Fatalf("PNG: %v", err)
	}
	wantWallpaperDocument(t, svc, doc, 400, 800)
	body := downloadAll(t, svc, fmt.Sprintf("doc:%d", doc.ID))
	img, err := jpeg.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	// Transparent pixels are flattened onto white, not black.
	if r, g, b, _ := img.At(10, 400).RGBA(); r>>8 < 240 || g>>8 < 240 || b>>8 < 240 {
		t.Fatalf("transparent area = %d,%d,%d, want white", r>>8, g>>8, b>>8)
	}
}

func TestCreateWallpaperDocumentRejectsInvalidInput(t *testing.T) {
	svc, media := newWallpaperTestService(t)
	ctx := context.Background()
	jpegData := encodeTestJPEG(t, gradientImage(64, 64, false))
	cases := []struct {
		name string
		data []byte
		mime string
		want error
	}{
		{"gif mime", jpegData, "image/gif", domain.ErrWallpaperMimeInvalid},
		{"empty mime", jpegData, "", domain.ErrWallpaperMimeInvalid},
		{"not an image", []byte("definitely not a picture, just text bytes"), "image/jpeg", domain.ErrWallpaperFileInvalid},
		{"gif bytes", []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), "image/png", domain.ErrWallpaperFileInvalid},
		{"truncated jpeg", jpegData[:len(jpegData)/2], "image/jpeg", domain.ErrWallpaperFileInvalid},
		{"too narrow", encodeTestPNG(t, gradientImage(820, 20, false)), "image/png", domain.ErrWallpaperDimensionsInvalid},
	}
	for i, tc := range cases {
		ref := uploadTestFile(t, svc, 10, int64(1200+i), tc.data)
		if _, err := svc.CreateWallpaperDocumentFromUpload(ctx, ref, tc.mime); !errors.Is(err, tc.want) {
			t.Fatalf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	if len(media.docs) != 0 {
		t.Fatalf("rejected uploads stored %d documents", len(media.docs))
	}

	// A header promising a gigantic canvas is refused before decoding.
	var huge bytes.Buffer
	if err := png.Encode(&huge, image.NewGray(image.Rect(0, 0, 6000, 6000))); err != nil {
		t.Fatal(err)
	}
	ref := uploadTestFile(t, svc, 10, 1299, huge.Bytes())
	if _, err := svc.CreateWallpaperDocumentFromUpload(ctx, ref, "image/png"); !errors.Is(err, domain.ErrWallpaperDimensionsInvalid) {
		t.Fatalf("36MP image: err = %v, want ErrWallpaperDimensionsInvalid", err)
	}
}
