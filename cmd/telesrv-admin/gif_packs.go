package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"

	"telesrv/internal/admin"
	"telesrv/internal/app/gifpack"
)

var (
	gifPackUploadIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
	gifPackTokenPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

type uploadGifPackAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
}

// handleUploadGifPackAPI streams a GIF pack .zip from the browser to the
// main server, which stores, checks and dry-runs it. The archive (~100 MB)
// is never held in memory here. Expected multipart order: "metadata", then
// "file" -- the order the panel's FormData sends them in.
func (s *server) handleUploadGifPackAPI(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	limit := int64(gifpack.MaxArchiveSize + (1 << 20))
	if r.ContentLength > limit {
		writeAPIError(w, http.StatusRequestEntityTooLarge, gifpack.ErrArchiveTooLarge.Error())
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
	// An upload only stages the pack; it is always a dry run. Importing is
	// the separate install-gif-pack action.
	req := admin.UploadGifPackRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, false, "upload-gif-pack"),
		FileName:    file.FileName(),
	}
	result, err := s.callAdminMultipartStream(r.Context(), "/v1/gif-packs/upload", req, file.FileName(), file)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			err = gifpack.ErrArchiveTooLarge
			result.Error = err.Error()
		}
	}
	writeCommandResultAPI(w, result, err)
}

// callAdminMultipartStream is callAdminMultipart for a large file: the
// multipart body is written to the upstream request as src is read.
func (s *server) callAdminMultipartStream(ctx context.Context, apiPath string, metadata any, fileName string, src io.Reader) (admin.CommandResult, error) {
	meta, err := json.Marshal(metadata)
	if err != nil {
		return admin.CommandResult{}, err
	}
	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)
	copyErr := make(chan error, 1)
	go func() {
		err := func() error {
			if err := writer.WriteField("metadata", string(meta)); err != nil {
				return err
			}
			part, err := writer.CreateFormFile("file", fileName)
			if err != nil {
				return err
			}
			if _, err := io.Copy(part, src); err != nil {
				return err
			}
			return writer.Close()
		}()
		copyErr <- err
		_ = pw.CloseWithError(err)
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.AdminAPIURL+apiPath, pr)
	if err != nil {
		_ = pr.CloseWithError(err)
		return admin.CommandResult{}, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+s.cfg.AdminAPIToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		_ = pr.CloseWithError(err)
		if cerr := <-copyErr; cerr != nil {
			return admin.CommandResult{}, cerr
		}
		return admin.CommandResult{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	// The upstream may answer before reading the whole file (a bad zip
	// header, a missing reason); stop the copy instead of waiting for it.
	_ = pr.CloseWithError(io.ErrClosedPipe)
	if cerr := <-copyErr; cerr != nil && !errors.Is(cerr, io.ErrClosedPipe) {
		var tooBig *http.MaxBytesError
		if errors.As(cerr, &tooBig) {
			return admin.CommandResult{}, cerr
		}
	}
	var result admin.CommandResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return result, fmt.Errorf("admin api %s: status=%d body=%s", apiPath, resp.StatusCode, string(raw))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if result.Error == "" {
			result.Error = resp.Status
		}
		return result, errors.New(result.Error)
	}
	return result, nil
}

// handleGifPackUploadAPI describes a staged upload, with its GIF list.
func (s *server) handleGifPackUploadAPI(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("upload_id")
	if !gifPackUploadIDPattern.MatchString(id) {
		writeAPIError(w, http.StatusBadRequest, "invalid upload id")
		return
	}
	s.proxyAdminJSONNoStore(w, r, "/v1/gif-packs/uploads/"+id, 8<<20)
}

// handleGifPackUploadGifAPI proxies one GIF (MP4) of a staged upload for
// the preview grid.
func (s *server) handleGifPackUploadGifAPI(w http.ResponseWriter, r *http.Request) {
	id, gifID := r.PathValue("upload_id"), r.PathValue("gif_id")
	if !gifPackUploadIDPattern.MatchString(id) || !gifPackTokenPattern.MatchString(gifID) {
		writeAPIError(w, http.StatusBadRequest, "invalid gif")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet,
		s.cfg.AdminAPIURL+"/v1/gif-packs/uploads/"+id+"/gifs/"+gifID, nil)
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
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, gifpack.MaxFileSize))
}

type installGifPackAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	UploadID  string `json:"upload_id"`
}

// handleInstallGifPackAPI imports a staged upload into the catalog.
func (s *server) handleInstallGifPackAPI(w http.ResponseWriter, r *http.Request) {
	var body installGifPackAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	if !gifPackUploadIDPattern.MatchString(body.UploadID) {
		writeAPIError(w, http.StatusBadRequest, "invalid upload id")
		return
	}
	req := admin.InstallGifPackRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "install-gif-pack"),
		UploadID:    body.UploadID,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/gif-packs/install", req)
	writeCommandResultAPI(w, result, err)
}

type removeGifPackAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	PackID    string `json:"pack_id"`
}

// handleRemoveGifPackAPI takes an imported pack off the server.
func (s *server) handleRemoveGifPackAPI(w http.ResponseWriter, r *http.Request) {
	var body removeGifPackAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	if !gifPackTokenPattern.MatchString(body.PackID) {
		writeAPIError(w, http.StatusBadRequest, "invalid pack id")
		return
	}
	req := admin.RemoveGifPackRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "remove-gif-pack"),
		PackID:      body.PackID,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/gif-packs/remove", req)
	writeCommandResultAPI(w, result, err)
}
