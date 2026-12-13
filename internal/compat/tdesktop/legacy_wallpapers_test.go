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

// TestRestyledChatThemesKeepOldWallpapersResolvable: the chat themes kept
// their identities but got new wallpapers. The wallpapers they used before
// (the legacy catalogs' chat themes) still resolve by id and slug, with their
// old documents, while a theme slug used as a wallpaper alias resolves to the
// theme's current wallpaper.
func TestRestyledChatThemesKeepOldWallpapersResolvable(t *testing.T) {
	current := make(map[string]appearance.ChatTheme)
	for _, ct := range appearance.Default().ChatThemes {
		current[ct.Slug] = ct
	}
	checked := 0
	for _, catalog := range appearance.Legacy() {
		for _, ct := range catalog.ChatThemes {
			for _, s := range ct.Settings {
				wp := s.Wallpaper
				if wp.ID == 0 || wp.Slug == "" {
					continue
				}
				byID, ok := LookupWallPaper(&tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash})
				if !ok {
					t.Fatalf("old chat theme wallpaper %d (%s) does not resolve by id", wp.ID, ct.Emoticon)
				}
				paper, ok := byID.(*tg.WallPaper)
				if !ok || paper.Document.GetID() != wp.Document.ID {
					t.Fatalf("old chat theme wallpaper %d = %#v, want its old document %d", wp.ID, byID, wp.Document.ID)
				}
				// The upstream gallery listed some of these patterns too, under
				// the same slug: any wallpaper with that slug and document will do.
				got, ok := LookupWallPaper(&tg.InputWallPaperSlug{Slug: wp.Slug})
				bySlug, file := got.(*tg.WallPaper)
				if !ok || !file || bySlug.Slug != wp.Slug || bySlug.Document.GetID() != wp.Document.ID {
					t.Fatalf("old chat theme wallpaper slug %q = %#v, want its old document %d", wp.Slug, got, wp.Document.ID)
				}
				checked++
			}
			now, ok := current[ct.Slug]
			if !ok || len(now.Settings) == 0 {
				continue
			}
			want := now.Settings[0].Wallpaper
			got, ok := LookupWallPaper(&tg.InputWallPaperSlug{Slug: ct.Slug})
			if !ok || got.GetID() != want.ID {
				t.Fatalf("theme slug alias %q = %v, want the current wallpaper %d", ct.Slug, got, want.ID)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no legacy chat theme wallpapers checked")
	}
}
