package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"telesrv/internal/admin"
	"telesrv/internal/app/stickerpack"
)

var stickerPackTokenPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// handleStickerPacksAPI lists the imported sticker packs (?kind=stickers
// also lists the system pack).
func (s *server) handleStickerPacksAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	packs, err := s.read.ListStickerPacks(r.Context(), r.URL.Query().Get("kind"))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"packs": packs})
}

func (s *server) handleImportStickerPacksAPI(w http.ResponseWriter, r *http.Request) {
	var body importGifPacksAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.ImportStickerPacksRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "import-sticker-packs"),
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/sticker-packs/import", req)
	writeCommandResultAPI(w, result, err)
}

// handleUploadStickerPackAPI streams a pack .zip from the browser to the
// main server, which stores, checks and dry-runs it ("metadata", then
// "file").
func (s *server) handleUploadStickerPackAPI(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	limit := int64(stickerpack.MaxArchiveSize + (1 << 20))
	if r.ContentLength > limit {
		writeAPIError(w, http.StatusRequestEntityTooLarge, stickerpack.ErrArchiveTooLarge.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	mr, err := r.MultipartReader()
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid multipart form: "+err.Error())
		return
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "metadata" {
		writeAPIError(w, http.StatusBadRequest, "the metadata part must come first")
		return
	}
	var body uploadGifPackAPIRequest
	dec := json.NewDecoder(io.LimitReader(part, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid metadata: "+err.Error())
		return
	}
	file, err := mr.NextPart()
	if err != nil || file.FormName() != "file" {
		writeAPIError(w, http.StatusBadRequest, "pack zip file is required")
		return
	}
	req := admin.UploadStickerPackRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, false, "upload-sticker-pack"),
		FileName:    file.FileName(),
	}
	result, err := s.callAdminMultipartStream(r.Context(), "/v1/sticker-packs/upload", req, file.FileName(), file)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			err = stickerpack.ErrArchiveTooLarge
			result.Error = err.Error()
		}
	}
	writeCommandResultAPI(w, result, err)
}

func (s *server) handleStickerPackUploadAPI(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("upload_id")
	if !gifPackUploadIDPattern.MatchString(id) {
		writeAPIError(w, http.StatusBadRequest, "invalid upload id")
		return
	}
	s.proxyAdminJSONNoStore(w, r, "/v1/sticker-packs/uploads/"+id, 16<<20)
}

// handleStickerPackUploadFileAPI proxies one item (or ?thumb=1 its preview)
// of a staged upload for the preview grid.
func (s *server) handleStickerPackUploadFileAPI(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("upload_id")
	docID, err := strconv.ParseInt(r.PathValue("document_id"), 10, 64)
	if !gifPackUploadIDPattern.MatchString(id) || err != nil || docID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid file")
		return
	}
	url := s.cfg.AdminAPIURL + "/v1/sticker-packs/uploads/" + id + "/files/" + strconv.FormatInt(docID, 10)
	if r.URL.Query().Get("thumb") == "1" {
		url += "?thumb=1"
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.AdminAPIToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		writeAPIError(w, resp.StatusCode, string(raw))
		return
	}
	switch ct := resp.Header.Get("Content-Type"); ct {
	case "video/webm", "application/x-tgsticker", "image/webp", "image/png", "image/jpeg":
		w.Header().Set("Content-Type", ct)
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 2<<20))
}

func (s *server) handleInstallStickerPackAPI(w http.ResponseWriter, r *http.Request) {
	var body installGifPackAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	if !gifPackUploadIDPattern.MatchString(body.UploadID) {
		writeAPIError(w, http.StatusBadRequest, "invalid upload id")
		return
	}
	req := admin.InstallStickerPackRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "install-sticker-pack"),
		UploadID:    body.UploadID,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/sticker-packs/install", req)
	writeCommandResultAPI(w, result, err)
}

func (s *server) handleRemoveStickerPackAPI(w http.ResponseWriter, r *http.Request) {
	var body removeGifPackAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	if !stickerPackTokenPattern.MatchString(body.PackID) {
		writeAPIError(w, http.StatusBadRequest, "invalid pack id")
		return
	}
	req := admin.RemoveStickerPackRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "remove-sticker-pack"),
		PackID:      body.PackID,
	}
	result, status, err := s.callAdminCommand(r.Context(), "/v1/sticker-packs/remove", req)
	writeCommandResultConflictAPI(w, result, status, err)
}
