package files

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"testing"

	"telesrv/internal/domain"
)

// blankJPEG encodes a flat w x h JPEG; only the dimensions matter here.
func blankJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h)), &jpeg.Options{Quality: 50}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

// TestPhotoSizeSpecsForMessageUseTelegramLetters guards the letter a client
// gives its own local size (DrKLO ImageLoader.scaleAndSaveImage: 'x' <= 800,
// 'y' <= 1280, 'w' above): after messages.sendMedia the client keeps that
// letter and downloads the server photo with it, so the server must store it.
func TestPhotoSizeSpecsForMessageUseTelegramLetters(t *testing.T) {
	tests := []struct {
		w, h int
		want []photoSizeSpec
	}{
		{200, 150, []photoSizeSpec{{"m", 200, 150}, {"x", 200, 150}}},
		{800, 600, []photoSizeSpec{{"m", 320, 240}, {"x", 800, 600}}},
		{1280, 960, []photoSizeSpec{{"m", 320, 240}, {"x", 800, 600}, {"y", 1280, 960}}},
		{960, 1280, []photoSizeSpec{{"m", 240, 320}, {"x", 600, 800}, {"y", 960, 1280}}},
		{2560, 1920, []photoSizeSpec{{"m", 320, 240}, {"x", 800, 600}, {"y", 1280, 960}, {"w", 2560, 1920}}},
		{3000, 1500, []photoSizeSpec{{"m", 320, 160}, {"x", 800, 400}, {"y", 1280, 640}, {"w", 3000, 1500}}},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%dx%d", tt.w, tt.h), func(t *testing.T) {
			got := photoSizeSpecsForMessage(blankJPEG(t, tt.w, tt.h))
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Fatalf("specs = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestCreatePhotoFromUploadServesEveryAdvertisedSize is the regression for the
// Android "empty bubble after sending a photo" bug: a 1280px upload is a local
// 'y' on the client, the server only stored 'm'/'x', and every
// upload.getFile(photo, thumb_size="y") failed with LOCATION_INVALID.
func TestCreatePhotoFromUploadServesEveryAdvertisedSize(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	svc := NewService(media, blobs, 2)
	data := blankJPEG(t, 1280, 960)
	if _, err := svc.SaveFilePart(ctx, 10, 700, 0, data); err != nil {
		t.Fatalf("SaveFilePart: %v", err)
	}
	photo, err := svc.CreatePhotoFromUpload(ctx, domain.UploadedFileRef{OwnerUserID: 10, FileID: 700, Parts: 1, Name: "photo.jpg"})
	if err != nil {
		t.Fatalf("CreatePhotoFromUpload: %v", err)
	}
	types := map[string]bool{}
	for _, size := range photo.Sizes {
		types[size.Type] = true
		chunk, found, err := svc.GetFile(ctx, domain.FileDownloadRequest{
			LocationKey: fmt.Sprintf("photo:%d:%s", photo.ID, size.Type),
			Limit:       1 << 20,
		})
		if err != nil || !found {
			t.Fatalf("advertised size %q: found=%v err=%v", size.Type, found, err)
		}
		if !bytes.Equal(chunk.Bytes, data) || size.Size != len(data) {
			t.Fatalf("advertised size %q: %d bytes (metadata %d), want the %d uploaded bytes", size.Type, len(chunk.Bytes), size.Size, len(data))
		}
	}
	if !types["y"] {
		t.Fatalf("sizes = %+v, want a 'y' size for a 1280px photo", photo.Sizes)
	}
	stored, found, err := media.GetPhoto(ctx, photo.ID)
	if err != nil || !found || len(stored.Sizes) != len(photo.Sizes) {
		t.Fatalf("stored photo = %+v found=%v err=%v, want the returned sizes persisted", stored, found, err)
	}
}

// TestGetFileFallsBackToNearestMessagePhotoSize covers photos stored before
// the full size ladder ('m' + 'x' holding the original bytes): a client asking
// for a size letter the photo lacks gets the nearest stored size instead of
// LOCATION_INVALID.
func TestGetFileFallsBackToNearestMessagePhotoSize(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	svc := NewService(media, blobs, 2)
	data := blankJPEG(t, 1280, 960)
	photoID := int64(4242)
	sizes, err := svc.putPhotoStaticSizes(ctx, photoID, data, []photoSizeSpec{{"m", 320, 240}, {"x", 1280, 960}})
	if err != nil {
		t.Fatalf("putPhotoStaticSizes: %v", err)
	}
	if err := media.PutPhoto(ctx, domain.Photo{ID: photoID, AccessHash: 1, DCID: 2, Sizes: sizes}); err != nil {
		t.Fatalf("PutPhoto: %v", err)
	}
	// Drop the warm metadata entries so the fallback reads the store.
	svc.blobCache.delete(fmt.Sprintf("photo:%d:m", photoID))
	svc.blobCache.delete(fmt.Sprintf("photo:%d:x", photoID))

	for _, want := range []string{"y", "w", "s"} {
		chunk, found, err := svc.GetFile(ctx, domain.FileDownloadRequest{
			LocationKey: fmt.Sprintf("photo:%d:%s", photoID, want),
			Limit:       1 << 20,
		})
		if err != nil || !found || !bytes.Equal(chunk.Bytes, data) {
			t.Fatalf("photo size %q: found=%v err=%v bytes=%d, want fallback to a stored size", want, found, err, len(chunk.Bytes))
		}
	}
	for _, key := range []string{
		fmt.Sprintf("photo:%d:c", photoID), // not a message photo letter
		"photo:777:y",                      // no such photo
		fmt.Sprintf("doc:%d:y", photoID),   // not a photo
	} {
		if _, found, err := svc.GetFile(ctx, domain.FileDownloadRequest{LocationKey: key, Limit: 1024}); err != nil || found {
			t.Fatalf("%s: found=%v err=%v, want a plain miss", key, found, err)
		}
	}
	if _, ok := svc.blobCache.get(fmt.Sprintf("photo:%d:y", photoID)); ok {
		t.Fatalf("fallback alias was cached under the requested key")
	}
}

func TestPickMessagePhotoFallbackPrefersNextLargerSize(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	svc := NewService(media, blobs, 2)
	photoID := int64(4343)
	sizes, err := svc.putPhotoStaticSizes(ctx, photoID, blankJPEG(t, 16, 16), []photoSizeSpec{{"m", 16, 16}, {"x", 16, 16}, {"w", 16, 16}})
	if err != nil {
		t.Fatalf("putPhotoStaticSizes: %v", err)
	}
	if err := media.PutPhoto(ctx, domain.Photo{ID: photoID, AccessHash: 1, DCID: 2, Sizes: sizes}); err != nil {
		t.Fatalf("PutPhoto: %v", err)
	}
	for want, expect := range map[string]string{"s": "m", "y": "w"} {
		_, alias, found, err := svc.messagePhotoSizeFallback(ctx, fmt.Sprintf("photo:%d:%s", photoID, want))
		if err != nil || !found || alias != expect {
			t.Fatalf("fallback for %q = %q found=%v err=%v, want %q", want, alias, found, err, expect)
		}
	}
}
