package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
)

// The panel can live under a URL path prefix behind a reverse proxy
// (https://host/admin/ instead of its own port), set with
// TELESRV_ADMIN_UI_BASE_PATH=/admin. One build serves both layouts: the dist
// references its assets relatively, and the served index.html carries a
// <base href> naming the prefix, which the frontend (web/src/lib/base.ts)
// reads to prefix its API calls, links and history entries.
//
// The proxy may forward the prefix or strip it; both work, because
// withBasePath strips it when present and passes prefix-less paths through.

// indexBaseTag is the placeholder in web/index.html that renderIndexHTML
// replaces. It must stay byte-identical to the tag in that file.
const indexBaseTag = `<base href="/" />`

var basePathPattern = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)+$`)

// parseAdminBasePath normalises the configured prefix to "/a/b" form, "" for
// the root. Only plain path segments are accepted: the value lands in HTML.
func parseAdminBasePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "", nil
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if !basePathPattern.MatchString(p) {
		return "", fmt.Errorf("TELESRV_ADMIN_UI_BASE_PATH %q: want a path like /admin (letters, digits, . _ ~ -)", raw)
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "." || seg == ".." {
			return "", fmt.Errorf("TELESRV_ADMIN_UI_BASE_PATH %q: dot segments are not allowed", raw)
		}
	}
	return p, nil
}

// withBasePath strips base from request paths that carry it, so the mux keeps
// matching root routes. The bare prefix redirects to its slash form, where the
// relative asset URLs resolve correctly.
func withBasePath(base string, next http.Handler) http.Handler {
	if base == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == base {
			target := base + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		if !strings.HasPrefix(p, base+"/") {
			next.ServeHTTP(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = p[len(base):]
		r2.URL.RawPath = ""
		next.ServeHTTP(w, r2)
	})
}

// renderIndexHTML returns the dist's index.html with the base tag naming the
// configured prefix. A dist without the placeholder (an old build) is served
// as-is, which is only correct at the root.
func renderIndexHTML(web fs.FS, base string) ([]byte, error) {
	raw, err := fs.ReadFile(web, "index.html")
	if err != nil {
		return nil, err
	}
	return bytes.Replace(raw, []byte(indexBaseTag), []byte(`<base href="`+base+`/" />`), 1), nil
}

func (s *server) serveIndex(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	// The page names the hashed bundles; a cached copy would pin an old build.
	h.Set("Cache-Control", "no-cache")
	_, _ = w.Write(s.indexHTML)
}
