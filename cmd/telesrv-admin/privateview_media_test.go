package main

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// A long video used to be refused above 48 MB; the browser must be able to
// start it, seek in it and download it whole.
func TestStreamStoredFileServesLargeVideoInRanges(t *testing.T) {
	video := make([]byte, 60<<20)
	copy(video, []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2', 0, 0, 0, 0, 'm', 'p', '4', '2', 'i', 's', 'o', 'm'})
	const far = 55 << 20
	copy(video[far:], "far into the film")
	var lottie bytes.Buffer
	zw := gzip.NewWriter(&lottie)
	_, _ = zw.Write([]byte(`{"v":"5.5"}`))
	_ = zw.Close()
	files := map[string][]byte{"doc:1": video, "doc:2": lottie.Bytes(), "doc:3": []byte("<html><script>alert(1)</script>")}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := files[r.URL.Query().Get("key")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	defer api.Close()
	srv, err := newServer(uiConfig{SessionKey: []byte("01234567890123456789012345678901"), AdminAPIURL: api.URL}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	get := func(key, query, byteRange string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/media?x=1"+query, nil)
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		rec := httptest.NewRecorder()
		srv.streamStoredFile(rec, req, key)
		return rec
	}

	whole := get("doc:1", "", "")
	if whole.Code != http.StatusOK || whole.Header().Get("Content-Type") != "video/mp4" || !bytes.Equal(whole.Body.Bytes(), video) {
		t.Fatalf("whole = %d %q, %d bytes", whole.Code, whole.Header().Get("Content-Type"), whole.Body.Len())
	}
	if got := whole.Header().Get("Content-Length"); got != strconv.Itoa(len(video)) {
		t.Fatalf("content length = %q", got)
	}

	part := get("doc:1", "", "bytes=57671680-57671696")
	if part.Code != http.StatusPartialContent || part.Body.String() != "far into the film" {
		t.Fatalf("range = %d %q", part.Code, part.Body.String())
	}
	if part.Header().Get("Content-Type") != "video/mp4" || part.Header().Get("Content-Range") != "bytes 57671680-57671696/62914560" {
		t.Fatalf("range headers = %v", part.Header())
	}

	if rec := get("doc:1", "", "bytes=99999999-"); rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("range past the end = %d", rec.Code)
	}
	if rec := get("doc:404", "", "bytes=0-0"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing file = %d", rec.Code)
	}
	if rec := get("doc:2", "&lottie=1", ""); rec.Header().Get("Content-Type") != "application/json" || rec.Body.String() != `{"v":"5.5"}` {
		t.Fatalf("lottie = %q %q", rec.Header().Get("Content-Type"), rec.Body.String())
	}
	// Active content is a download, by range as well.
	for _, byteRange := range []string{"", "bytes=6-"} {
		rec := get("doc:3", "", byteRange)
		if rec.Header().Get("Content-Type") != "application/octet-stream" || rec.Header().Get("Content-Disposition") != "attachment" {
			t.Fatalf("html (range %q) headers = %v", byteRange, rec.Header())
		}
	}
}
