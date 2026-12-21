package files

import (
	"context"
	"fmt"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/lottieraster"
	"telesrv/internal/seed/categoryicons"
)

// categoryIconThumbSize is the raster "m" thumb edge of a category icon, as
// on Telegram's own .tgs documents.
const categoryIconThumbSize = 128

// categoryIconDate is the documents' date: the day the icons were drawn.
var categoryIconDate = int(time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC).Unix())

// SeedCategoryIcons makes sure every picker category icon
// (internal/seed/categoryicons) exists as a custom-emoji document: a static
// .tgs with text_color, so the clients tint it with the theme's icon colour,
// plus the raster thumb clients draw a frozen sticker from.
//
// It runs on every start and is idempotent: the blob store is
// content-addressed, so re-putting unchanged bytes rewrites nothing, and the
// rows are written only when they differ. Re-putting also restores an icon
// whose bytes were evicted. Returns how many documents it (re)wrote.
func (s *Service) SeedCategoryIcons(ctx context.Context) (int, error) {
	icons, err := categoryicons.All()
	if err != nil {
		return 0, err
	}
	written := 0
	for _, ic := range icons {
		changed, err := s.seedCategoryIcon(ctx, ic)
		if err != nil {
			return written, fmt.Errorf("category icon %s: %w", ic.Name, err)
		}
		if changed {
			written++
		}
	}
	return written, nil
}

func (s *Service) seedCategoryIcon(ctx context.Context, ic categoryicons.Built) (bool, error) {
	id := ic.DocumentID()
	mainKey := fmt.Sprintf("doc:%d", id)
	thumbKey := fmt.Sprintf("doc:%d:m", id)

	objectKey, err := s.blobs.Put(ctx, ic.TGS)
	if err != nil {
		return false, err
	}
	thumbPNG, err := lottieraster.RenderPNG(ic.Lottie, categoryIconThumbSize)
	if err != nil {
		return false, err
	}
	thumbObjectKey, err := s.blobs.Put(ctx, thumbPNG)
	if err != nil {
		return false, err
	}
	backend := domain.MediaBackend(s.blobs.Name())
	wantMain := domain.FileBlob{
		LocationKey: mainKey,
		Backend:     backend,
		ObjectKey:   objectKey,
		Size:        int64(len(ic.TGS)),
		MimeType:    stickerMaterialMimeTGS,
	}
	wantThumb := domain.FileBlob{
		LocationKey: thumbKey,
		Backend:     backend,
		ObjectKey:   thumbObjectKey,
		Size:        int64(len(thumbPNG)),
		MimeType:    "image/png",
	}
	wantDoc := domain.Document{
		ID:         id,
		AccessHash: ic.AccessHash(),
		Date:       categoryIconDate,
		MimeType:   stickerMaterialMimeTGS,
		Size:       int64(len(ic.TGS)),
		DCID:       s.dc,
		Attributes: []domain.DocumentAttribute{
			{Kind: domain.DocAttrCustomEmoji, Alt: ic.Alt, Free: true, TextColor: true},
			{Kind: domain.DocAttrImageSize, W: 512, H: 512},
		},
		Thumbs: []domain.PhotoSize{{
			Kind: domain.PhotoSizeKindDefault, Type: "m",
			W: categoryIconThumbSize, H: categoryIconThumbSize, Size: len(thumbPNG),
		}},
	}

	changed := false
	for _, want := range []domain.FileBlob{wantMain, wantThumb} {
		have, found, err := s.media.GetFileBlob(ctx, want.LocationKey)
		if err != nil {
			return false, err
		}
		if found && have.Backend == want.Backend && have.ObjectKey == want.ObjectKey &&
			have.Size == want.Size && have.MimeType == want.MimeType {
			continue
		}
		if err := s.media.PutFileBlob(ctx, want); err != nil {
			return false, err
		}
		changed = true
	}
	have, found, err := s.media.GetDocument(ctx, id)
	if err != nil {
		return false, err
	}
	if !found || !sameCategoryIconDocument(have, wantDoc) {
		if err := s.media.PutDocument(ctx, wantDoc); err != nil {
			return false, err
		}
		changed = true
	}
	if changed {
		s.prewarmSmallBlob(objectKey, ic.TGS)
		s.prewarmSmallBlob(thumbObjectKey, thumbPNG)
	}
	return changed, nil
}

func sameCategoryIconDocument(a, b domain.Document) bool {
	if a.ID != b.ID || a.AccessHash != b.AccessHash || a.MimeType != b.MimeType ||
		a.Size != b.Size || a.DCID != b.DCID || a.Date != b.Date ||
		len(a.Attributes) != len(b.Attributes) || len(a.Thumbs) != len(b.Thumbs) {
		return false
	}
	for i := range a.Attributes {
		x, y := a.Attributes[i], b.Attributes[i]
		if x.Kind != y.Kind || x.Alt != y.Alt || x.Free != y.Free || x.TextColor != y.TextColor || x.W != y.W || x.H != y.H {
			return false
		}
	}
	for i := range a.Thumbs {
		x, y := a.Thumbs[i], b.Thumbs[i]
		if x.Kind != y.Kind || x.Type != y.Type || x.W != y.W || x.H != y.H || x.Size != y.Size {
			return false
		}
	}
	return true
}
