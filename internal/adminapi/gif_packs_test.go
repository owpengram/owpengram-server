package adminapi

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"telesrv/internal/admin"
	"telesrv/internal/app/gifpack"
	"telesrv/internal/domain"
)

// gifPackStore is an in-memory gifpack.Store.
type gifPackStore struct {
	entries map[int64]domain.GifCatalogEntry
	digests map[int64]string
	packs   map[string]domain.GifPack
	nextDoc int64
}

func (s *gifPackStore) GifPack(_ context.Context, id string) (domain.GifPack, bool, error) {
	p, ok := s.packs[id]
	return p, ok, nil
}
func (s *gifPackStore) SaveGifPack(_ context.Context, p domain.GifPack) error {
	s.packs[p.PackID] = p
	return nil
}
func (s *gifPackStore) ListGifCatalog(context.Context, bool, int) ([]domain.GifCatalogEntry, error) {
	out := make([]domain.GifCatalogEntry, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e)
	}
	return out, nil
}
func (s *gifPackStore) GifCatalogDocumentSHA256(_ context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	for _, id := range ids {
		if d, ok := s.digests[id]; ok {
			out[id] = d
		}
	}
	return out, nil
}
func (s *gifPackStore) PutGifCatalogPackEntry(_ context.Context, e domain.GifCatalogEntry) (domain.GifCatalogEntry, error) {
	s.entries[e.ID] = e
	return e, nil
}
func (s *gifPackStore) DeleteGifCatalogEntry(_ context.Context, id int64) (bool, error) {
	_, ok := s.entries[id]
	delete(s.entries, id)
	return ok, nil
}
func (s *gifPackStore) DeleteGifPack(_ context.Context, id string) (bool, error) {
	_, ok := s.packs[id]
	delete(s.packs, id)
	return ok, nil
}
func (s *gifPackStore) ImportGifPackDocument(_ context.Context, _ string, data []byte, _, _ int, _ float64) (domain.Document, error) {
	s.nextDoc++
	sum := sha256.Sum256(data)
	s.digests[s.nextDoc] = hex.EncodeToString(sum[:])
	return domain.Document{ID: s.nextDoc}, nil
}

type memCommands struct{ items map[string]domain.AdminCommand }

func (m *memCommands) BeginCommand(_ context.Context, cmd domain.AdminCommand) (domain.AdminCommand, bool, error) {
	if existing, ok := m.items[cmd.CommandID]; ok {
		return existing, false, nil
	}
	m.items[cmd.CommandID] = cmd
	return cmd, true, nil
}
func (m *memCommands) FinishCommand(_ context.Context, id string, status domain.AdminCommandStatus, result []byte, errText string) (domain.AdminCommand, error) {
	cmd := m.items[id]
	cmd.Status, cmd.ResultJSON, cmd.Error = status, result, errText
	m.items[id] = cmd
	return cmd, nil
}

