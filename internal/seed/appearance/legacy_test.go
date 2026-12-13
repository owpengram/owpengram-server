package appearance

import "testing"

// TestLegacyCatalogs: every archived default set parses and has wallpapers
// with ids, so app/wallpapers.Gallery can archive it.
func TestLegacyCatalogs(t *testing.T) {
	legacy := Legacy()
	if len(legacy) == 0 {
		t.Fatal("no legacy catalog embedded")
	}
	for i, catalog := range legacy {
		if len(catalog.Wallpapers) == 0 {
			t.Fatalf("legacy catalog %d has no wallpapers", i)
		}
		for _, wp := range catalog.Wallpapers {
			if wp.ID == 0 {
				t.Fatalf("legacy catalog %d: wallpaper without id", i)
			}
		}
	}
}

func TestThemeWallpaperAliases(t *testing.T) {
	a := Wallpaper{ID: 1, AccessHash: 2, Slug: "a"}
	b := Wallpaper{ID: 3, AccessHash: 4, Slug: "b"}
	c := Catalog{ChatThemes: []ChatTheme{
		{Slug: "one", Settings: []ThemeSettings{{Wallpaper: a}, {Wallpaper: a}}},
		{Slug: "mixed", Settings: []ThemeSettings{{Wallpaper: a}, {Wallpaper: b}}},
		{Slug: "twice", Settings: []ThemeSettings{{Wallpaper: a}}},
		{Slug: "twice", Settings: []ThemeSettings{{Wallpaper: b}}},
		{Slug: "nofile", Settings: []ThemeSettings{{Wallpaper: Wallpaper{ID: 5}}}},
		{Slug: "", Settings: []ThemeSettings{{Wallpaper: a}}},
	}}
	got := c.ThemeWallpaperAliases()
	if len(got) != 1 || got["one"].ID != 1 {
		t.Fatalf("aliases = %+v, want only one -> 1", got)
	}
}
