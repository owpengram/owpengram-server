package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/admin"
	"telesrv/internal/app/stickerpack"
)

// The sticker pack upload goes through the same streaming proxy as GIF
// packs, always as a dry run.
func TestUploadStickerPackStreamsToAdminAPI(t *testing.T) {
	var gotMeta admin.UploadStickerPackRequest
	var gotFile []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sticker-packs/upload" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unexpected request", http.StatusTeapot)
			return
		}
		mr, err := r.MultipartReader()
		if err != nil {
			t.Errorf("upstream multipart: %v", err)
			return
		}
		part, _ := mr.NextPart()
		_ = json.NewDecoder(part).Decode(&gotMeta)
		part, _ = mr.NextPart()
		gotFile, _ = io.ReadAll(part)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(admin.CommandResult{CommandID: gotMeta.CommandID, Status: "completed", DryRun: true})
	}))
	t.Cleanup(upstream.Close)
	s := &server{cfg: uiConfig{AdminAPIURL: upstream.URL, AdminAPIToken: "tok"}}

	rec := httptest.NewRecorder()
	s.handleUploadStickerPackAPI(rec, panelUpload(t, `{"reason":"pack","confirm":true}`, []byte("zipbytes"), false))
	if rec.Code != http.StatusOK || string(gotFile) != "zipbytes" || !gotMeta.DryRun || !strings.HasPrefix(gotMeta.CommandID, "dry-upload-sticker-pack") {
		t.Fatalf("status %d meta %+v file %q: %s", rec.Code, gotMeta, gotFile, rec.Body.String())
	}
	big := panelUpload(t, `{"reason":"x"}`, []byte("z"), false)
	big.ContentLength = stickerpack.MaxArchiveSize + (2 << 20)
	rec = httptest.NewRecorder()
	s.handleUploadStickerPackAPI(rec, big)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d %s", rec.Code, rec.Body.String())
	}
}

// Preview files keep only the sticker content types, never what the
// upstream claims otherwise, and are not sniffed.
func TestStickerPackUploadFileProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/sticker-packs/uploads/"+strings.Repeat("a", 32)+"/files/101" && r.URL.Query().Get("thumb") == "1":
			w.Header().Set("Content-Type", "image/webp")
		case r.URL.Path == "/v1/sticker-packs/uploads/"+strings.Repeat("a", 32)+"/files/101":
			w.Header().Set("Content-Type", "text/html")
		default:
			http.Error(w, "nope", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte("data"))
	}))
	t.Cleanup(upstream.Close)
	s := &server{cfg: uiConfig{AdminAPIURL: upstream.URL, AdminAPIToken: "tok"}}
	get := func(path, docID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.SetPathValue("upload_id", strings.Repeat("a", 32))
		req.SetPathValue("document_id", docID)
		rec := httptest.NewRecorder()
		s.handleStickerPackUploadFileAPI(rec, req)
		return rec
	}
	if rec := get("/x?thumb=1", "101"); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("thumb: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := get("/x", "101"); rec.Header().Get("Content-Type") != "application/octet-stream" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("file content type %q", rec.Header().Get("Content-Type"))
	}
	if rec := get("/x", "abc"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", rec.Code)
	}
}
