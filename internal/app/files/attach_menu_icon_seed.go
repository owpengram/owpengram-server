package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/seed/attachmenuicon"
)

// attachMenuIconFileReference is a fixed reference for the icon document; the
// server does not check file references on upload.getFile.
var attachMenuIconFileReference, _ = hex.DecodeString("2154a70d49a5a2108501cf2e1574928045")

// SeedAttachMenuIcon stores the bundled default attachment-menu icon
// (internal/seed/attachmenuicon) as a system document. messages.getAttachMenuBots
// sends it for bots without an icon of their own. Idempotent: a stored
// document of the right size whose blob exists is left alone. Reports whether
// it wrote anything.
func (s *Service) SeedAttachMenuIcon(ctx context.Context) (bool, error) {
	body := attachmenuicon.SVG
	if sum := sha256.Sum256(body); hex.EncodeToString(sum[:]) != attachmenuicon.SHA256 {
		return false, fmt.Errorf("bundled attach menu icon sha256 mismatch")
	}
	docID := attachmenuicon.DocumentID
	locationKey := fmt.Sprintf("doc:%d", docID)
	size := int64(len(body))

	if existing, found, err := s.media.GetDocument(ctx, docID); err != nil {
		return false, err
	} else if found && existing.Size == size && existing.MimeType == attachmenuicon.MimeType {
		if blob, ok, err := s.media.GetFileBlob(ctx, locationKey); err == nil && ok && blob.Size == size {
			return false, nil
		}
	}

	objectKey, err := s.blobs.Put(ctx, body)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(body)
	if err := s.media.PutFileBlob(ctx, domain.FileBlob{
		LocationKey: locationKey,
		Backend:     domain.MediaBackend(s.blobs.Name()),
		ObjectKey:   objectKey,
		Size:        size,
		SHA256:      sum[:],
		MimeType:    attachmenuicon.MimeType,
	}); err != nil {
		return false, err
	}
	s.prewarmSmallBlob(objectKey, body)
	if err := s.media.PutDocument(ctx, domain.Document{
		ID:            docID,
		AccessHash:    attachmenuicon.DocumentAccessHash,
		FileReference: append([]byte(nil), attachMenuIconFileReference...),
		Date:          int(time.Now().Unix()),
		MimeType:      attachmenuicon.MimeType,
		Size:          size,
		DCID:          s.dc,
		Attributes: []domain.DocumentAttribute{
			{Kind: domain.DocAttrFilename, FileName: attachmenuicon.FileName},
		},
	}); err != nil {
		return false, err
	}
	return true, nil
}
