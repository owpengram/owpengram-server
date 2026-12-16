package terms

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"telesrv/internal/branding"
)

func TestURLsFor(t *testing.T) {
	if got := URLsFor(""); !got.Empty() {
		t.Fatalf("URLsFor(\"\") = %+v", got)
	}
	got := URLsFor("https://me.example.org/")
	want := URLs{TOS: "https://me.example.org/tos", Stars: "https://me.example.org/tos/stars", Premium: "https://me.example.org/tos/premium"}
	if got != want {
		t.Fatalf("URLsFor = %+v, want %+v", got, want)
	}
}

func TestPublicBaseURL(t *testing.T) {
	const def = "https://owpengram.org"
	for _, tc := range []struct {
		in   PublicURLInput
		want string
	}{
		{PublicURLInput{PublicBaseURL: "https://me.example.org/", PublicWebServed: true, DefaultPublicBaseURL: def}, "https://me.example.org"},
		{PublicURLInput{PublicBaseURL: "http://127.0.0.1:2401", PublicWebServed: true, DefaultPublicBaseURL: def}, "http://127.0.0.1:2401"},
		{PublicURLInput{PublicBaseURL: "https://me.example.org", PublicWebServed: false, DefaultPublicBaseURL: def}, ""},
		{PublicURLInput{PublicBaseURL: "https://owpengram.org/", PublicWebServed: true, DefaultPublicBaseURL: def}, ""},
		{PublicURLInput{PublicBaseURL: "", PublicWebServed: true, DefaultPublicBaseURL: def}, ""},
		{PublicURLInput{PublicBaseURL: "ftp://me.example.org", PublicWebServed: true, DefaultPublicBaseURL: def}, ""},
	} {
		if got := PublicBaseURL(tc.in); got != tc.want {
			t.Fatalf("PublicBaseURL(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func get(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestHandlerServesBrandedPages(t *testing.T) {
	renamed := branding.DefaultConfig()
	renamed.ProductName = "Acme Chat"
	renamed.PremiumName = "Acme Plus"
	renamed.StarsName = "Acme Coins"
	if err := branding.Configure(renamed); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = branding.Configure(branding.DefaultConfig()) })

	h := NewHandler(Config{BaseURL: "https://me.example.org", Contact: "support@example.org"})
	for _, tc := range []struct {
		path  string
		title string
		text  []string
	}{
		{"/tos", "Acme Chat Terms of Service", []string{"not affiliated with Telegram", `href="https://me.example.org/tos/stars"`, `href="https://me.example.org/tos/premium"`}},
		{"/tos/", "Acme Chat Terms of Service", nil},
		{"/tos/stars", "Acme Coins Terms of Service", []string{"cryptocurrency", "network fees", "no cash value", "are not refunded", "operator&rsquo;s discretion", "frozen"}},
		{"/tos/stars/", "Acme Coins Terms of Service", nil},
		{"/tos/premium", "Acme Plus Terms of Service", []string{"paid with Acme Coins", "@premiumbot", "does not renew automatically", "may change"}},
	} {
		rec := get(t, h, http.MethodGet, tc.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d", tc.path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Fatalf("GET %s content type %q", tc.path, ct)
		}
		body := rec.Body.String()
		for _, want := range append([]string{"<title>" + tc.title + "</title>", `name="viewport"`, `name="terms-status" content="draft`, `href="mailto:support@example.org"`}, tc.text...) {
			if !strings.Contains(body, want) {
				t.Fatalf("GET %s: body lacks %q:\n%s", tc.path, want, body)
			}
		}
		for _, leak := range []string{"telegram.org", "{{", "OwpenGram"} {
			if strings.Contains(body, leak) {
				t.Fatalf("GET %s: body contains %q", tc.path, leak)
			}
		}
		if head := get(t, h, http.MethodHead, tc.path); head.Code != http.StatusOK || head.Body.Len() != 0 {
			t.Fatalf("HEAD %s: %d, %d bytes", tc.path, head.Code, head.Body.Len())
		}
	}
	for _, path := range []string{"/tos/mini-apps", "/tos//", "/tos/stars/x", "/privacy"} {
		if rec := get(t, h, http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: %d, want 404", path, rec.Code)
		}
	}
	if rec := get(t, h, http.MethodPost, "/tos"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /tos: %d", rec.Code)
	}
}

func TestHandlerContact(t *testing.T) {
	for _, tc := range []struct {
		contact, base, want string
	}{
		{"", "", "[operator contact not configured yet]"},
		{"https://help.example.org/form", "", `<a href="https://help.example.org/form" rel="noreferrer">https://help.example.org/form</a>`},
		{"@support", "https://me.example.org", `<a href="https://me.example.org/support">@support</a>`},
		{"@support", "", "@support"},
		{"Write to <the admin>", "", "Write to &lt;the admin&gt;"},
	} {
		rec := get(t, NewHandler(Config{BaseURL: tc.base, Contact: tc.contact}), http.MethodGet, "/tos/stars")
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("contact %q: body lacks %q", tc.contact, tc.want)
		}
	}
	// Without a base URL the pages link each other by path.
	rec := get(t, NewHandler(Config{}), http.MethodGet, "/tos")
	if !strings.Contains(rec.Body.String(), `href="/tos/stars"`) {
		t.Fatal("pages must link by path without a base URL")
	}
}

