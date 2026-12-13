package adminapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/admin"
	"telesrv/internal/domain"
)

// Wallpaper gallery: the server's "Choose a wallpaper" list, edited on the
// admin panel's Wallpapers page (admin.Service.WallpaperGallery and the
// *GalleryWallpaper commands).

func (s *Server) handleWallpaperGallery(w http.ResponseWriter, r *http.Request) {
	view, err := s.svc.WallpaperGallery(r.Context())
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, domain.ErrGalleryWallpaperUnavailable) {
			status = http.StatusServiceUnavailable
		}
		writeError(w, status, err.Error())
		return
	}
	if view.Wallpapers == nil {
		view.Wallpapers = []admin.GalleryWallpaperView{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleWallpaperGalleryThumb(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 {
		writeError(w, http.StatusBadRequest, "invalid wallpaper id")
		return
	}
	raw, contentType, found, err := s.svc.WallpaperGalleryThumb(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "wallpaper thumbnail not found")
		return
	}
	w.Header().Set("Content-Type", contentType)
	// A wallpaper's file never changes (an edit changes colours only).
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

// handleCreateGalleryWallpaper takes multipart: "metadata" (the request JSON)
// and, for an image wallpaper, "file".
func (s *Server) handleCreateGalleryWallpaper(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, admin.MaxGalleryWallpaperUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid multipart form: "+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	var req admin.CreateGalleryWallpaperRequest
	dec := json.NewDecoder(strings.NewReader(r.FormValue("metadata")))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid metadata: "+err.Error())
		return
	}
	if req.Kind == string(domain.GalleryWallpaperImage) {
		file, header, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "image file is required")
			return
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, admin.MaxGalleryWallpaperUploadBytes+1))
		if err != nil || len(data) == 0 || len(data) > admin.MaxGalleryWallpaperUploadBytes {
			writeError(w, http.StatusBadRequest, "image file is empty or too large")
			return
		}
		req.Data = data
		if req.FileName == "" && header != nil {
			req.FileName = header.Filename
		}
	}
	result, err := s.svc.CreateGalleryWallpaper(r.Context(), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleSetGalleryWallpaperHidden(w http.ResponseWriter, r *http.Request) {
	var req admin.SetGalleryWallpaperHiddenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.SetGalleryWallpaperHidden(r.Context(), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleEditGalleryWallpaper(w http.ResponseWriter, r *http.Request) {
	var req admin.EditGalleryWallpaperRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.EditGalleryWallpaper(r.Context(), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleDeleteGalleryWallpaper(w http.ResponseWriter, r *http.Request) {
	var req admin.DeleteGalleryWallpaperRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.DeleteGalleryWallpaper(r.Context(), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleReorderGalleryWallpapers(w http.ResponseWriter, r *http.Request) {
	var req admin.ReorderGalleryWallpapersRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.ReorderGalleryWallpapers(r.Context(), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleResetWallpaperGallery(w http.ResponseWriter, r *http.Request) {
	var req admin.ResetWallpaperGalleryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.ResetWallpaperGallery(r.Context(), req)
	writeCommandResult(w, result, err)
}
