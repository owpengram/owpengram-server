package miniapps

import (
	"net/url"
	"strings"
)

const (
	// PathPrefix is everything this package serves.
	PathPrefix = "/miniapps/"
	// BotFatherPath is the @BotFather mini app page.
	BotFatherPath = "/miniapps/botfather/"
	// PremiumPath is the @PremiumBot mini app page.
	PremiumPath = "/miniapps/premium/"
	// MenuButtonText is the menu button label of the built-in bots.
	MenuButtonText = "Open"
)

// PublicURLInput is what PublicBaseURL derives the client-facing mini app
// origin from. It follows the map tile rule (internal/maptiles), plus https:
// clients only open https web views.
type PublicURLInput struct {
	// Enabled is TELESRV_BUILTIN_MINIAPPS_ENABLED.
	Enabled bool
	// PublicBaseURL is TELESRV_PUBLIC_BASE_URL (already validated).
	PublicBaseURL string
	// PublicWebServed is true when this server runs the public link Web
	// listener (TELESRV_PUBLIC_LINK_WEB_ADDR), which PublicBaseURL is
	// expected to reach through the reverse proxy.
	PublicWebServed bool
	// DefaultPublicBaseURL is the code default of TELESRV_PUBLIC_BASE_URL:
	// the project website, which never serves an installation's mini apps.
	DefaultPublicBaseURL string
}

// PublicBaseURL is the absolute https base the mini app URLs hang off, e.g.
// "https://me.owpengram.org", or "" when the mini apps are off or the
// server's public address is unknown or not https.
func PublicBaseURL(in PublicURLInput) string {
	if !in.Enabled || !in.PublicWebServed {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(in.PublicBaseURL), "/")
	if base == "" {
		return ""
	}
	if def := strings.TrimRight(strings.TrimSpace(in.DefaultPublicBaseURL), "/"); def != "" && strings.EqualFold(base, def) {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return base
}

// BotFatherURL is the @BotFather mini app URL under base ("" when base is "").
func BotFatherURL(base string) string {
	if base == "" {
		return ""
	}
	return base + BotFatherPath
}

// PremiumURL is the @PremiumBot mini app URL under base ("" when base is "").
func PremiumURL(base string) string {
	if base == "" {
		return ""
	}
	return base + PremiumPath
}

// DesktopWebViewOrigin is the origin tdesktop's embedded webview shell runs
// under: on Linux/Wayland (and other platforms that host the page in the
// shell's iframe) it frames the mini app from https://web.telegram.org, so the
// CSP must allow it or the panel stays blank.
const DesktopWebViewOrigin = "https://web.telegram.org"

// FrameAncestors turns configured URLs (the web client base URL, the
// WebSocket allowed origins) into CSP frame-ancestors sources: scheme://host
// only, http(s) only, deduplicated; "*" and anything unparsable is dropped.
func FrameAncestors(urls ...string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, raw := range urls {
		raw = strings.TrimSpace(raw)
		if raw == "" || raw == "*" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || strings.ContainsAny(u.Host, " ;,'\"*") {
			continue
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "https" && scheme != "http" {
			continue
		}
		origin := scheme + "://" + strings.ToLower(u.Host)
		if _, ok := seen[origin]; ok {
			continue
		}
		seen[origin] = struct{}{}
		out = append(out, origin)
	}
	return out
}
