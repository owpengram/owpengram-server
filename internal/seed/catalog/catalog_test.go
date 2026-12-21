package catalog

import (
	"strings"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/seed/categoryicons"
)

// TestSeededCatalogsLoaded 验证 go:embed 的官方目录数据被正确解析、非空。
// 内容由 cmd/catalogfetch 拉取;数字是下界,重拉变多不会让测试失败。
func TestSeededCatalogsLoaded(t *testing.T) {
	cs := Countries()
	if len(cs.Countries) < 200 {
		t.Fatalf("countries = %d, want >= 200 (official ~235)", len(cs.Countries))
	}
	if cs.Hash == 0 {
		t.Fatalf("countries hash = 0, want stable nonzero")
	}
	var cnHasPattern bool
	for _, c := range cs.Countries {
		if c.ISO2 == "CN" {
			for _, cc := range c.CountryCodes {
				if cc.CountryCode == "86" && len(cc.Patterns) > 0 {
					cnHasPattern = true
				}
			}
		}
	}
	if !cnHasPattern {
		t.Fatalf("CN(+86) missing phone pattern")
	}

	tzs, tzHash := Timezones()
	if len(tzs) < 100 {
		t.Fatalf("timezones = %d, want >= 100 (official ~419)", len(tzs))
	}
	if tzHash == 0 {
		t.Fatalf("timezones hash = 0")
	}

	groups, gHash := EmojiGroups()
	if len(groups) == 0 || gHash == 0 {
		t.Fatalf("emoji groups = %d hash=%d, want non-empty", len(groups), gHash)
	}
	if len(groups[0].Emoticons) == 0 {
		t.Fatalf("emoji group %q has no emoticons", groups[0].Title)
	}

	set, ok := EmojiKeywords("en")
	if !ok || set.Version == 0 || len(set.Keywords) < 1000 {
		t.Fatalf("en emoji keywords ok=%v version=%d count=%d, want seeded (official ~4286)", ok, set.Version, len(set.Keywords))
	}
}

func TestEmojiGroupStripsResolveTheirIcons(t *testing.T) {
	if err := EmojiGroupsError(); err != nil {
		t.Fatalf("EmojiGroupsError: %v", err)
	}
	for name, get := range map[string]func() ([]EmojiGroup, int){
		"emoji":         EmojiGroups,
		"sticker":       EmojiStickerGroups,
		"status":        EmojiStatusGroups,
		"profile photo": EmojiProfilePhotoGroups,
	} {
		groups, hash := get()
		if len(groups) == 0 || hash == 0 {
			t.Fatalf("%s groups = %d hash=%d, want non-empty", name, len(groups), hash)
		}
		for _, g := range groups {
			ic, ok := categoryicons.ByName(g.Icon)
			if !ok || g.IconEmojiID != ic.DocumentID() {
				t.Errorf("%s group %q: icon %q id %d does not resolve to a category icon", name, g.Title, g.Icon, g.IconEmojiID)
			}
			if g.Kind != EmojiGroupKindPremium && len(g.Emoticons) == 0 {
				t.Errorf("%s group %q has no emoticons", name, g.Title)
			}
			for _, e := range g.Emoticons {
				if strings.ContainsRune(e, '\uFE0F') || strings.TrimSpace(e) != e || e == "" {
					t.Errorf("%s group %q: emoticon %q must be a bare emoji without VS16", name, g.Title, e)
				}
			}
		}
	}
}

// The GIF panel's category strip is the emoji strip, and GIFs are
// auto-sorted into categories by these titles (domain.GifCatalogCategories,
// gif_catalog.category): the titles and order must stay as they are.
func TestEmojiGroupTitlesAreTheGifCategories(t *testing.T) {
	groups, _ := EmojiGroups()
	if len(groups) != len(domain.GifCatalogCategories) {
		t.Fatalf("emoji groups = %d, GIF categories = %d", len(groups), len(domain.GifCatalogCategories))
	}
	for i, g := range groups {
		if g.Title != domain.GifCatalogCategories[i] || g.Kind != EmojiGroupKindNormal {
			t.Errorf("emoji group %d = %q (%q), want GIF category %q", i, g.Title, g.Kind, domain.GifCatalogCategories[i])
		}
	}
}
