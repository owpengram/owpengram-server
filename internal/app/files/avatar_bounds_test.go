package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"testing"

	"telesrv/internal/domain"
)

// testPNGHeader returns only a PNG signature and IHDR chunk: enough for
// image.DecodeConfig to report w*h, nothing a full decode could use.
func testPNGHeader(t *testing.T, w, h int) []byte {
	t.Helper()
	var ihdr bytes.Buffer
	ihdr.WriteString("IHDR")
	_ = binary.Write(&ihdr, binary.BigEndian, uint32(w))
	_ = binary.Write(&ihdr, binary.BigEndian, uint32(h))
	ihdr.Write([]byte{8, 2, 0, 0, 0}) // 8-bit RGB, default compression/filter, no interlace
	var out bytes.Buffer
	out.WriteString("\x89PNG\r\n\x1a\n")
	_ = binary.Write(&out, binary.BigEndian, uint32(ihdr.Len()-4))
	out.Write(ihdr.Bytes())
	_ = binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(ihdr.Bytes()))
	return out.Bytes()
}

func TestAvatarUploadRejectsOversizedImagesBeforeDecode(t *testing.T) {
	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(media, blobs, 2)
	for _, data := range [][]byte{testPNGHeader(t, 6000, 5000), make([]byte, avatarSourceMaxBytes+1)} {
		if svc.ValidateAvatarUpload(data) {
			t.Fatal("oversized avatar passed validation")
		}
		if _, err := svc.CreateAvatarFromBytes(context.Background(), data, 10); !errors.Is(err, domain.ErrPhotoInvalid) {
			t.Fatalf("CreateAvatarFromBytes error = %v", err)
		}
		if int64(len(data)) > avatarSourceMaxBytes {
			continue
		}
		if _, err := svc.SaveFilePart(context.Background(), 10, 9876, 0, data); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.CreateAvatarFromUpload(context.Background(), domain.UploadedFileRef{OwnerUserID: 10, FileID: 9876, Parts: 1}); !errors.Is(err, domain.ErrPhotoInvalid) {
			t.Fatalf("CreateAvatarFromUpload error = %v", err)
		}
	}
	valid := testJPEG(t, 16, 16)
	if !svc.ValidateAvatarUpload(valid) {
		t.Fatal("valid avatar rejected")
	}
	if _, err := svc.CreateAvatarFromBytes(context.Background(), valid, 10); err != nil {
		t.Fatal(err)
	}
}
