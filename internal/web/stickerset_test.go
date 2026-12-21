package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

type fakeSetWithDocs struct {
	set  domain.StickerSet
	docs []domain.Document
}

type fakeDocResolver map[string]fakeSetWithDocs

func (f fakeDocResolver) ResolveStickerSet(_ context.Context, ref domain.StickerSetRef) (domain.StickerSet, []domain.Document, bool, error) {
	entry, ok := f[ref.ShortName]
	if !ok {
		return domain.StickerSet{}, nil, false, nil
	}
	return entry.set, entry.docs, true, nil
}

var (
	testWebP = append([]byte("RIFF\x10\x00\x00\x00WEBPVP8X"), make([]byte, 16)...)
	testWebM = append([]byte{0x1a, 0x45, 0xdf, 0xa3}, make([]byte, 28)...)
	testGzip = append([]byte{0x1f, 0x8b, 0x08, 0x00}, make([]byte, 28)...)
)

func stickerDoc(id int64, mime, alt string, thumbs ...domain.PhotoSize) domain.Document {
	return domain.Document{
		ID:         id,
		MimeType:   mime,
		Size:       32,
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker, Alt: alt}},
		Thumbs:     thumbs,
	}
}

var thumbM = domain.PhotoSize{Kind: domain.PhotoSizeKindDefault, Type: "m", W: 128, H: 128, Size: 32}

func newStickerSetTestHandler(t *testing.T) (http.Handler, *fakePhotos) {
	t.Helper()
	resolver := fakeDocResolver{
		"BasicAnimals": {
			set: domain.StickerSet{ID: 1, ShortName: "BasicAnimals", Title: "Animals", Count: 3, Kind: domain.StickerSetKindStickers, Videos: true},
			docs: []domain.Document{
				stickerDoc(101, "video/webm", "🐶", thumbM),
				stickerDoc(102, "image/webp", "🐱"),
				// TGS without a raster thumb: outline only.
				stickerDoc(103, "application/x-tgsticker", "🦊", domain.PhotoSize{Kind: domain.PhotoSizeKindPath, Type: "j", Bytes: []byte{4, 0x80 | 1, 0x80 | 2}}),
			},
		},
		"AnimatedEmojies": {
			set:  domain.StickerSet{ID: 2, ShortName: "AnimatedEmojies", Title: "Animated Emoji", Count: 1, Kind: domain.StickerSetKindStickers, Animated: true},
			docs: []domain.Document{stickerDoc(201, "application/x-tgsticker", "😀", thumbM)},
		},
		"BasicEmoji": {
			set:  domain.StickerSet{ID: 3, ShortName: "BasicEmoji", Title: "Emoji", Count: 1, Kind: domain.StickerSetKindEmoji, Emojis: true},
			docs: []domain.Document{stickerDoc(301, "video/webm", "🙂", thumbM)},
		},
		"GoneSet": {
			set:  domain.StickerSet{ID: 4, ShortName: "GoneSet", Title: "Gone", Count: 1, Deleted: true},
			docs: []domain.Document{stickerDoc(401, "video/webm", "x", thumbM)},
		},
	}
	photos := &fakePhotos{files: map[string]domain.FileChunk{
		"doc:101":   {Bytes: testWebM, Total: int64(len(testWebM))},
		"doc:101:m": {Bytes: testWebP, Total: int64(len(testWebP))},
		"doc:102":   {Bytes: testWebP, Total: int64(len(testWebP))},
		"doc:201":   {Bytes: testGzip, Total: int64(len(testGzip))},
		"doc:201:m": {Bytes: testWebP, Total: int64(len(testWebP))},
		"doc:301":   {Bytes: testWebM, Total: int64(len(testWebM))},
		"doc:301:m": {Bytes: testWebP, Total: int64(len(testWebP))},
		"doc:401":   {Bytes: testWebM, Total: int64(len(testWebM))},
		"doc:401:m": {Bytes: testWebP, Total: int64(len(testWebP))},
		// A file that belongs to no set (e.g. a user's private upload).
		"doc:999": {Bytes: testWebP, Total: int64(len(testWebP))},
	}}
	return newTestHandlerWithPublicPeers(t, resolver, nil, nil, nil, photos, "https://me.example.test"), photos
}

