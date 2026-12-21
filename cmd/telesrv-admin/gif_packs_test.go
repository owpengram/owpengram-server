package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/admin"
	"telesrv/internal/app/gifpack"
)

func panelUpload(t *testing.T, metadata string, file []byte, fileFirst bool) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	writeFile := func() {
		part, _ := mw.CreateFormFile("file", "owpengram-gifs-v2.zip")
		_, _ = part.Write(file)
	}
	if fileFirst {
		writeFile()
	}
	_ = mw.WriteField("metadata", metadata)
	if !fileFirst {
		writeFile()
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/actions/upload-gif-pack", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

// The panel streams the browser's upload to the main server unchanged, as a
// dry run carrying the operator's reason; the upstream answer comes back.
func TestUploadGifPackStreamsToAdminAPI(t *testing.T) {
	archive := bytes.Repeat([]byte("zipdata-"), 200_000) // 1.6 MB, more than one pipe buffer
	var gotMeta admin.UploadGifPackRequest
	var gotFile []byte
	var gotName string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/gif-packs/upload" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unexpected request", http.StatusTeapot)
			return
		}
		mr, err := r.MultipartReader()
		if err != nil {
			t.Errorf("upstream multipart: %v", err)
			return
		}
		part, _ := mr.NextPart()
		if part.FormName() != "metadata" {
			t.Errorf("first part = %q", part.FormName())
		}
		_ = json.NewDecoder(part).Decode(&gotMeta)
		part, _ = mr.NextPart()
		gotName = part.FileName()
		gotFile, _ = io.ReadAll(part)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(admin.CommandResult{CommandID: gotMeta.CommandID, Status: "completed", DryRun: true, Message: "checked"})
	}))
	t.Cleanup(upstream.Close)
	s := &server{cfg: uiConfig{AdminAPIURL: upstream.URL, AdminAPIToken: "tok"}}

	rec := httptest.NewRecorder()
	s.handleUploadGifPackAPI(rec, panelUpload(t, `{"command_id":"","reason":"new pack","confirm":true}`, archive, false))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(gotFile, archive) || gotName != "owpengram-gifs-v2.zip" {
		t.Fatalf("upstream got %d bytes named %q, want %d", len(gotFile), gotName, len(archive))
	}
	// confirm:true in the browser's metadata cannot skip the dry run: an
	// upload only ever stages the pack.
	if !gotMeta.DryRun || gotMeta.Reason != "new pack" || !strings.HasPrefix(gotMeta.CommandID, "dry-upload-gif-pack") {
		t.Fatalf("upstream metadata = %+v", gotMeta)
	}

	rec = httptest.NewRecorder()
	s.handleUploadGifPackAPI(rec, panelUpload(t, `{"reason":"x"}`, archive, true))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "metadata") {
		t.Fatalf("file first: %d %s", rec.Code, rec.Body.String())
	}

	big := panelUpload(t, `{"reason":"x"}`, archive, false)
	big.ContentLength = gifpack.MaxArchiveSize + (2 << 20)
	rec = httptest.NewRecorder()
	s.handleUploadGifPackAPI(rec, big)
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "512 MB") {
		t.Fatalf("too large: %d %s", rec.Code, rec.Body.String())
	}
}

// An upstream refusal (a bad zip) reaches the operator as the error text.
func TestUploadGifPackReportsUpstreamError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(admin.CommandResult{Status: "failed", Message: "command failed", Error: "bad.zip: zip: not a valid zip file"})
	}))
	t.Cleanup(upstream.Close)
	s := &server{cfg: uiConfig{AdminAPIURL: upstream.URL, AdminAPIToken: "tok"}}
	rec := httptest.NewRecorder()
	s.handleUploadGifPackAPI(rec, panelUpload(t, `{"reason":"x"}`, []byte("junk"), false))
	if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "not a valid zip file") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
}