// testGifPackZip builds a valid two-GIF pack archive.
func testGifPackZip(t *testing.T, version int) []byte {
	t.Helper()
	files := map[string][]byte{
		"gifs/hug.mp4":  []byte("\x00\x00\x00\x18ftypisomhug"),
		"gifs/rage.mp4": []byte("\x00\x00\x00\x18ftypisomrage"),
	}
	var gifs []map[string]any
	for _, id := range []string{"hug", "rage"} {
		sum := sha256.Sum256(files["gifs/"+id+".mp4"])
		gifs = append(gifs, map[string]any{
			"id": id, "title": strings.ToUpper(id), "category": "Love", "file": "gifs/" + id + ".mp4",
			"sha256": hex.EncodeToString(sum[:]), "width": 320, "height": 240, "duration": 2,
		})
	}
	manifest, _ := json.Marshal(map[string]any{"format": 1, "pack_id": "reactions", "name": "Reactions", "version": version, "gifs": gifs})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		w, _ := zw.Create(name)
		_, _ = w.Write(data)
	}
	add("pack.json", manifest)
	for name, data := range files {
		add(name, data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func uploadRequest(t *testing.T, commandID string, archive []byte, fileFirst bool) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	meta := func() {
		_ = mw.WriteField("metadata", fmt.Sprintf(`{"command_id":%q,"actor":"ops","reason":"new pack","dry_run":true}`, commandID))
	}
	file := func() {
		part, _ := mw.CreateFormFile("file", "reactions.zip")
		_, _ = part.Write(archive)
	}
	if fileFirst {
		file()
		meta()
	} else {
		meta()
		file()
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/gif-packs/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer master")
	return req
}

func jsonRequest(path, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer master")
	return req
}

func decodeResult(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return out
}

func uploadResult(t *testing.T, res map[string]any) (string, map[string]any) {
	t.Helper()
	details, _ := res["details"].(map[string]any)
	up, _ := details["upload"].(map[string]any)
	result, _ := up["result"].(map[string]any)
	id, _ := up["upload_id"].(string)
	if id == "" || result == nil {
		t.Fatalf("no upload in %+v", res)
	}
	return id, result
}

// The whole panel flow over HTTP: upload (streamed, checked, dry run) ->
// preview -> confirm -> the same archive again is up to date; a bad zip, a
// too-large body and a file sent before its metadata are refused clearly.
func TestGifPackUploadFlowOverHTTP(t *testing.T) {
	store := &gifPackStore{entries: map[int64]domain.GifCatalogEntry{}, digests: map[int64]string{}, packs: map[string]domain.GifPack{}}
	dir := t.TempDir()
	folder := gifpack.NewFolder(gifpack.NewImporter(store, store, nil), dir)
	svc := admin.NewService(admin.Dependencies{
		Commands: &memCommands{items: map[string]domain.AdminCommand{}},
		GifPacks: folder,
		Now:      func() time.Time { return time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) },
	})
	srv := &Server{token: "master", svc: svc}
	h := srv.routes()
	archive := testGifPackZip(t, 1)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(t, "up-1", archive, false))
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status %d: %s", rec.Code, rec.Body.String())
	}
	res := decodeResult(t, rec)
	if res["dry_run"] != true || res["action"] != admin.ActionUploadGifPack {
		t.Fatalf("upload result = %+v", res)
	}
	id, dry := uploadResult(t, res)
	if dry["status"] != "imported" || dry["uploaded"] != float64(2) || dry["pack_id"] != "reactions" {
		t.Fatalf("dry run = %+v", dry)
	}
	if len(store.entries) != 0 {
		t.Fatal("upload must not touch the catalog")
	}

	rec = httptest.NewRecorder()
	get := httptest.NewRequest(http.MethodGet, "/v1/gif-packs/uploads/"+id, nil)
	get.Header.Set("Authorization", "Bearer master")
	h.ServeHTTP(rec, get)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"rage"`) {
		t.Fatalf("get upload %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	gif := httptest.NewRequest(http.MethodGet, "/v1/gif-packs/uploads/"+id+"/gifs/hug", nil)
	gif.Header.Set("Authorization", "Bearer master")
	h.ServeHTTP(rec, gif)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "video/mp4" || !strings.HasSuffix(rec.Body.String(), "ftypisomhug") {
		t.Fatalf("get gif %d %q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, jsonRequest("/v1/gif-packs/install", fmt.Sprintf(`{"command_id":"in-1","actor":"ops","reason":"go","dry_run":false,"upload_id":%q}`, id)))
	if rec.Code != http.StatusOK {
		t.Fatalf("install status %d: %s", rec.Code, rec.Body.String())
	}
	if res := decodeResult(t, rec); res["status"] != "completed" || len(store.entries) != 2 || store.packs["reactions"].Version != 1 {
		t.Fatalf("install = %+v entries=%d", res, len(store.entries))
	}
	if _, err := os.Stat(filepath.Join(dir, "reactions-v1.zip")); err != nil {
		t.Fatalf("pack not stored in the folder: %v", err)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(t, "up-2", archive, false))
	if _, again := uploadResult(t, decodeResult(t, rec)); again["status"] != "up_to_date" {
		t.Fatalf("re-upload = %+v", again)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(t, "up-bad", []byte("not a zip at all"), false))
	if res := decodeResult(t, rec); rec.Code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(res["error"]), "zip") {
		t.Fatalf("bad zip %d: %+v", rec.Code, res)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(t, "up-order", archive, true))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "metadata") {
		t.Fatalf("file before metadata %d: %s", rec.Code, rec.Body.String())
	}

	big := uploadRequest(t, "up-big", archive, false)
	big.ContentLength = gifpack.MaxArchiveSize + (2 << 20)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, big)
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "512 MB") {
		t.Fatalf("too large %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, jsonRequest("/v1/gif-packs/install", `{"command_id":"in-2","actor":"ops","reason":"go","dry_run":false,"upload_id":"`+strings.Repeat("0", 32)+`"}`))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "upload it again") {
		t.Fatalf("unknown upload %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, jsonRequest("/v1/gif-packs/remove", `{"command_id":"rm-1","actor":"ops","reason":"gone","dry_run":false,"pack_id":"reactions"}`))
	if rec.Code != http.StatusOK || len(store.entries) != 0 || len(store.packs) != 0 {
		t.Fatalf("remove %d: %s", rec.Code, rec.Body.String())
	}
}
