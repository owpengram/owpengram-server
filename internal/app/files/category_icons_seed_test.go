package files

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/seed/categoryicons"
)

func TestSeedCategoryIconsCreatesTintableCustomEmoji(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	svc := NewService(media, blobs, 2)

	n, err := svc.SeedCategoryIcons(ctx)
	if err != nil {
		t.Fatalf("SeedCategoryIcons: %v", err)
	}
	if n != len(categoryicons.Icons) {
		t.Fatalf("seeded %d icons, want %d", n, len(categoryicons.Icons))
	}
	built, err := categoryicons.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, ic := range built {
		doc, ok, err := media.GetDocument(ctx, ic.DocumentID())
		if err != nil || !ok {
			t.Fatalf("%s: document %d missing (err %v)", ic.Name, ic.DocumentID(), err)
		}
		if doc.MimeType != "application/x-tgsticker" || doc.Size != int64(len(ic.TGS)) || doc.DCID != 2 || doc.AccessHash != ic.AccessHash() {
			t.Errorf("%s: document = %+v", ic.Name, doc)
		}
		var custom *domain.DocumentAttribute
		for i := range doc.Attributes {
			if doc.Attributes[i].Kind == domain.DocAttrCustomEmoji {
				custom = &doc.Attributes[i]
			}
		}
		// text_color makes every client tint the icon with the theme colour.
		if custom == nil || !custom.TextColor || !custom.Free || custom.Alt != ic.Alt {
			t.Errorf("%s: custom emoji attribute = %+v, want free text-colour %q", ic.Name, custom, ic.Alt)
		}
		blob, ok, err := media.GetFileBlob(ctx, fmt.Sprintf("doc:%d", ic.DocumentID()))
		if err != nil || !ok {
			t.Fatalf("%s: main blob missing (err %v)", ic.Name, err)
		}
		data, err := blobs.Get(ctx, blob.ObjectKey)
		if err != nil || !bytes.Equal(data, ic.TGS) {
			t.Errorf("%s: stored bytes differ from the icon's .tgs (err %v)", ic.Name, err)
		}
		if len(doc.Thumbs) != 1 || doc.Thumbs[0].Type != "m" {
			t.Fatalf("%s: thumbs = %+v, want one raster m thumb", ic.Name, doc.Thumbs)
		}
		thumb, ok, err := media.GetFileBlob(ctx, fmt.Sprintf("doc:%d:m", ic.DocumentID()))
		if err != nil || !ok {
			t.Fatalf("%s: thumb blob missing (err %v)", ic.Name, err)
		}
		thumbData, err := blobs.Get(ctx, thumb.ObjectKey)
		if err != nil {
			t.Fatalf("%s: thumb bytes: %v", ic.Name, err)
		}
		if img, err := png.Decode(bytes.NewReader(thumbData)); err != nil || img.Bounds().Dx() != categoryIconThumbSize {
			t.Errorf("%s: thumb is not a %dpx PNG (err %v)", ic.Name, categoryIconThumbSize, err)
		}
	}

	again, err := svc.SeedCategoryIcons(ctx)
	if err != nil || again != 0 {
		t.Fatalf("second SeedCategoryIcons = %d, %v; want nothing rewritten", again, err)
	}

	// An icon whose row was lost (or rewritten by an older build) is repaired.
	first := built[0]
	media.mu.Lock()
	delete(media.docs, first.DocumentID())
	media.mu.Unlock()
	repaired, err := svc.SeedCategoryIcons(ctx)
	if err != nil || repaired != 1 {
		t.Fatalf("SeedCategoryIcons after losing %s = %d, %v; want 1 repaired", first.Name, repaired, err)
	}
}
