package config

import (
	"net/url"
	"strings"

	"telesrv/internal/links"
)

// cryptoPayCheckoutBaseURL picks the origin of the crypto checkout page
// (<base>/pay/<token>, the url of the apps' payment form).
//
// The public base URL is the server's t.me alias: Telegram Desktop closes a
// payment WebView as soon as it navigates to an address it can convert to an
// internal link, and the OwpenGram apps convert every https URL on the
// server's own link host. So the default is the web client's address when one
// was set on purpose (non-empty, its host differs from the public base URL's):
// the web client's listener serves /pay/ as well. Without one it stays the
// public base URL, as before; the built-in web client default is a hosted
// OwpenGram address, never a self-hosted server's.
//
// raw and rawWeb are TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL and
// TELESRV_PUBLIC_WEB_BASE_URL as written ("" when unset); webBaseURL and
// publicBaseURL are the validated settings. Crypto settings never stop the
// server: an unusable raw value falls back to the default and comes back as a
// problem for the log and the admin panel.
func cryptoPayCheckoutBaseURL(raw, rawWeb, webBaseURL, publicBaseURL string) (string, string) {
	def := publicBaseURL
	if strings.TrimSpace(rawWeb) != "" && webBaseURL != "" {
		if origin, ok := checkoutOrigin(webBaseURL); ok && !strings.EqualFold(urlHostname(origin), urlHostname(publicBaseURL)) {
			def = origin
		}
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def, ""
	}
	validated, err := links.ValidateBaseURL(raw)
	if err != nil {
		return def, "TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL: " + err.Error() + "; using " + def
	}
	origin, ok := checkoutOrigin(validated)
	if !ok || origin != validated {
		// The page and its script live at /pay/ from the root of the host.
		return def, "TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL must be an origin (scheme and host, no path); using " + def
	}
	return origin, ""
}

// checkoutOrigin is scheme://host[:port] of a validated base URL.
func checkoutOrigin(base string) (string, bool) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", false
	}
	return u.Scheme + "://" + u.Host, true
}

func urlHostname(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