func TestHandlerOverride(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "stars.html"), []byte("<p>Operator's own Stars terms.</p>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "premium.html"), []byte("  \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(Config{OverrideDir: dir})
	stars := get(t, h, http.MethodGet, "/tos/stars").Body.String()
	if !strings.Contains(stars, "<p>Operator's own Stars terms.</p>") || strings.Contains(stars, "no cash value") {
		t.Fatalf("override not served:\n%s", stars)
	}
	if strings.Contains(stars, "terms-status") {
		t.Fatal("an override is not a draft")
	}
	// An empty override and a missing one keep the built-in text.
	for _, path := range []string{"/tos/premium", "/tos"} {
		if body := get(t, h, http.MethodGet, path).Body.String(); !strings.Contains(body, "terms-status") {
			t.Fatalf("%s: built-in text expected", path)
		}
	}
	// The file is read per request: an edit needs no restart.
	if err := os.WriteFile(filepath.Join(dir, "stars.html"), []byte("<p>Edited.</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if body := get(t, h, http.MethodGet, "/tos/stars").Body.String(); !strings.Contains(body, "<p>Edited.</p>") {
		t.Fatal("edited override not served")
	}
}

func TestHandlerIconAndFonts(t *testing.T) {
	plain := NewHandler(Config{})
	if rec := get(t, plain, http.MethodGet, IconPath); rec.Code != http.StatusNotFound {
		t.Fatalf("icon without a configured icon: %d", rec.Code)
	}
	if body := get(t, plain, http.MethodGet, "/tos").Body.String(); strings.Contains(body, IconPath) {
		t.Fatal("page links an icon that is not configured")
	}
	for _, path := range []string{fontLatinPath, fontLatinExtPath} {
		rec := get(t, plain, http.MethodGet, path)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "font/woff2" || rec.Body.Len() == 0 {
			t.Fatalf("GET %s: %d %q %d bytes", path, rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
		}
	}
	withIcon := NewHandler(Config{Icon: func() ([]byte, string, bool) { return []byte("\xff\xd8\xff"), ".jpg", true }})
	rec := get(t, withIcon, http.MethodGet, IconPath)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Body.String() != "\xff\xd8\xff" {
		t.Fatalf("icon: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if body := get(t, withIcon, http.MethodGet, "/tos/stars").Body.String(); !strings.Contains(body, `src="/tos/icon"`) {
		t.Fatal("page lacks the icon")
	}
}
