package terms

import (
	"bytes"
	"embed"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
)

//go:embed assets
var assetsFS embed.FS

// maxOverrideBytes bounds one operator override file.
const maxOverrideBytes = 512 << 10

// Config configures the terms pages.
type Config struct {
	// BaseURL is the public base the pages link each other under
	// (PublicBaseURL); empty links them by path.
	BaseURL string
	// OverrideDir holds operator replacements of the built-in text:
	// tos.html, stars.html, premium.html, each an HTML fragment that
	// becomes the page body. A missing file keeps the built-in DRAFT.
	// Files are read on every request, so an edit needs no restart.
	OverrideDir string
	// Contact is TELESRV_TERMS_CONTACT: an email address, an http(s) URL,
	// an @username or free text. Empty shows a placeholder.
	Contact string
	// Icon, when set, returns the server icon (raw bytes and a file extension
	// such as ".jpg"), shown in the pages' header and served at IconPath.
	Icon   func() (data []byte, ext string, ok bool)
	Logger *zap.Logger
}

// The pages' own files, under /tos/ so they need no route of their own.
const (
	// IconPath serves the server icon (Config.Icon).
	IconPath = "/tos/icon"
	// fontLatinPath and fontLatinExtPath serve the embedded Plus Jakarta Sans.
	fontLatinPath    = "/tos/font-latin.woff2"
	fontLatinExtPath = "/tos/font-latin-ext.woff2"
)

var fontFiles = map[string]string{
	fontLatinPath:    "assets/fonts/plus-jakarta-sans-latin.woff2",
	fontLatinExtPath: "assets/fonts/plus-jakarta-sans-latin-ext.woff2",
}

type page struct {
	key   string // override file name without .html; built-in assets/<key>.html
	title func() string
}

var pages = map[string]page{
	TOSPath:     {key: "tos", title: func() string { return branding.ProductName() + " Terms of Service" }},
	StarsPath:   {key: "stars", title: func() string { return branding.StarsName() + " Terms of Service" }},
	PremiumPath: {key: "premium", title: func() string { return branding.PremiumName() + " Terms of Service" }},
}

// Handler serves TOSPath, StarsPath and PremiumPath (with or without a
// trailing slash); anything else is not found.
type Handler struct {
	cfg      Config
	links    URLs
	layout   *template.Template
	builtins map[string]*template.Template
}

// NewHandler builds the handler.
func NewHandler(cfg Config) *Handler {
	if cfg.Logger == nil {
		cfg.Logger = zap.NewNop()
	}
	cfg.Contact = strings.TrimSpace(cfg.Contact)
	links := URLsFor(cfg.BaseURL)
	if links.Empty() {
		links = URLs{TOS: TOSPath, Stars: StarsPath, Premium: PremiumPath}
	}
	h := &Handler{
		cfg:      cfg,
		links:    links,
		layout:   template.Must(template.ParseFS(assetsFS, "assets/layout.html")),
		builtins: map[string]*template.Template{},
	}
	for _, p := range pages {
		h.builtins[p.key] = template.Must(template.ParseFS(assetsFS, "assets/"+p.key+".html"))
	}
	return h
}

type textData struct {
	Name       string
	Premium    string
	Stars      string
	PremiumBot string
	Contact    template.HTML
	Links      URLs
}