func TestStickerSetPageShowsGrid(t *testing.T) {
	handler, _ := newStickerSetTestHandler(t)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/addstickers/BasicAnimals", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	for _, want := range []string{
		"@BasicAnimals · 3 stickers",
		"owpg://me.example.test/addstickers/BasicAnimals",
		`data-video="https://me.example.test/_public/sticker/BasicAnimals/101"`,
		`src="https://me.example.test/_public/sticker/BasicAnimals/101/thumb"`,
		`src="https://me.example.test/_public/sticker/BasicAnimals/102"`,
		`<path d="M4,1,2z"/>`,
		`property="og:image" content="https://me.example.test/_public/sticker/BasicAnimals/101/thumb"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "MTProto") {
		t.Fatalf("old MTProto sentence still on the page")
	}
	if strings.Contains(body, "/_public/sticker/BasicAnimals/103\"") {
		t.Fatalf("TGS file must not be linked:\n%s", body)
	}
	if csp := rr.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "media-src 'self'") {
		t.Fatalf("CSP lacks media-src: %q", csp)
	}
}

func TestStickerSetPageEmojiGridAndMoreTile(t *testing.T) {
	docs := make([]domain.Document, 0, maxSetPreviewItems+5)
	for i := 0; i < maxSetPreviewItems+5; i++ {
		docs = append(docs, stickerDoc(int64(1000+i), "image/webp", "🙂"))
	}
	resolver := fakeDocResolver{"BigEmoji": {
		set:  domain.StickerSet{ID: 9, ShortName: "BigEmoji", Title: "Big", Kind: domain.StickerSetKindEmoji, Emojis: true},
		docs: docs,
	}}
	handler := newTestHandlerWithPublicPeers(t, resolver, nil, nil, nil, &fakePhotos{}, "https://me.example.test")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/addemoji/BigEmoji", nil))
	body := rr.Body.String()
	if rr.Code != http.StatusOK || !strings.Contains(body, `class="grid emoji"`) || !strings.Contains(body, ">+5<") {
		t.Fatalf("status=%d body=%s", rr.Code, body)
	}
	if got := strings.Count(body, `class="it"`); got != maxSetPreviewItems {
		t.Fatalf("grid cells = %d, want %d", got, maxSetPreviewItems)
	}
}

func TestStickerSetPageWithoutFileReaderHasNoGrid(t *testing.T) {
	resolver := fakeDocResolver{"BasicAnimals": {
		set:  domain.StickerSet{ID: 1, ShortName: "BasicAnimals", Title: "Animals", Count: 1},
		docs: []domain.Document{stickerDoc(101, "video/webm", "🐶", thumbM)},
	}}
	rr := httptest.NewRecorder()
	newTestHandler(t, resolver, "https://me.example.test").ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/addstickers/BasicAnimals", nil))
	if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), "/_public/sticker/") {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
}

func TestPublicStickerMediaServesOnlySetDocuments(t *testing.T) {
	handler, _ := newStickerSetTestHandler(t)
	for _, tc := range []struct {
		path, wantType string
		want           []byte
	}{
		{"/_public/sticker/BasicAnimals/101", "video/webm", testWebM},
		{"/_public/sticker/BasicAnimals/101/thumb", "image/webp", testWebP},
		{"/_public/sticker/BasicAnimals/102", "image/webp", testWebP},
		{"/_public/sticker/AnimatedEmojies/201/thumb", "image/webp", testWebP},
		{"/_public/sticker/BasicEmoji/301", "video/webm", testWebM},
	} {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != tc.wantType || rr.Body.String() != string(tc.want) {
			t.Fatalf("%s: status=%d type=%q len=%d", tc.path, rr.Code, rr.Header().Get("Content-Type"), rr.Body.Len())
		}
		if rr.Header().Get("Cache-Control") != publicStickerCache || rr.Header().Get("ETag") == "" || rr.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s headers = %+v", tc.path, rr.Header())
		}
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("If-None-Match", rr.Header().Get("ETag"))
		rr2 := httptest.NewRecorder()
		handler.ServeHTTP(rr2, req)
		if rr2.Code != http.StatusNotModified {
			t.Fatalf("%s conditional status = %d", tc.path, rr2.Code)
		}
	}
	for _, path := range []string{
		"/_public/sticker/BasicAnimals/999",       // file exists, not in this set
		"/_public/sticker/BasicAnimals/201",       // doc of another set
		"/_public/sticker/BasicAnimals/103",       // TGS file itself is never served
		"/_public/sticker/BasicAnimals/103/thumb", // no raster thumb
		"/_public/sticker/BasicAnimals/102/thumb", // no thumb at all
		"/_public/sticker/AnimatedEmojies/201",    // gzip TGS
		"/_public/sticker/GoneSet/401",            // deleted set
		"/_public/sticker/GoneSet/401/thumb",
		"/_public/sticker/Missing/101",
		"/_public/sticker/bad-name/101",
		"/_public/sticker/BasicAnimals/-1",
		"/_public/sticker/BasicAnimals/abc",
	} {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", path, rr.Code)
		}
	}
}

func TestPublicStickerMediaRejectsUnsafeOrOversizedBlob(t *testing.T) {
	handler, photos := newStickerSetTestHandler(t)
	photos.files["doc:102"] = domain.FileChunk{Bytes: []byte("<svg onload=alert(1)></svg>"), Total: 27}
	photos.files["doc:101:m"] = domain.FileChunk{Bytes: []byte("x"), Total: maxPublicStickerThumbBytes + 1}
	photos.files["doc:101"] = domain.FileChunk{Bytes: testWebP, Total: int64(len(testWebP))} // webp where a video belongs
	for _, path := range []string{
		"/_public/sticker/BasicAnimals/102",
		"/_public/sticker/BasicAnimals/101/thumb",
		"/_public/sticker/BasicAnimals/101",
	} {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		if path == "/_public/sticker/BasicAnimals/101" {
			// A WebP is still a safe picture; it is served as what it is.
			if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "image/webp" {
				t.Fatalf("%s status=%d type=%q", path, rr.Code, rr.Header().Get("Content-Type"))
			}
			continue
		}
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", path, rr.Code)
		}
	}
}

func TestStickerSetPageNotFound(t *testing.T) {
	handler, _ := newStickerSetTestHandler(t)
	for _, path := range []string{"/addstickers/Missing", "/addstickers/GoneSet", "/addemoji/bad-name"} {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", path, rr.Code)
		}
	}
}
