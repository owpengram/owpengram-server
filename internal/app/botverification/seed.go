package botverification

import (
	"context"
	"errors"
	"fmt"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
)

// ErrDefaultVerifierIconMissing is SeedDefaultVerifier's error when the
// bundled custom emoji it uses as the icon isn't in the media store.
var ErrDefaultVerifierIconMissing = errors.New("seed default verifier icon: bundled custom emoji is missing; @marksbot is not granted verifier status until it is seeded")

// SeedDefaultVerifier idempotently grants @marksbot (domain.VerifierBotUserID)
// verifier status on first boot, using a custom-emoji icon the ordinary
// sticker-seed import already writes (domain.VerifierBotDefaultIconDocumentID)
// -- so the reference third-party verifier has something to demonstrate right
// away instead of an empty icon catalogue and a bot that can only explain
// itself.
//
// Runs at most once: if a bot_verifier_settings row for @marksbot already
// exists -- granted by this seed on a previous boot, or hand-configured by an
// operator who pointed it at a different icon/company -- it is left
// completely untouched. This must never overwrite an operator's own decision
// about their own verifier.
// Returns true if it actually granted verifier status.
func (s *Service) SeedDefaultVerifier(ctx context.Context) (bool, error) {
	if s == nil || !s.enabled {
		return false, nil
	}
	if _, err := s.VerifierSettings(ctx, domain.VerifierBotUserID); err == nil {
		return false, nil
	} else if !errors.Is(err, domain.ErrVerifierNotFound) {
		return false, err
	}
	icon, err := s.UpsertIcon(ctx, domain.VerificationIcon{
		DocumentID: domain.VerifierBotDefaultIconDocumentID,
		Name:       "Default (bundled)",
		Active:     true,
	})
	if errors.Is(err, domain.ErrVerificationIconInvalid) {
		// The bundled emoji isn't in the media store (no seed files, or the
		// seed import failed). Nothing is written, so the next start tries
		// again; until then @marksbot answers "not activated" and an operator
		// can still grant it with an icon of their own.
		return false, fmt.Errorf("%w (document %d)", ErrDefaultVerifierIconMissing, domain.VerifierBotDefaultIconDocumentID)
	}
	if err != nil {
		return false, fmt.Errorf("seed default verifier icon: %w", err)
	}
	if _, err := s.GrantVerifier(ctx, domain.BotVerifierSettings{
		BotID:                      domain.VerifierBotUserID,
		IconDocumentID:             icon.DocumentID,
		CompanyName:                branding.ProductName(),
		DefaultDescription:         "Bundled reference verifier -- auto-granted on first boot.",
		CanModifyCustomDescription: false,
		Enabled:                    true,
		GrantedBy:                  "startup-seed",
		GrantReason:                "Reference verifier auto-granted on first boot so third-party verification has something to demonstrate out of the box.",
	}); err != nil {
		return false, fmt.Errorf("seed default verifier grant: %w", err)
	}
	return true, nil
}
