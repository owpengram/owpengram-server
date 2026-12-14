package admin

import (
	"context"
	"errors"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/domain"
)

// ActionCryptoPaySettings changes the Stars packages sold for crypto and
// applies them in-process (a command with reason, dry run and an
// admin_commands audit row).
const ActionCryptoPaySettings = "cryptopay.set_settings"

// CryptoSettingsService is the settings side of crypto payments
// (*cryptopay.Service).
type CryptoSettingsService interface {
	CheckSettings(ctx context.Context, ch cryptopay.SettingsChange) (cryptopay.SettingsCheck, error)
	ApplySettings(ctx context.Context, ch cryptopay.SettingsChange, actor string) (cryptopay.SettingsCheck, error)
}

var _ CryptoSettingsService = (*cryptopay.Service)(nil)

var errCryptoSettingsUnavailable = errors.New("crypto payments are not available on this server")

func (s *Service) cryptoSettingsSvc() (CryptoSettingsService, error) {
	if s == nil || s.cryptoPay == nil {
		return nil, errCryptoSettingsUnavailable
	}
	if p, ok := s.cryptoPay.(CryptoSettingsService); ok {
		return p, nil
	}
	return nil, errCryptoSettingsUnavailable
}

// CryptoPaySettingsRequest changes the crypto payment settings (the Stars
// packages).
type CryptoPaySettingsRequest struct {
	CommandMeta
	cryptopay.SettingsChange
}

func settingsDetails(c cryptopay.SettingsCheck) map[string]any {
	changed := c.Changed
	if changed == nil {
		changed = []string{}
	}
	warnings := c.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	return map[string]any{"changed": changed, "warnings": warnings, "packages": len(c.Packages), "version": c.Override.Version}
}

// SetCryptoPaySettings validates (dry run) or saves and applies a settings
// change.
func (s *Service) SetCryptoPaySettings(ctx context.Context, req CryptoPaySettingsRequest) (CommandResult, error) {
	w, err := s.cryptoSettingsSvc()
	if err != nil {
		return CommandResult{}, err
	}
	return s.runCommand(ctx, req.CommandMeta, ActionCryptoPaySettings, 0, domain.Peer{}, req, func() (CommandResult, error) {
		if req.DryRun {
			check, err := w.CheckSettings(ctx, req.SettingsChange)
			if err != nil {
				return CommandResult{}, err
			}
			return CommandResult{Message: "settings validated -- confirm to save and apply them now (no restart)", Details: settingsDetails(check)}, nil
		}
		check, err := w.ApplySettings(ctx, req.SettingsChange, req.Actor)
		if err != nil {
			return CommandResult{}, err
		}
		return CommandResult{Message: "settings saved and applied", Details: settingsDetails(check)}, nil
	})
}
