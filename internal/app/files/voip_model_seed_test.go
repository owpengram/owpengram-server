package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/seed/voipmodel"
)

func TestVoipModelBlobMatchesDesktopSize(t *testing.T) {
	if len(voipmodel.Blob) != 1998208 {
		t.Fatalf("bundled voip model = %d bytes, tdesktop kVoipModelSize = 1998208", len(voipmodel.Blob))
	}
	if sum := sha256.Sum256(voipmodel.Blob); hex.EncodeToString(sum[:]) != voipmodel.SHA256 {
		t.Fatalf("bundled voip model sha256 = %x, want %s", sum, voipmodel.SHA256)
	}
	// write_lpcnet_weights output: 64-byte "DNNw" headers before each array.
	if !bytes.HasPrefix(voipmodel.Blob, []byte("DNNw")) {
		t.Fatalf("bundled voip model does not start with a DNNw weight header")
	}
}

func TestSeedVoipModelImportsDownloadableDocument(t *testing.T) {
	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("local fs: %v", err)
	}
	svc := NewService(media, blobs, 2)
	ctx := context.Background()

	stats, err := svc.SeedVoipModel(ctx)
	if err != nil {
		t.Fatalf("seed voip model: %v", err)
	}
	if !stats.Imported || stats.Skipped {
		t.Fatalf("first import stats = %+v, want imported", stats)
	}
	if stats, err := svc.SeedVoipModel(ctx); err != nil || !stats.Skipped {
		t.Fatalf("second import stats = %+v err=%v, want skipped", stats, err)
	}

	doc, ok, err := media.GetDocument(ctx, voipmodel.DocumentID)
	if err != nil || !ok {
		t.Fatalf("voip model document ok=%v err=%v", ok, err)
	}
	if doc.Size != voipmodel.Size || doc.DCID != 2 || doc.AccessHash != voipmodel.DocumentAccessHash {
		t.Fatalf("voip model document = %+v", doc)
	}

	// Download it the way MTP::DedicatedLoader does: upload.getFile in parts.
	const part = 512 << 10
	var got []byte
	for offset := int64(0); ; offset += part {
		chunk, found, err := svc.GetFile(ctx, domain.FileDownloadRequest{
			LocationKey: "doc:" + itoa(voipmodel.DocumentID),
			Offset:      offset,
			Limit:       part,
		})
		if err != nil || !found {
			t.Fatalf("getFile offset %d found=%v err=%v", offset, found, err)
		}
		got = append(got, chunk.Bytes...)
		if len(chunk.Bytes) < part {
			break
		}
	}
	if !bytes.Equal(got, voipmodel.Blob) {
		t.Fatalf("downloaded %d bytes, differ from bundled blob", len(got))
	}
}
