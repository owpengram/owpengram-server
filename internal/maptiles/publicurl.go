package maptiles

import "strings"

// PublicURLInput is what PublicURLTemplate derives the client-facing tile URL
// template from.
type PublicURLInput struct {
	// Enabled is TELESRV_MAP_TILES_ENABLED.
	Enabled bool
	// Override is TELESRV_MAP_TILE_PUBLIC_URL, used verbatim when set.
	Override string
	// PublicBaseURL is TELESRV_PUBLIC_BASE_URL (already validated).
	PublicBaseURL string
	// PublicWebServed is true when this server runs the public link Web
	// listener (TELESRV_PUBLIC_LINK_WEB_ADDR), which is what PublicBaseURL is
	// expected to reach through the reverse proxy.
	PublicWebServed bool
	// DefaultPublicBaseURL is the code default of TELESRV_PUBLIC_BASE_URL:
	// the project website, which never serves tiles for an installation.
	DefaultPublicBaseURL string
}

// PublicURLTemplate is the absolute tile URL template clients use, e.g.
// "https://me.owpengram.org/maptiles/{z}/{x}/{y}.png", or "" when tiles are
// off or the server's public address is unknown.
func PublicURLTemplate(in PublicURLInput) string {
	if !in.Enabled {
		return ""
	}
	if override := strings.TrimSpace(in.Override); override != "" {
		return override
	}
	base := strings.TrimRight(strings.TrimSpace(in.PublicBaseURL), "/")
	if base == "" || !in.PublicWebServed {
		return ""
	}
	if def := strings.TrimRight(strings.TrimSpace(in.DefaultPublicBaseURL), "/"); def != "" && strings.EqualFold(base, def) {
		return ""
	}
	return base + PathTemplate
}
