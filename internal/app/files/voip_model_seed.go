package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/seed/voipmodel"
)

// VoipModelSeedStats reports the bundled Opus DNN model import outcome.
type VoipModelSeedStats struct {
	Imported bool
	Skipped  bool
}

// voipModelFileReference is a fixed reference for the model document; the
// server does not check file references on upload.getFile.
var voipModelFileReference, _ = hex.DecodeString("174cd738da389eacbb1de80e87faf002fc")

// SeedVoipModel stores the bundled Opus DNN weights (internal/seed/voipmodel)
// as the system document messages.getVoipModels returns. It is idempotent: a
// persisted document of the right size whose main blob exists is left alone.
func (s *Service) SeedVoipModel(ctx context.Context) (VoipModelSeedStats, error) {
	var stats VoipModelSeedStats
	body := voipmodel.Blob
	if len(body) != voipmodel.Size {
		return stats, fmt.Errorf("bundled voip model is %d bytes, want %d", len(body), voipmodel.Size)
	}
	if sum := sha256.Sum256(body); hex.EncodeToString(sum[:]) != voipmodel.SHA256 {
		return stats, fmt.Errorf("bundled voip model sha256 mismatch")
	}
	docID := voipmodel.DocumentID
	locationKey := fmt.Sprintf("doc:%d", docID)

	if existing, found, err := s.media.GetDocument(ctx, docID); err != nil {
		return stats, err
	} else if found && existing.ID == docID && existing.Size == int64(len(body)) {
		if blob, ok, err := s.media.GetFileBlob(ctx, locationKey); err == nil && ok && blob.Size == int64(len(body)) {
			stats.Skipped = true
			return stats, nil
		}
	}

	objectKey, err := s.blobs.Put(ctx, body)
	if err != nil {
		return stats, err
	}
	if err := s.media.PutFileBlob(ctx, domain.FileBlob{
		LocationKey: locationKey,
		Backend:     domain.MediaBackend(s.blobs.Name()),
		ObjectKey:   objectKey,
		Size:        int64(len(body)),
		MimeType:    voipmodel.MimeType,
	}); err != nil {
		return stats, err
	}
	doc := domain.Document{
		ID:            docID,
		AccessHash:    voipmodel.DocumentAccessHash,
		FileReference: append([]byte(nil), voipModelFileReference...),
		Date:          int(time.Now().Unix()),
		MimeType:      voipmodel.MimeType,
		Size:          int64(len(body)),
		DCID:          s.dc,
		Attributes: []domain.DocumentAttribute{
			{Kind: domain.DocAttrFilename, FileName: voipmodel.FileName},
		},
	}
	if err := s.media.PutDocument(ctx, doc); err != nil {
		return stats, err
	}
	stats.Imported = true
	return stats, nil
}
