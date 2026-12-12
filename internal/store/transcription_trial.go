package store

import (
	"context"

	"telesrv/internal/domain"
)

// TranscribeTrialStore counts the voice-to-text trial uses of non-premium
// accounts: one row per (account, document) inside the rolling window
// (domain.TranscribeTrialWindowSeconds).
type TranscribeTrialStore interface {
	// TranscribeTrialState reports the trial without spending it.
	TranscribeTrialState(ctx context.Context, userID, documentID int64, now, limit int) (domain.TranscribeTrialState, error)
	// RecordTranscribeTrial spends one use for documentID (no-op when that
	// document is already counted in the window) and returns the state after.
	RecordTranscribeTrial(ctx context.Context, userID, documentID int64, now, limit int) (domain.TranscribeTrialState, error)
}
