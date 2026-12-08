package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestParseAdminBasePath(t *testing.T) {
	ok := map[string]string{"": "", "/": "", " /admin/ ": "/admin", "admin": "/admin", "/a/b-c_d.e~": "/a/b-c_d.e~"}
	for in, want := range ok {
		got, err := parseAdminBasePath(in)
		if err != nil || got != want {
			t.Errorf("parseAdminBasePath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"/a b", "/a\"><script>", "/a/../b", "/./a", "/a//b", "/a?x=1"} {
		if got, err := parseAdminBasePath(bad); err == nil {
			t.Errorf("parseAdminBasePath(%q) = %q, want an error", bad, got)
		}
	}
}

func TestWithBasePath(t *testing.T) {
	var seen string
	h := withBasePath("/admin", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.URL.Path }))
	for in, want := range map[string]string{"/admin/api/session": "/api/session", "/admin/": "/", "/api/session": "/api/session", "/administrator": "/administrator"} {
		seen = ""
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, in, nil))
		if seen != want {
			t.Errorf("%s reached the mux as %q, want %q", in, seen, want)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin?x=1", nil))
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/admin/?x=1" {
		t.Fatalf("bare prefix: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestRenderIndexHTMLFillsBaseTag(t *testing.T) {
	web := fstest.MapFS{"index.html": {Data: []byte(`<head>` + indexBaseTag + `<script src="./assets/a.js"></script></head>`)}}
	out, err := renderIndexHTML(web, "/admin")
	if err != nil || !strings.Contains(string(out), `<base href="/admin/" />`) {
		t.Fatalf("index = %s, %v", out, err)
	}
	out, _ = renderIndexHTML(web, "")
	if !strings.Contains(string(out), `<base href="/" />`) {
		t.Fatalf("root index = %s", out)
	}
}

// The source index.html must carry the exact placeholder renderIndexHTML
// replaces, or a prefixed panel silently loads its bundles from the root.
func TestIndexSourceHasBaseTag(t *testing.T) {
	raw, err := os.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), indexBaseTag) {
		t.Fatalf("web/index.html lacks %s", indexBaseTag)
	}
}

func TestHandleAppServesShellUnderPrefix(t *testing.T) {
	web := fstest.MapFS{
		"index.html":    {Data: []byte(`<head>` + indexBaseTag + `</head>`)},
		"assets/app.js": {Data: []byte(`console.log(1)`)},
	}
	index, _ := renderIndexHTML(web, "/admin")
	srv := &server{cfg: uiConfig{BasePath: "/admin"}, web: web, webServer: http.FileServer(http.FS(web)), indexHTML: index}
	h := withBasePath("/admin", http.HandlerFunc(srv.handleApp))
	for path, want := range map[string]string{"/admin/accounts/5": `<base href="/admin/" />`, "/admin/index.html": `<base href="/admin/" />`, "/admin/assets/app.js": "console.log(1)"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		body, _ := io.ReadAll(rec.Body)
		if rec.Code != http.StatusOK || !strings.Contains(string(body), want) {
			t.Errorf("%s: %d %s", path, rec.Code, body)
		}
	}
}
