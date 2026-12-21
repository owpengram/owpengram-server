package admin

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"

	"telesrv/internal/app/stickerpack"
	"telesrv/internal/domain"
)

const (
	// ActionImportStickerPacks imports every pack in the packs folder now.
	ActionImportStickerPacks = "sticker_packs.import"
	// ActionUploadStickerPack stages and checks an uploaded pack archive.
	// It changes nothing, so it is always recorded as a dry run.
	ActionUploadStickerPack = "sticker_packs.upload"
	// ActionInstallStickerPack imports a staged upload.
	ActionInstallStickerPack = "sticker_packs.install"
	// ActionRemoveStickerPack takes an imported pack off the server.
	ActionRemoveStickerPack = "sticker_packs.remove"
)

var (
	stickerPackUploadIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
	stickerPackIDPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

// StickerPackImporter is the server's sticker packs folder
// (*stickerpack.Folder bound to TELESRV_STICKER_PACKS_DIR).
type StickerPackImporter interface {
	ImportStickerPacks(ctx context.Context, dryRun bool) ([]stickerpack.Result, error)
	Stage(ctx context.Context, fileName string, archive io.Reader) (stickerpack.Upload, error)
	GetUpload(ctx context.Context, uploadID string) (stickerpack.Upload, error)
	UploadFile(ctx context.Context, uploadID string, documentID int64, thumb bool) ([]byte, string, bool, error)
	Install(ctx context.Context, uploadID string, dryRun bool) (stickerpack.InstallResult, error)
	Remove(ctx context.Context, packID string, dryRun bool) (stickerpack.RemoveResult, error)
}

type ImportStickerPacksRequest struct {
	CommandMeta
}

// ImportStickerPacks imports the sticker packs in the server's packs folder
// now, without waiting for a restart. A dry run reports what each would do.
func (s *Service) ImportStickerPacks(ctx context.Context, req ImportStickerPacksRequest) (CommandResult, error) {
	if s == nil || s.stickerPacks == nil {
		return CommandResult{}, fmt.Errorf("sticker pack import is not configured")
	}
	return s.runCommand(ctx, req.CommandMeta, ActionImportStickerPacks, 0, domain.Peer{}, req, func() (CommandResult, error) {
		results, err := s.stickerPacks.ImportStickerPacks(ctx, req.DryRun)
		details := map[string]any{"packs": results}
		if err != nil {
			return CommandResult{Details: details}, err
		}
		failed := 0
		for _, r := range results {
			if r.Error != "" {
				failed++
			}
		}
		verb := "imported"
		if req.DryRun {
			verb = "checked"
		}
		msg := fmt.Sprintf("%d sticker pack(s) %s", len(results)-failed, verb)
		if failed > 0 {
			msg += fmt.Sprintf(", %d failed", failed)
		}
		return CommandResult{Message: msg, Details: details}, nil
	})
}

// UploadStickerPackRequest carries one pack .zip uploaded in the admin
// panel; Archive is streamed straight to disk.
type UploadStickerPackRequest struct {
	CommandMeta
	FileName string    `json:"file_name"`
	Archive  io.Reader `json:"-"`
}

// UploadStickerPack stores an uploaded pack aside, checks every file and
// dry-runs its import. Nothing changes until InstallStickerPack.
func (s *Service) UploadStickerPack(ctx context.Context, req UploadStickerPackRequest) (CommandResult, error) {
	if s == nil || s.stickerPacks == nil {
		return CommandResult{}, fmt.Errorf("sticker pack import is not configured")
	}
	if req.Archive == nil {
		return CommandResult{}, fmt.Errorf("pack zip is required")
	}
	if strings.TrimSpace(req.Reason) == "" {
		return CommandResult{}, fmt.Errorf("reason is required")
	}
	req.DryRun = true
	up, err := s.stickerPacks.Stage(ctx, req.FileName, req.Archive)
	if err != nil {
		return CommandResult{}, err
	}
	return s.runCommand(ctx, req.CommandMeta, ActionUploadStickerPack, 0, domain.Peer{}, req, func() (CommandResult, error) {
		return CommandResult{
			Message: fmt.Sprintf("sticker pack %q v%d checked: %s", up.Result.Name, up.Result.Version, up.Result.Status),
			Details: map[string]any{"upload": up},
		}, nil
	})
}

// StickerPackUpload describes a staged upload with its sets and items.
func (s *Service) StickerPackUpload(ctx context.Context, uploadID string) (stickerpack.Upload, error) {
	if s == nil || s.stickerPacks == nil {
		return stickerpack.Upload{}, fmt.Errorf("sticker pack import is not configured")
	}
	if !stickerPackUploadIDPattern.MatchString(uploadID) {
		return stickerpack.Upload{}, stickerpack.ErrUploadNotFound
	}
	return s.stickerPacks.GetUpload(ctx, uploadID)
}

// StickerPackUploadFile returns one item file (or its thumb) of a staged
// upload with its content type.
func (s *Service) StickerPackUploadFile(ctx context.Context, uploadID string, documentID int64, thumb bool) ([]byte, string, bool, error) {
	if s == nil || s.stickerPacks == nil {
		return nil, "", false, fmt.Errorf("sticker pack import is not configured")
	}
	if !stickerPackUploadIDPattern.MatchString(uploadID) || documentID <= 0 {
		return nil, "", false, nil
	}
	return s.stickerPacks.UploadFile(ctx, uploadID, documentID, thumb)
}

type InstallStickerPackRequest struct {
	CommandMeta
	UploadID string `json:"upload_id"`
}

// InstallStickerPack imports a staged upload: the archive moves into the
// packs folder (replacing older archives of the same pack) and its sets are
// created or upgraded in place. A dry run re-checks it.
func (s *Service) InstallStickerPack(ctx context.Context, req InstallStickerPackRequest) (CommandResult, error) {
	if s == nil || s.stickerPacks == nil {
		return CommandResult{}, fmt.Errorf("sticker pack import is not configured")
	}
	if !stickerPackUploadIDPattern.MatchString(req.UploadID) {
		return CommandResult{}, fmt.Errorf("upload_id is invalid")
	}
	return s.runCommand(ctx, req.CommandMeta, ActionInstallStickerPack, 0, domain.Peer{}, req, func() (CommandResult, error) {
		res, err := s.stickerPacks.Install(ctx, req.UploadID, req.DryRun)
		details := map[string]any{"pack": res}
		if err != nil {
			return CommandResult{Details: details}, err
		}
		verb := string(res.Status)
		if req.DryRun {
			verb = "would be " + verb
		}
		return CommandResult{
			Message: fmt.Sprintf("sticker pack %q v%d %s", res.Name, res.Version, verb),
			Details: details,
		}, nil
	})
}

type RemoveStickerPackRequest struct {
	CommandMeta
	PackID string `json:"pack_id"`
}

// RemoveStickerPack takes an imported pack off the server: its sets are
// soft-deleted (documents stay), its archives leave the packs folder and its
// version record is dropped. The system pack can't be removed.
func (s *Service) RemoveStickerPack(ctx context.Context, req RemoveStickerPackRequest) (CommandResult, error) {
	if s == nil || s.stickerPacks == nil {
		return CommandResult{}, fmt.Errorf("sticker pack import is not configured")
	}
	if !stickerPackIDPattern.MatchString(req.PackID) {
		return CommandResult{}, fmt.Errorf("pack_id is invalid")
	}
	return s.runCommand(ctx, req.CommandMeta, ActionRemoveStickerPack, 0, domain.Peer{}, req, func() (CommandResult, error) {
		res, err := s.stickerPacks.Remove(ctx, req.PackID, req.DryRun)
		details := map[string]any{"pack": res}
		if err != nil {
			return CommandResult{Details: details}, err
		}
		msg := fmt.Sprintf("sticker pack %q removed: %d set(s) deleted", res.Name, res.Removed)
		if req.DryRun {
			msg = fmt.Sprintf("removing sticker pack %q deletes %d set(s): %s", res.Name, res.Removed, strings.Join(res.Sets, ", "))
		}
		return CommandResult{Message: msg, Details: details}, nil
	})
}