type layoutData struct {
	Title   string
	Name    string
	Premium string
	Stars   string
	Body    template.HTML
	Draft   bool
	Links   URLs
	Current string
	Icon    bool
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == IconPath {
		h.serveIcon(w, r)
		return
	}
	if file, ok := fontFiles[r.URL.Path]; ok {
		h.serveFont(w, r, file)
		return
	}
	p, ok := pages[strings.TrimSuffix(r.URL.Path, "/")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	body, draft, err := h.body(p)
	if err != nil {
		h.cfg.Logger.Warn("terms page", zap.String("page", p.key), zap.Error(err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var out bytes.Buffer
	if err := h.layout.Execute(&out, layoutData{
		Title:   p.title(),
		Name:    branding.ProductName(),
		Premium: branding.PremiumName(),
		Stars:   branding.StarsName(),
		Body:    body,
		Draft:   draft,
		Links:   h.links,
		Current: p.key,
		Icon:    h.hasIcon(),
	}); err != nil {
		h.cfg.Logger.Warn("terms page", zap.String("page", p.key), zap.Error(err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "text/html; charset=utf-8")
	hdr.Set("Cache-Control", "public, max-age=300")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(out.Bytes())
}

func (h *Handler) icon() ([]byte, string, bool) {
	if h.cfg.Icon == nil {
		return nil, "", false
	}
	data, ext, ok := h.cfg.Icon()
	if !ok || len(data) == 0 {
		return nil, "", false
	}
	ct := mime.TypeByExtension(strings.ToLower(ext))
	if !strings.HasPrefix(ct, "image/") {
		return nil, "", false
	}
	return data, ct, true
}

func (h *Handler) hasIcon() bool {
	_, _, ok := h.icon()
	return ok
}

func (h *Handler) serveIcon(w http.ResponseWriter, r *http.Request) {
	data, ct, ok := h.icon()
	if !ok {
		http.NotFound(w, r)
		return
	}
	hdr := w.Header()
	hdr.Set("Content-Type", ct)
	hdr.Set("Cache-Control", "public, max-age=3600")
	hdr.Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func (h *Handler) serveFont(w http.ResponseWriter, r *http.Request, file string) {
	data, err := assetsFS.ReadFile(file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "font/woff2")
	hdr.Set("Cache-Control", "public, max-age=604800, immutable")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

// body is the operator's override of p, else the built-in DRAFT text.
func (h *Handler) body(p page) (template.HTML, bool, error) {
	if override, ok := h.override(p.key); ok {
		return template.HTML(override), false, nil // operator-supplied HTML, trusted like the rest of the server config
	}
	var b bytes.Buffer
	err := h.builtins[p.key].Execute(&b, textData{
		Name:       branding.ProductName(),
		Premium:    branding.PremiumName(),
		Stars:      branding.StarsName(),
		PremiumBot: domain.PremiumBotUser().Username,
		Contact:    h.contactHTML(),
		Links:      h.links,
	})
	if err != nil {
		return "", true, err
	}
	return template.HTML(b.String()), true, nil
}

func (h *Handler) override(key string) (string, bool) {
	dir := strings.TrimSpace(h.cfg.OverrideDir)
	if dir == "" {
		return "", false
	}
	name := filepath.Join(dir, key+".html")
	f, err := os.Open(name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			h.cfg.Logger.Warn("terms override", zap.String("file", name), zap.Error(err))
		}
		return "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxOverrideBytes+1))
	if err != nil || len(data) > maxOverrideBytes {
		h.cfg.Logger.Warn("terms override unreadable or too large; built-in text served", zap.String("file", name), zap.Error(err))
		return "", false
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "", false
	}
	return text, true
}

// contactHTML renders TELESRV_TERMS_CONTACT as a link where it is one.
func (h *Handler) contactHTML() template.HTML {
	c := h.cfg.Contact
	esc := template.HTMLEscapeString
	switch {
	case c == "":
		return `<span class="placeholder">[operator contact not configured yet]</span>`
	case strings.HasPrefix(c, "@") && len(c) > 1 && !strings.ContainsAny(c, " /?#"):
		base := strings.TrimRight(strings.TrimSpace(h.cfg.BaseURL), "/")
		if base == "" {
			return template.HTML(esc(c))
		}
		return template.HTML(`<a href="` + esc(base+"/"+url.PathEscape(c[1:])) + `">` + esc(c) + `</a>`)
	}
	if u, err := url.Parse(c); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
		return template.HTML(`<a href="` + esc(c) + `" rel="noreferrer">` + esc(c) + `</a>`)
	}
	if a, err := mail.ParseAddress(c); err == nil && a.Name == "" && a.Address == c {
		return template.HTML(`<a href="mailto:` + esc(c) + `">` + esc(c) + `</a>`)
	}
	return template.HTML(esc(c))
}
