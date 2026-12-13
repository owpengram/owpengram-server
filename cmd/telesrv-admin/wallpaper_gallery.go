package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/admin"
)

// Wallpapers page: the server's wallpaper gallery (what clients show under
// "Choose a wallpaper"). Everything is proxied to the telesrv admin API,
// which owns the gallery (the embedded default set lives in that binary).

// galleryWallpaperLookAPI mirrors admin.WallpaperLook.
type galleryWallpaperLookAPI = admin.WallpaperLook

// handleWallpaperGalleryAPI lists the gallery. Never cached: the page
// re-reads it right after every change.
func (s *server) handleWallpaperGalleryAPI(w http.ResponseWriter, r *http.Request) {
	s.proxyAdminJSONNoStore(w, r, "/v1/wallpaper-gallery", 4<<20)
}

// handleWallpaperGalleryThumbAPI proxies one wallpaper's preview thumbnail.
func (s *server) handleWallpaperGalleryThumbAPI(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid wallpaper id")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet,
		fmt.Sprintf("%s/v1/wallpaper-gallery/%d/thumb", s.cfg.AdminAPIURL, id), nil)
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
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		writeAPIError(w, http.StatusBadGateway, "invalid thumbnail response")
		return
	}
	if resp.StatusCode != http.StatusOK {
		writeAPIError(w, resp.StatusCode, string(raw))
		return
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType != "image/jpeg" && contentType != "image/png" {
		writeAPIError(w, http.StatusBadGateway, "unexpected thumbnail type")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

type createGalleryWallpaperAPIRequest struct {
	CommandID string                  `json:"command_id"`
	Reason    string                  `json:"reason"`
	Confirm   bool                    `json:"confirm"`
	Kind      string                  `json:"kind"`
	Look      galleryWallpaperLookAPI `json:"look"`
}

// handleCreateGalleryWallpaperAPI adds a wallpaper: multipart "metadata"
// (createGalleryWallpaperAPIRequest) plus "file" for kind=image.
func (s *server) handleCreateGalleryWallpaperAPI(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, admin.MaxGalleryWallpaperUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid multipart form: "+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	var body createGalleryWallpaperAPIRequest
	dec := json.NewDecoder(strings.NewReader(r.FormValue("metadata")))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid metadata: "+err.Error())
		return
	}
	req := admin.CreateGalleryWallpaperRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "create-gallery-wallpaper"),
		Kind:        body.Kind,
		Look:        body.Look,
	}
	if body.Kind != "image" {
		result, err := s.callAdminMultipart(r.Context(), "/v1/wallpaper-gallery/create", req, "", nil)
		writeCommandResultAPI(w, result, err)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "an image file is required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, admin.MaxGalleryWallpaperUploadBytes+1))
	if err != nil || len(data) == 0 || len(data) > admin.MaxGalleryWallpaperUploadBytes {
		writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("the image is empty or larger than %d MB", admin.MaxGalleryWallpaperUploadBytes>>20))
		return
	}
	req.FileName = header.Filename
	result, err := s.callAdminMultipart(r.Context(), "/v1/wallpaper-gallery/create", req, header.Filename, data)
	writeCommandResultAPI(w, result, err)
}

type setGalleryWallpaperHiddenAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	ID        int64  `json:"id,string"`
	Hidden    bool   `json:"hidden"`
}

func (s *server) handleSetGalleryWallpaperHiddenAPI(w http.ResponseWriter, r *http.Request) {
	var body setGalleryWallpaperHiddenAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.SetGalleryWallpaperHiddenRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "set-gallery-wallpaper-hidden"),
		ID:          body.ID, Hidden: body.Hidden,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/wallpaper-gallery/set-hidden", req)
	writeCommandResultAPI(w, result, err)
}

type editGalleryWallpaperAPIRequest struct {
	CommandID string                  `json:"command_id"`
	Reason    string                  `json:"reason"`
	Confirm   bool                    `json:"confirm"`
	ID        int64                   `json:"id,string"`
	Look      galleryWallpaperLookAPI `json:"look"`
}

func (s *server) handleEditGalleryWallpaperAPI(w http.ResponseWriter, r *http.Request) {
	var body editGalleryWallpaperAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.EditGalleryWallpaperRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "edit-gallery-wallpaper"),
		ID:          body.ID, Look: body.Look,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/wallpaper-gallery/edit", req)
	writeCommandResultAPI(w, result, err)
}

type deleteGalleryWallpaperAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	ID        int64  `json:"id,string"`
}

func (s *server) handleDeleteGalleryWallpaperAPI(w http.ResponseWriter, r *http.Request) {
	var body deleteGalleryWallpaperAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.DeleteGalleryWallpaperRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "delete-gallery-wallpaper"),
		ID:          body.ID,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/wallpaper-gallery/delete", req)
	writeCommandResultAPI(w, result, err)
}

type reorderGalleryWallpapersAPIRequest struct {
	CommandID string   `json:"command_id"`
	Reason    string   `json:"reason"`
	Confirm   bool     `json:"confirm"`
	IDs       []string `json:"ids"`
}

func (s *server) handleReorderGalleryWallpapersAPI(w http.ResponseWriter, r *http.Request) {
	var body reorderGalleryWallpapersAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	ids := make([]int64, 0, len(body.IDs))
	for _, raw := range body.IDs {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id == 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid wallpaper id "+strconv.Quote(raw))
			return
		}
		ids = append(ids, id)
	}
	req := admin.ReorderGalleryWallpapersRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "reorder-gallery-wallpapers"),
		IDs:         ids,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/wallpaper-gallery/reorder", req)
	writeCommandResultAPI(w, result, err)
}

type resetWallpaperGalleryAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
}

func (s *server) handleResetWallpaperGalleryAPI(w http.ResponseWriter, r *http.Request) {
	var body resetWallpaperGalleryAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.ResetWallpaperGalleryRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "reset-wallpaper-gallery"),
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/wallpaper-gallery/reset", req)
	writeCommandResultAPI(w, result, err)
}
