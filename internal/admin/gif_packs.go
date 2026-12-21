package admin

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"

	"telesrv/internal/app/gifpack"
	"telesrv/internal/domain"
)

const (
	// ActionUploadGifPack stages and checks an uploaded GIF pack archive.
	// It changes nothing, so it is always recorded as a dry run.
	ActionUploadGifPack = "gif_packs.upload"
	// ActionInstallGifPack imports a staged upload and stores it in the
	// packs folder.
	ActionInstallGifPack = "gif_packs.install"
	// ActionRemoveGifPack takes an imported pack off the server.
	ActionRemoveGifPack = "gif_packs.remove"
)

var gifPackUploadIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
var gifPackIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// UploadGifPackRequest carries one GIF pack .zip uploaded in the admin
// panel. Archive is the upload body, streamed straight to disk -- never
// part of the JSON request.
type UploadGifPackRequest struct {
	CommandMeta
	FileName string    `json:"file_name"`
	Archive  io.Reader `json:"-"`
}

// UploadGifPack stores an uploaded pack next to the packs folder, checks it
// completely and dry-runs its import. Nothing reaches the catalog until
// InstallGifPack confirms it -- the same two steps as a gift pack upload. A
// broken archive is refused before any audit entry is written.
func (s *Service) UploadGifPack(ctx context.Context, req UploadGifPackRequest) (CommandResult, error) {
	if s == nil || s.gifPacks == nil {
		return CommandResult{}, fmt.Errorf("gif pack import is not configured")
	}
	if req.Archive == nil {
		return CommandResult{}, fmt.Errorf("pack zip is required")
	}
	// Checked before reading a possibly large archive; runCommand checks
	// the rest of the meta again.
	if strings.TrimSpace(req.Reason) == "" {
		return CommandResult{}, fmt.Errorf("reason is required")
	}
	req.DryRun = true
	up, err := s.gifPacks.Stage(ctx, req.FileName, req.Archive)
	if err != nil {
		return CommandResult{}, err
	}
	return s.runCommand(ctx, req.CommandMeta, ActionUploadGifPack, 0, domain.Peer{}, req, func() (CommandResult, error) {
		return CommandResult{
			Message: fmt.Sprintf("gif pack %q v%d checked: %s", up.Result.Name, up.Result.Version, up.Result.Status),
			Details: map[string]any{"upload": up},
		}, nil
	})
}

// GifPackUpload describes a staged upload with its GIF list, for the
// panel's preview.
func (s *Service) GifPackUpload(ctx context.Context, uploadID string) (gifpack.Upload, error) {
	if s == nil || s.gifPacks == nil {
		return gifpack.Upload{}, fmt.Errorf("gif pack import is not configured")
	}
	if !gifPackUploadIDPattern.MatchString(uploadID) {
		return gifpack.Upload{}, gifpack.ErrUploadNotFound
	}
	return s.gifPacks.GetUpload(ctx, uploadID)
}

// GifPackUploadGif returns one GIF of a staged upload (MP4 bytes).
func (s *Service) GifPackUploadGif(ctx context.Context, uploadID, gifID string) ([]byte, bool, error) {
	if s == nil || s.gifPacks == nil {
		return nil, false, fmt.Errorf("gif pack import is not configured")
	}
	if !gifPackUploadIDPattern.MatchString(uploadID) || !gifPackIDPattern.MatchString(gifID) {
		return nil, false, nil
	}
	return s.gifPacks.UploadGif(ctx, uploadID, gifID)
}

type InstallGifPackRequest struct {
	CommandMeta
	UploadID string `json:"upload_id"`
}

// InstallGifPack imports a staged upload: the archive moves into the packs
// folder (replacing older archives of the same pack) and the catalog is
// updated. A dry run re-checks it against the catalog as it is now.
func (s *Service) InstallGifPack(ctx context.Context, req InstallGifPackRequest) (CommandResult, error) {
	if s == nil || s.gifPacks == nil {
		return CommandResult{}, fmt.Errorf("gif pack import is not configured")
	}
	if !gifPackUploadIDPattern.MatchString(req.UploadID) {
		return CommandResult{}, fmt.Errorf("upload_id is invalid")
	}
	return s.runCommand(ctx, req.CommandMeta, ActionInstallGifPack, 0, domain.Peer{}, req, func() (CommandResult, error) {
		res, err := s.gifPacks.Install(ctx, req.UploadID, req.DryRun)
		details := map[string]any{"pack": res}
		if err != nil {
			return CommandResult{Details: details}, err
		}
		verb := string(res.Status)
		if req.DryRun {
			verb = "would be " + verb
		}
		return CommandResult{
			Message: fmt.Sprintf("gif pack %q v%d %s", res.Name, res.Version, verb),
			Details: details,
		}, nil
	})
}

type RemoveGifPackRequest struct {
	CommandMeta
	PackID string `json:"pack_id"`
}

// RemoveGifPack takes an imported pack off the server: its GIFs leave the
// catalog (documents stay, saved GIFs keep working), its archives leave the
// packs folder and its version record is dropped.
func (s *Service) RemoveGifPack(ctx context.Context, req RemoveGifPackRequest) (CommandResult, error) {
	if s == nil || s.gifPacks == nil {
		return CommandResult{}, fmt.Errorf("gif pack import is not configured")
	}
	if !gifPackIDPattern.MatchString(req.PackID) {
		return CommandResult{}, fmt.Errorf("pack_id is invalid")
	}
	return s.runCommand(ctx, req.CommandMeta, ActionRemoveGifPack, 0, domain.Peer{}, req, func() (CommandResult, error) {
		res, err := s.gifPacks.Remove(ctx, req.PackID, req.DryRun)
		details := map[string]any{"pack": res}
		if err != nil {
			return CommandResult{Details: details}, err
		}
		msg := fmt.Sprintf("gif pack %q removed: %d GIF(s) left the catalog", res.Name, res.Removed)
		if req.DryRun {
			msg = fmt.Sprintf("removing gif pack %q takes %d GIF(s) out of the catalog", res.Name, res.Removed)
		}
		return CommandResult{Message: msg, Details: details}, nil
	})
}
