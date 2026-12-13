package tdesktop

import (
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/seed/appearance"
)

// TestLegacyWallPapersResolve: every wallpaper of an earlier default set
// (appearance.Legacy) keeps resolving by id and by slug, so installs of it
// survive a swap of the embedded default set; and the list hash is derived
// from the list.
func TestLegacyWallPapersResolve(t *testing.T) {
	for _, catalog := range appearance.Legacy() {
		for _, wp := range catalog.Wallpapers {
			if wp.ID == 0 || wp.AccessHash == 0 {
				continue
			}
			got, ok := LookupWallPaper(&tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash})
			if !ok || got.GetID() != wp.ID {
				t.Fatalf("legacy wallpaper %d does not resolve by id", wp.ID)
			}
			if wp.Slug == "" {
				continue
			}
			if got, ok := LookupWallPaper(&tg.InputWallPaperSlug{Slug: wp.Slug}); !ok || got.GetID() == 0 {
				t.Fatalf("legacy slug %q does not resolve", wp.Slug)
			}
		}
	}
	hash := DefaultWallPapersHash()
	if hash <= 0 || hash != DefaultWallPapersHash() {
		t.Fatalf("DefaultWallPapersHash = %d, want a stable positive value", hash)
	}
	if got, ok := WallPapers(0).(*tg.AccountWallPapers); !ok || got.Hash != hash {
		t.Fatalf("WallPapers(0) hash = %v, want %d", got, hash)
	}
}
