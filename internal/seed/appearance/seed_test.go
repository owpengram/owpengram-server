package appearance

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestDefaultCatalogShape(t *testing.T) {
	catalog := Default()
	if catalog.Source == "" {
		t.Fatalf("Source is empty")
	}
	if len(catalog.ChatThemes) == 0 {
		t.Fatalf("ChatThemes empty, want official chat themes")
	}
	if len(catalog.Wallpapers) == 0 {
		t.Fatalf("Wallpapers empty, want official wallpapers")
	}
	if len(catalog.PeerColors) != 21 {
		t.Fatalf("PeerColors length = %d, want carried-over count 21", len(catalog.PeerColors))
	}
	if len(catalog.PeerProfileColors) != 16 {
		t.Fatalf("PeerProfileColors length = %d, want carried-over count 16", len(catalog.PeerProfileColors))
	}

	// 至少有一张带可下载文档+缩略图的墙纸,且嵌入字节 sha256 对得上。
	var withDoc *Wallpaper
	for i := range catalog.Wallpapers {
		if catalog.Wallpapers[i].Document.ID != 0 && catalog.Wallpapers[i].Document.Path != "" {
			withDoc = &catalog.Wallpapers[i]
			break
		}
	}
	if withDoc == nil {
		t.Fatalf("no wallpaper with a downloadable document")
	}
	assertEmbeddedSHA(t, withDoc.Document.Path, withDoc.Document.SHA256)
	if len(withDoc.Document.Thumbs) > 0 {
		assertEmbeddedSHA(t, withDoc.Document.Thumbs[0].Path, withDoc.Document.Thumbs[0].SHA256)
	}

	// 每个聊天主题至少一个带墙纸文档的设置(官方主题都带主题背景)。
	for _, ct := range catalog.ChatThemes {
		if len(ct.Settings) == 0 {
			t.Fatalf("chat theme %q has no settings", ct.Emoticon)
		}
	}

	// 沿用的配色调色板结构保持不变。
	if catalog.PeerColors[0].Colors != nil {
		t.Fatalf("PeerColors[0].Colors = %+v, want nil default palette", catalog.PeerColors[0].Colors)
	}
	if catalog.PeerColors[7].Colors == nil || len(catalog.PeerColors[7].Colors.Colors) == 0 {
		t.Fatalf("PeerColors[7].Colors = %+v, want explicit palette", catalog.PeerColors[7].Colors)
	}
	if catalog.PeerProfileColors[0].Colors == nil || len(catalog.PeerProfileColors[0].Colors.StoryColors) != 2 {
		t.Fatalf("PeerProfileColors[0].Colors = %+v, want profile palette", catalog.PeerProfileColors[0].Colors)
	}
}

func assertEmbeddedSHA(t *testing.T, path, want string) {
	t.Helper()
	data, err := FS.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("%s sha256 = %s, want %s", path, got, want)
	}
}

// TestChatThemesSeed: every chat theme ships settings for the five base
// themes the server emits, one pattern wallpaper shared by all of them (so
// the theme slug works as a wallpaper alias), and its document and thumb are
// embedded with matching sha256. Every emoticon served before the OwpenGram
// restyle is still there (chats choose themes by emoticon) under a fresh id:
// the earlier ids were Telegram's own.
func TestChatThemesSeed(t *testing.T) {
	catalog := Default()
	ids := make(map[int64]bool)
	emoticons := make(map[string]string)
	for _, ct := range catalog.ChatThemes {
		emoticons[ct.Emoticon] = ct.Slug
		if ct.ID == 0 || ct.AccessHash == 0 || ct.Slug == "" || ct.Emoticon == "" {
			t.Fatalf("chat theme %+v: missing identity", ct.Emoticon)
		}
		ids[ct.ID] = true
		bases := make(map[string]bool)
		for _, s := range ct.Settings {
			bases[s.BaseTheme] = true
			if !sameIdentity(s.Wallpaper, ct.Settings[0].Wallpaper) {
				t.Fatalf("chat theme %s: settings use different wallpapers", ct.Emoticon)
			}
			if s.Wallpaper.Dark != (s.BaseTheme == "night" || s.BaseTheme == "tinted") {
				t.Fatalf("chat theme %s base %s: wallpaper dark = %v", ct.Emoticon, s.BaseTheme, s.Wallpaper.Dark)
			}
			if len(s.MessageColors) == 0 || s.AccentColor == 0 {
				t.Fatalf("chat theme %s base %s: no accent / message colours", ct.Emoticon, s.BaseTheme)
			}
		}
		for _, b := range []string{"classic", "day", "night", "tinted", "arctic"} {
			if !bases[b] {
				t.Fatalf("chat theme %s: no %s settings", ct.Emoticon, b)
			}
		}
		doc := ct.Settings[0].Wallpaper.Document
		if doc.ID == 0 || doc.Path == "" || len(doc.Thumbs) == 0 {
			t.Fatalf("chat theme %s: wallpaper without an embedded document", ct.Emoticon)
		}
		assertEmbeddedSHA(t, doc.Path, doc.SHA256)
		assertEmbeddedSHA(t, doc.Thumbs[0].Path, doc.Thumbs[0].SHA256)
	}
	for _, legacy := range Legacy() {
		for _, ct := range legacy.ChatThemes {
			if ids[ct.ID] {
				t.Fatalf("chat theme %s still uses the earlier id %d", ct.Emoticon, ct.ID)
			}
			if slug, ok := emoticons[ct.Emoticon]; !ok || slug != ct.Slug {
				t.Fatalf("chat theme %s of an earlier set is gone or changed its slug (%q -> %q)", ct.Emoticon, ct.Slug, slug)
			}
		}
	}
}
