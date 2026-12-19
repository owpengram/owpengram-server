package rpc

import (
	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave3-paidmedia: messageMediaPaidMedia. The projection fails closed: a
// paid media renders as blurred previews (messageExtendedMediaPreview: size,
// stripped thumbnail, video duration) unless the domain value was unlocked
// for the viewer (domain.WithPaidMediaUnlocked). Nothing that identifies the
// files themselves is ever part of a preview.

func tgPaidMediaMedia(p *domain.MessagePaidMedia) tg.MessageMediaClass {
	if p == nil || len(p.Items) == 0 {
		return &tg.MessageMediaEmpty{}
	}
	return &tg.MessageMediaPaidMedia{StarsAmount: p.Stars, ExtendedMedia: tgPaidMediaExtended(p)}
}

// tgPaidMediaExtended is the extended_media vector of a paid media: the real
// media when unlocked, previews otherwise.
func tgPaidMediaExtended(p *domain.MessagePaidMedia) []tg.MessageExtendedMediaClass {
	out := make([]tg.MessageExtendedMediaClass, 0, len(p.Items))
	for i := range p.Items {
		item := &p.Items[i]
		if p.Unlocked && item.Kind != domain.MessageMediaKindPaidMedia {
			out = append(out, &tg.MessageExtendedMedia{Media: tgMessageMedia(item)})
			continue
		}
		out = append(out, tgExtendedMediaPreview(item))
	}
	return out
}

// tgExtendedMediaPreview is what a viewer who has not bought the media sees.
func tgExtendedMediaPreview(item *domain.MessageMedia) *tg.MessageExtendedMediaPreview {
	out := &tg.MessageExtendedMediaPreview{}
	w, h, duration, stripped := paidMediaPreviewInfo(item)
	if w > 0 && h > 0 {
		out.SetW(w)
		out.SetH(h)
	}
	if len(stripped) > 0 {
		out.SetThumb(&tg.PhotoStrippedSize{Type: "i", Bytes: append([]byte(nil), stripped...)})
	}
	if duration > 0 {
		out.SetVideoDuration(duration)
	}
	return out
}

// paidMediaPreviewInfo reads the size, duration and stripped thumbnail of a
// paid media item: the only things a locked preview shows.
func paidMediaPreviewInfo(item *domain.MessageMedia) (w, h, duration int, stripped []byte) {
	if item == nil {
		return 0, 0, 0, nil
	}
	pick := func(sizes []domain.PhotoSize) {
		for _, size := range sizes {
			switch size.Kind {
			case domain.PhotoSizeKindStripped:
				if len(stripped) == 0 {
					stripped = size.Bytes
				}
			case domain.PhotoSizeKindDefault, domain.PhotoSizeKindProgressive, "":
				if size.W*size.H > w*h && item.Kind == domain.MessageMediaKindPhoto {
					w, h = size.W, size.H
				}
			}
		}
	}
	switch item.Kind {
	case domain.MessageMediaKindPhoto:
		if item.Photo != nil {
			pick(item.Photo.Sizes)
		}
	case domain.MessageMediaKindDocument:
		if item.Document != nil {
			pick(item.Document.Thumbs)
			for _, attr := range item.Document.Attributes {
				if attr.Kind == domain.DocAttrVideo {
					w, h, duration = attr.W, attr.H, int(attr.Duration+0.5)
					break
				}
			}
		}
	}
	return w, h, duration, stripped
}
