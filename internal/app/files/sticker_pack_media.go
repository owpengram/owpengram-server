package files

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"time"

	"telesrv/internal/domain"
)

// This file is the files-service side of sticker packs
// (internal/app/stickerpack): it stores a pack's documents the way the old
// sticker seed did (blob doc:<id>, inline "m" preview mirrored to
// doc:<id>:m, the document row), keeps the sticker set cache in step and
// serves the system pack's message effects.

// PutStickerPackDocument stores one pack document under its pinned id. The
// document row (attributes, thumbs, date) is always rewritten from the pack;
// the file bytes only when in.Data is set (a new document, or one whose bytes
// went missing). It never deletes anything.
func (s *Service) PutStickerPackDocument(ctx context.Context, in domain.StickerPackDocument) (domain.Document, error) {
	if s == nil || s.media == nil || s.blobs == nil {
		return domain.Document{}, fmt.Errorf("files service is not configured")
	}
	if in.ID == 0 {
		return domain.Document{}, fmt.Errorf("sticker pack document without id")
	}
	attrs := in.Attributes
	if in.RawAttributes != nil {
		parsed := make([]seedAttrJSON, 0, len(*in.RawAttributes))
		for i, raw := range *in.RawAttributes {
			var a seedAttrJSON
			if err := json.Unmarshal(raw, &a); err != nil {
				return domain.Document{}, fmt.Errorf("document %d: attributes[%d]: %w", in.ID, i, err)
			}
			parsed = append(parsed, a)
		}
		attrs = seedDocumentAttributes(parsed)
	}
	thumbs := make([]domain.PhotoSize, 0, len(in.RawInlineThumbs)+1)
	for i, raw := range in.RawInlineThumbs {
		var t seedThumbJSON
		if err := json.Unmarshal(raw, &t); err != nil {
			return domain.Document{}, fmt.Errorf("document %d: inline_thumbs[%d]: %w", in.ID, i, err)
		}
		ps, downloadable := seedPhotoSize(t)
		if ps.Kind == "" || downloadable || ps.Type == seedBundledDocumentThumbType {
			continue // the "m" raster preview is always the pack's thumb file
		}
		thumbs = append(thumbs, ps)
	}
	if len(in.Thumb) > 0 {
		w, h := 128, 128
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(in.Thumb)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			w, h = cfg.Width, cfg.Height
		}
		ps := seedInlineCachedDocumentThumb(domain.PhotoSize{
			Kind: domain.PhotoSizeKindDefault, Type: seedBundledDocumentThumbType, W: w, H: h, Size: len(in.Thumb),
		}, in.Thumb)
		if ps.Kind != domain.PhotoSizeKindCached {
			// Over the inline limit (the format forbids it, but stay safe):
			// a plain downloadable thumb.
			if err := s.putBlob(ctx, fmt.Sprintf("doc:%d:%s", in.ID, ps.Type), in.Thumb, seedThumbMimeType(in.Thumb)); err != nil {
				return domain.Document{}, err
			}
		}
		thumbs = append(thumbs, ps)
	}
	date := in.Date
	if date == 0 {
		date = int(time.Now().Unix())
	}
	doc := domain.Document{
		ID:            in.ID,
		AccessHash:    in.AccessHash,
		FileReference: append([]byte(nil), in.FileReference...),
		Date:          date,
		MimeType:      in.MimeType,
		Size:          in.Size,
		DCID:          s.dc,
		Attributes:    attrs,
		Thumbs:        thumbs,
	}
	if in.Data != nil {
		if err := s.putBlob(ctx, fmt.Sprintf("doc:%d", in.ID), in.Data, in.MimeType); err != nil {
			return domain.Document{}, err
		}
		doc.Size = int64(len(in.Data))
	}
	var stats SeedStats
	if err := s.ensureSeedCachedThumbBlobs(ctx, doc, &stats); err != nil {
		return domain.Document{}, err
	}
	if err := s.media.PutDocument(ctx, doc); err != nil {
		return domain.Document{}, err
	}
	return doc, nil
}

func (s *Service) putBlob(ctx context.Context, locationKey string, data []byte, mimeType string) error {
	objectKey, err := s.blobs.Put(ctx, data)
	if err != nil {
		return err
	}
	if err := s.media.PutFileBlob(ctx, domain.FileBlob{
		LocationKey: locationKey,
		Backend:     domain.MediaBackend(s.blobs.Name()),
		ObjectKey:   objectKey,
		Size:        int64(len(data)),
		MimeType:    mimeType,
	}); err != nil {
		return err
	}
	s.prewarmSmallBlob(objectKey, data)
	return nil
}

// CacheStickerPackSet refreshes the cached copy of a set a pack import just
// wrote, so the next getStickerSet serves the new content without waiting
// for the cache to expire.
func (s *Service) CacheStickerPackSet(set domain.StickerSet, docs []domain.Document) {
	if s == nil || s.stickerSetCache == nil {
		return
	}
	s.deleteCachedStickerSet(set)
	s.stickerSetCache.put(set, orderDocuments(docs, set.DocumentIDs))
}

// DropCachedStickerSet forgets a set a pack import or removal deleted.
func (s *Service) DropCachedStickerSet(set domain.StickerSet) {
	if s == nil || s.stickerSetCache == nil {
		return
	}
	s.deleteCachedStickerSet(set)
}

// SetAvailableEffects replaces the message effects catalog
// (messages.getAvailableEffects) with the system pack's.
func (s *Service) SetAvailableEffects(effects []domain.AvailableEffect) {
	if s == nil {
		return
	}
	out := append([]domain.AvailableEffect(nil), effects...)
	for i := range out {
		out[i].Order = i
	}
	s.effectsMu.Lock()
	s.effects = out
	s.effectsHash = effectsCatalogHash(out)
	s.effectsMu.Unlock()
}
