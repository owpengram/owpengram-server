// Package gifpack implements GIF packs: a pack.json manifest plus the
// canonical MP4 files it lists, imported into the GIF catalog the built-in
// @gif inline bot serves for the client's GIF picker. A pack is the only
// source of a GIF's category: every GIF names its picker category
// explicitly, nothing is guessed from titles.
//
// Packs are versioned. The server remembers which version of each pack it
// imported (gif_packs); an unchanged pack is skipped on restart, a newer
// version upgrades the catalog in place (new GIFs added, changed ones
// replaced, dropped ones removed), and an older one is ignored. The format
// is documented in docs/gif-packs.md; the project's own packs live in the
// owpengram-gifpacks repository.
package gifpack

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"

	"telesrv/internal/domain"
)

// FormatVersion is the only manifest "format" this server reads.
const FormatVersion = 1

// ManifestFile is the manifest's name at the root of a pack.
const ManifestFile = "pack.json"

// MaxFileSize is the largest GIF file (MP4) a pack may carry: 50 MB, the same
// ceiling as an admin-panel GIF upload (domain.MaxGifCatalogUploadSize). The
// pack repository's checker and gifpack-build enforce the same number
// (owpengram-gifpacks internal/format.MaxFileSize); a pack breaking it is
// refused as a whole, before anything is imported.
const MaxFileSize = domain.MaxGifCatalogUploadSize

// maxManifestBytes bounds pack.json itself.
const maxManifestBytes = 8 << 20

// Manifest is a parsed pack.json.
type Manifest struct {
	Format      int    `json:"format"`
	PackID      string `json:"pack_id"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	Author      string `json:"author,omitempty"`
	Description string `json:"description,omitempty"`
	// Gifs are listed in picker order: a GIF's position is its sort order.
	Gifs []Gif `json:"gifs"`

	// sha256 is the hex digest of the raw pack.json bytes (set by
	// ParseManifest), recorded with the imported version.
	sha256 string
}

// SHA256 is the hex digest of the raw pack.json this manifest was parsed from.
func (m Manifest) SHA256() string { return m.sha256 }

// Gif is one GIF of a pack.
type Gif struct {
	// ID is the GIF's stable id inside its pack. It must never be reused for
	// a different GIF: an upgrade matches catalog entries by it.
	ID    string `json:"id"`
	Title string `json:"title"`
	// Category is one of domain.GifCatalogCategories (the picker's emotion
	// groups, see internal/seed/catalog/emoji_groups.json).
	Category string `json:"category"`
	// File is the GIF's path inside the pack: a silent H.264 MP4
	// (yuv420p, faststart), the form clients play as a GIF.
	File string `json:"file"`
	// SHA256 is the hex digest of File. It is verified on import and is how
	// an import recognises a GIF the catalog already holds.
	SHA256   string  `json:"sha256"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Duration float64 `json:"duration"`
	// Enabled defaults to true; false imports the GIF hidden.
	Enabled *bool `json:"enabled,omitempty"`
}

// IsEnabled reports the GIF's initial enabled state (default true).
func (g Gif) IsEnabled() bool { return g.Enabled == nil || *g.Enabled }

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ParseManifest decodes and validates a pack.json. It checks everything that
// can be checked without the media: ids, categories, paths, digests and
// dimensions. File contents are verified on import.
func ParseManifest(data []byte) (Manifest, error) {
	if len(data) > maxManifestBytes {
		return Manifest{}, fmt.Errorf("pack.json exceeds %d bytes", maxManifestBytes)
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("parse pack.json: %w", err)
	}
	if m.Format != FormatVersion {
		return Manifest{}, fmt.Errorf("pack.json: format %d is not supported (want %d)", m.Format, FormatVersion)
	}
	if !idPattern.MatchString(m.PackID) {
		return Manifest{}, fmt.Errorf("pack.json: pack_id %q must be 1-64 chars of a-z, 0-9, '-', '_'", m.PackID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return Manifest{}, fmt.Errorf("pack %s: name is required", m.PackID)
	}
	if m.Version < 1 {
		return Manifest{}, fmt.Errorf("pack %s: version must be >= 1", m.PackID)
	}
	if len(m.Gifs) == 0 {
		return Manifest{}, fmt.Errorf("pack %s: at least one gif is required", m.PackID)
	}
	if len(m.Gifs) > domain.MaxGifCatalogSize {
		return Manifest{}, fmt.Errorf("pack %s: %d gifs exceed the catalog limit of %d", m.PackID, len(m.Gifs), domain.MaxGifCatalogSize)
	}
	ids := make(map[string]bool, len(m.Gifs))
	files := make(map[string]bool, len(m.Gifs))
	digests := make(map[string]string, len(m.Gifs))
	for i, g := range m.Gifs {
		where := fmt.Sprintf("pack %s: gifs[%d]", m.PackID, i)
		if !idPattern.MatchString(g.ID) {
			return Manifest{}, fmt.Errorf("%s: id %q must be 1-64 chars of a-z, 0-9, '-', '_'", where, g.ID)
		}
		if ids[g.ID] {
			return Manifest{}, fmt.Errorf("%s: duplicate id %q", where, g.ID)
		}
		ids[g.ID] = true
		where = fmt.Sprintf("pack %s: gif %q", m.PackID, g.ID)
		title := strings.TrimSpace(g.Title)
		if title == "" || len(title) > domain.MaxGifCatalogTitleLen {
			return Manifest{}, fmt.Errorf("%s: title must be 1-%d bytes", where, domain.MaxGifCatalogTitleLen)
		}
		if g.Category == "" || !domain.ValidGifCatalogCategory(g.Category) {
			return Manifest{}, fmt.Errorf("%s: category %q is not one of %s", where, g.Category, strings.Join(domain.GifCatalogCategories, ", "))
		}
		file, err := cleanAssetPath(g.File)
		if err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", where, err)
		}
		if !strings.EqualFold(path.Ext(file), ".mp4") {
			return Manifest{}, fmt.Errorf("%s: file %q must be an .mp4", where, g.File)
		}
		if files[file] {
			return Manifest{}, fmt.Errorf("%s: file %q is listed twice", where, g.File)
		}
		files[file] = true
		m.Gifs[i].File = file
		if !sha256Pattern.MatchString(g.SHA256) {
			return Manifest{}, fmt.Errorf("%s: sha256 must be 64 lowercase hex characters", where)
		}
		if other, dup := digests[g.SHA256]; dup {
			return Manifest{}, fmt.Errorf("%s: same file content as gif %q", where, other)
		}
		digests[g.SHA256] = g.ID
		if g.Width <= 0 || g.Height <= 0 || g.Width > 4096 || g.Height > 4096 {
			return Manifest{}, fmt.Errorf("%s: width and height must be 1-4096", where)
		}
		if g.Duration <= 0 || g.Duration > 600 {
			return Manifest{}, fmt.Errorf("%s: duration must be in (0, 600] seconds", where)
		}
		m.Gifs[i].Title = title
	}
	sum := sha256.Sum256(data)
	m.sha256 = hex.EncodeToString(sum[:])
	return m, nil
}

// cleanAssetPath normalises a pack-relative path and refuses anything that
// could escape the pack (absolute paths, "..", backslashes).
func cleanAssetPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("file is required")
	}
	if strings.Contains(p, "\\") || strings.HasPrefix(p, "/") || strings.Contains(p, ":") {
		return "", fmt.Errorf("file %q must be a relative forward-slash path", p)
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("file %q escapes the pack", p)
	}
	return clean, nil
}
