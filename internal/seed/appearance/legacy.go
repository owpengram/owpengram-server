package appearance

import (
	"embed"
	"encoding/json"
	"io/fs"
	"sort"
	"sync"
)

// legacyFS holds the wallpaper and chat-theme metadata of default catalogs
// earlier builds shipped (no blobs). When default_appearance_seed.json is
// replaced by a new set, a copy of the outgoing one goes here, so the
// wallpapers users installed from it, and its chat-theme slugs, keep
// resolving (app/wallpapers.Gallery archives them in gallery_wallpapers; the
// documents themselves stay in media storage, where the earlier build put
// them).
//
//go:embed legacy/*.json
var legacyFS embed.FS

var (
	legacyOnce     sync.Once
	legacyCatalogs []Catalog
	legacyErr      error
)

// Legacy returns the archived earlier default catalogs, by file name.
func Legacy() []Catalog {
	legacyOnce.Do(func() {
		names, err := fs.Glob(legacyFS, "legacy/*.json")
		if err != nil {
			legacyErr = err
			return
		}
		sort.Strings(names)
		for _, name := range names {
			raw, err := legacyFS.ReadFile(name)
			if err != nil {
				legacyErr = err
				return
			}
			var catalog Catalog
			if err := json.Unmarshal(raw, &catalog); err != nil {
				legacyErr = err
				return
			}
			legacyCatalogs = append(legacyCatalogs, catalog)
		}
	})
	if legacyErr != nil {
		panic(legacyErr)
	}
	return legacyCatalogs
}

// ThemeWallpaperAliases maps the slug of every chat theme whose settings all
// use one and the same file wallpaper to that wallpaper. Android can fall
// back to installing a default theme's wallpaper by the theme slug, so the
// server accepts these slugs as wallpaper slugs. Ambiguous slugs (a theme
// using several wallpapers, or two themes with one slug and different
// wallpapers) are left out.
func (c Catalog) ThemeWallpaperAliases() map[string]Wallpaper {
	out := make(map[string]Wallpaper)
	ambiguous := make(map[string]bool)
	for _, theme := range c.ChatThemes {
		if theme.Slug == "" || len(theme.Settings) == 0 {
			continue
		}
		var themeWallpaper Wallpaper
		ok := true
		for i, settings := range theme.Settings {
			wallpaper := settings.Wallpaper
			if wallpaper.Slug == "" || wallpaper.ID == 0 {
				ok = false
				break
			}
			if i == 0 {
				themeWallpaper = wallpaper
				continue
			}
			if !sameIdentity(themeWallpaper, wallpaper) {
				ok = false
				break
			}
		}
		if !ok {
			ambiguous[theme.Slug] = true
			continue
		}
		if prev, seen := out[theme.Slug]; seen && !sameIdentity(prev, themeWallpaper) {
			ambiguous[theme.Slug] = true
			continue
		}
		out[theme.Slug] = themeWallpaper
	}
	for slug := range ambiguous {
		delete(out, slug)
	}
	return out
}

func sameIdentity(a, b Wallpaper) bool {
	return a.ID == b.ID && a.AccessHash == b.AccessHash && a.Slug == b.Slug
}
