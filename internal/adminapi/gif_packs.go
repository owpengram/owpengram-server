package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"telesrv/internal/admin"
	"telesrv/internal/app/gifpack"
)

// maxUploadMetadataBytes bounds the JSON "metadata" part of a streamed
// multipart upload.
const maxUploadMetadataBytes = 64 << 10

// handleUploadGifPack streams an uploaded GIF pack archive to disk (packs
// are ~100 MB, so it is never held in memory), checks it and dry-runs its
// import. The multipart body must carry the "metadata" part before the
// "file" part.
func (s *Server) handleUploadGifPack(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	if r.ContentLength > gifpack.MaxArchiveSize+(1<<20) {
		writeError(w, http.StatusRequestEntityTooLarge, gifpack.ErrArchiveTooLarge.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, gifpack.MaxArchiveSize+(1<<20))
	var req admin.UploadGifPackRequest
	file, fileName, err := streamedUpload(r, &req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.FileName == "" {
		req.FileName = fileName
	}
	req.Archive = file
	result, err := s.svc.UploadGifPack(r.Context(), req)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			err = gifpack.ErrArchiveTooLarge
		}
	}
	writeCommandResult(w, result, err)
}

// streamedUpload reads the "metadata" JSON part into meta and returns the
// following "file" part as a stream.
func streamedUpload(r *http.Request, meta any) (io.Reader, string, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, "", fmt.Errorf("invalid multipart form: %w", err)
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "metadata" {
		return nil, "", fmt.Errorf("the metadata part must come first")
	}
	dec := json.NewDecoder(io.LimitReader(part, maxUploadMetadataBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(meta); err != nil {
		return nil, "", fmt.Errorf("invalid metadata: %w", err)
	}
	part, err = mr.NextPart()
	if err != nil || part.FormName() != "file" {
		return nil, "", fmt.Errorf("pack zip file is required")
	}
	return part, part.FileName(), nil
}

func (s *Server) handleGifPackUpload(w http.ResponseWriter, r *http.Request) {
	up, err := s.svc.GifPackUpload(r.Context(), r.PathValue("upload_id"))
	if errors.Is(err, gifpack.ErrUploadNotFound) {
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

func (s *Server) handleGifPackUploadGif(w http.ResponseWriter, r *http.Request) {
	raw, found, err := s.svc.GifPackUploadGif(r.Context(), r.PathValue("upload_id"), r.PathValue("gif_id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "gif not found in the uploaded pack")
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) handleInstallGifPack(w http.ResponseWriter, r *http.Request) {
	var req admin.InstallGifPackRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	// Detached from the request: an import of a big pack can outlast the
	// proxy's read timeout, and it must not stop halfway when the
	// connection drops.
	result, err := s.svc.InstallGifPack(context.WithoutCancel(r.Context()), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleRemoveGifPack(w http.ResponseWriter, r *http.Request) {
	var req admin.RemoveGifPackRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.RemoveGifPack(context.WithoutCancel(r.Context()), req)
	writeCommandResult(w, result, err)
}
