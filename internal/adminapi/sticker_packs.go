package adminapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"telesrv/internal/admin"
	"telesrv/internal/app/stickerpack"
)

func (s *Server) handleImportStickerPacks(w http.ResponseWriter, r *http.Request) {
	var req admin.ImportStickerPacksRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	// Detached: a long import must not stop halfway when the panel (or a
	// proxy timeout) drops the connection.
	result, err := s.svc.ImportStickerPacks(context.WithoutCancel(r.Context()), req)
	writeCommandResult(w, result, err)
}

// handleUploadStickerPack streams an uploaded pack archive to disk, checks
// it and dry-runs its import ("metadata" part first, then "file").
func (s *Server) handleUploadStickerPack(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	if r.ContentLength > stickerpack.MaxArchiveSize+(1<<20) {
		writeError(w, http.StatusRequestEntityTooLarge, stickerpack.ErrArchiveTooLarge.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, stickerpack.MaxArchiveSize+(1<<20))
	var req admin.UploadStickerPackRequest
	file, fileName, err := streamedUpload(r, &req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.FileName == "" {
		req.FileName = fileName
	}
	req.Archive = file
	result, err := s.svc.UploadStickerPack(r.Context(), req)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			err = stickerpack.ErrArchiveTooLarge
		}
	}
	writeCommandResult(w, result, err)
}

func (s *Server) handleStickerPackUpload(w http.ResponseWriter, r *http.Request) {
	up, err := s.svc.StickerPackUpload(r.Context(), r.PathValue("upload_id"))
	if errors.Is(err, stickerpack.ErrUploadNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, up)
}

// handleStickerPackUploadFile serves one item of a staged upload (or, with
// ?thumb=1, its preview image) for the panel's preview grid.
func (s *Server) handleStickerPackUploadFile(w http.ResponseWriter, r *http.Request) {
	docID, err := strconv.ParseInt(r.PathValue("document_id"), 10, 64)
	if err != nil || docID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid document id")
		return
	}
	raw, mime, found, err := s.svc.StickerPackUploadFile(r.Context(), r.PathValue("upload_id"), docID, r.URL.Query().Get("thumb") == "1")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "file not found in the uploaded pack")
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) handleInstallStickerPack(w http.ResponseWriter, r *http.Request) {
	var req admin.InstallStickerPackRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.InstallStickerPack(context.WithoutCancel(r.Context()), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleRemoveStickerPack(w http.ResponseWriter, r *http.Request) {
	var req admin.RemoveStickerPackRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.RemoveStickerPack(context.WithoutCancel(r.Context()), req)
	writeCommandResult(w, result, err)
}
