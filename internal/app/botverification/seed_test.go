package botverification

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

// Without the bundled icon in the media store (no seed files on this box) the
// default-verifier seed must not take startup down: it reports
// ErrDefaultVerifierIconMissing, writes nothing, and a later start that finds
// the icon grants @marksbot as usual.
func TestSeedDefaultVerifierMissingIconIsRetriedLater(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)

	granted, err := h.svc.SeedDefaultVerifier(ctx)
	if !errors.Is(err, ErrDefaultVerifierIconMissing) {
		t.Fatalf("SeedDefaultVerifier err = %v, want ErrDefaultVerifierIconMissing", err)
	}
	if granted {
		t.Fatal("granted without an icon")
	}
	if _, err := h.svc.VerifierSettings(ctx, domain.VerifierBotUserID); !errors.Is(err, domain.ErrVerifierNotFound) {
		t.Fatalf("verifier settings after failed seed: err = %v, want ErrVerifierNotFound", err)
	}
	icons, err := h.svc.Icons(ctx, false, 0)
	if err != nil {
		t.Fatalf("icons: %v", err)
	}
	if len(icons) != 0 {
		t.Fatalf("icon catalogue after failed seed = %+v, want empty", icons)
	}

	// The seed media shows up; the next start grants.
	h.docs.documents[domain.VerifierBotDefaultIconDocumentID] = customEmojiDocument(domain.VerifierBotDefaultIconDocumentID)
	granted, err = h.svc.SeedDefaultVerifier(ctx)
	if err != nil || !granted {
		t.Fatalf("second SeedDefaultVerifier = %v, %v; want granted", granted, err)
	}
	settings, err := h.svc.VerifierSettings(ctx, domain.VerifierBotUserID)
	if err != nil {
		t.Fatalf("verifier settings: %v", err)
	}
	if settings.IconDocumentID != domain.VerifierBotDefaultIconDocumentID {
		t.Fatalf("icon = %d, want %d", settings.IconDocumentID, domain.VerifierBotDefaultIconDocumentID)
	}
}
