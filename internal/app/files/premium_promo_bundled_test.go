package files

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// data/premium-promo ships in git and in every release archive; it must
// import as-is.
func TestBundledPremiumPromoSeedImports(t *testing.T) {
	root := filepath.Join("..", "..", "..", "data", "premium-promo")
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	svc := NewService(newFakeMediaStore(), blobs, 2, WithVideoThumbnailer(nil), WithGIFTranscoder(nil))
	stats, err := svc.SeedPremiumPromo(context.Background(), root)
	if err != nil {
		t.Fatalf("SeedPremiumPromo(%s): %v", root, err)
	}
	if stats.Skipped || stats.Videos != 31 {
		t.Fatalf("bundled premium promo stats = %+v, want 31 imported videos", stats)
	}
	catalog, found, err := svc.PremiumPromo(context.Background())
	if err != nil || !found || len(catalog.Videos) != 31 {
		t.Fatalf("bundled premium promo catalog found=%v videos=%d err=%v", found, len(catalog.Videos), err)
	}
}

// The missing-directory warning is printed on Windows consoles whose code
// page is not UTF-8: it has to be plain ASCII to stay readable there.
func TestPremiumPromoMissingDirWarningIsASCII(t *testing.T) {
	core, logs := observer.New(zapcore.WarnLevel)
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	svc := NewService(newFakeMediaStore(), blobs, 2, WithVideoThumbnailer(nil), WithGIFTranscoder(nil), WithLogger(zap.New(core)))
	if _, err := svc.SeedPremiumPromo(context.Background(), filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Fatalf("SeedPremiumPromo(missing): %v", err)
	}
	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("warnings = %d, want 1", len(entries))
	}
	message := entries[0].Message
	if !strings.Contains(message, "Premium promo seed directory not found") {
		t.Fatalf("warning = %q", message)
	}
	for _, r := range message {
		if r > unicode.MaxASCII {
			t.Fatalf("warning %q has non-ASCII %q", message, r)
		}
	}
}
