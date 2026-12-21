package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/domain"
)

// Payments (app/cryptopay methods.go): the provider list of the admin
// panel and the per-provider on/off switch. Each provider's own settings
// keep their own commands (cryptopay_provider.go for NOWPayments); the
// general pricing is cryptopay_settings.go.

// ActionPaymentsProviderEnabled switches one payment provider on or off.
const ActionPaymentsProviderEnabled = "payments.set_provider_enabled"

// PaymentsService is the payments side of the receiver (*cryptopay.Service).
type PaymentsService interface {
	PaymentsOverview(ctx context.Context) (cryptopay.PaymentsOverview, error)
	SetProviderEnabled(ctx context.Context, id string, on bool, expectedVersion int64, actor string, dryRun bool) (cryptopay.ProviderCheck, error)
}

var _ PaymentsService = (*cryptopay.Service)(nil)

func (s *Service) paymentsSvc() (PaymentsService, error) {
	if s == nil || s.cryptoPay == nil {
		return nil, errCryptoProviderUnavailable
	}
	if p, ok := s.cryptoPay.(PaymentsService); ok {
		return p, nil
	}
	return nil, errCryptoProviderUnavailable
}

// PaymentsOverview is the panel's Payments section (no credentials in it).
func (s *Service) PaymentsOverview(ctx context.Context) (cryptopay.PaymentsOverview, error) {
	p, err := s.paymentsSvc()
	if err != nil {
		return cryptopay.PaymentsOverview{}, err
	}
	return p.PaymentsOverview(ctx)
}

// PaymentsProviderEnabledRequest switches provider Provider on or off.
type PaymentsProviderEnabledRequest struct {
	CommandMeta
	Provider        string `json:"provider"`
	Enabled         bool   `json:"enabled"`
	ExpectedVersion int64  `json:"expected_version"`
}

// SetPaymentsProviderEnabled validates (dry run) or applies the switch. Off
// stops new payments through the provider only: payments already started
// there still complete, and its settings stay.
func (s *Service) SetPaymentsProviderEnabled(ctx context.Context, req PaymentsProviderEnabledRequest) (CommandResult, error) {
	p, err := s.paymentsSvc()
	if err != nil {
		return CommandResult{}, err
	}
	id := strings.ToLower(strings.TrimSpace(req.Provider))
	if id == "" {
		return CommandResult{}, errors.New("provider is required")
	}
	req.Provider = id
	name := cryptopay.ProviderName(id)
	return s.runCommand(ctx, req.CommandMeta, ActionPaymentsProviderEnabled, 0, domain.Peer{}, req, func() (CommandResult, error) {
		check, err := p.SetProviderEnabled(ctx, id, req.Enabled, req.ExpectedVersion, req.Actor, req.DryRun)
		if err != nil {
			return CommandResult{}, err
		}
		details := providerDetails(check)
		details["provider"] = id
		details["enabled"] = req.Enabled
		verb := "off"
		if req.Enabled {
			verb = "on"
		}
		if req.DryRun {
			msg := fmt.Sprintf("confirm to switch %s %s", name, verb)
			if !req.Enabled {
				msg += " (new payments stop; payments already started there still complete; its settings are kept)"
			}
			return CommandResult{Message: msg, Details: details}, nil
		}
		return CommandResult{Message: fmt.Sprintf("%s switched %s", name, verb), Details: details}, nil
	})
}
