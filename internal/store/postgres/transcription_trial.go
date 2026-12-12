package postgres

import (
	"context"
	"fmt"

	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/postgres/sqlcgen"
)

// TranscribeTrialStore persists voice-to-text trial uses
// (transcription_trial_uses, migration 20261212200100).
type TranscribeTrialStore struct {
	db sqlcgen.DBTX
}

// NewTranscribeTrialStore creates a PostgreSQL-backed trial counter.
func NewTranscribeTrialStore(db sqlcgen.DBTX) *TranscribeTrialStore {
	return &TranscribeTrialStore{db: db}
}

var _ store.TranscribeTrialStore = (*TranscribeTrialStore)(nil)

func (s *TranscribeTrialStore) TranscribeTrialState(ctx context.Context, userID, documentID int64, now, limit int) (domain.TranscribeTrialState, error) {
	return s.state(ctx, userID, documentID, now, limit)
}

// RecordTranscribeTrial inserts the use, or refreshes a row whose previous
// use already left the window; a use still inside the window is kept, so a
// repeated request for the same message is not counted twice. Rows that left
// the window are removed on the way.
func (s *TranscribeTrialStore) RecordTranscribeTrial(ctx context.Context, userID, documentID int64, now, limit int) (domain.TranscribeTrialState, error) {
	since := now - domain.TranscribeTrialWindowSeconds
	if _, err := s.db.Exec(ctx, `
DELETE FROM transcription_trial_uses
WHERE user_id = $1 AND used_at <= $2 AND document_id <> $3`, userID, int32(since), documentID); err != nil {
		return domain.TranscribeTrialState{}, fmt.Errorf("prune transcribe trial: %w", err)
	}
	if _, err := s.db.Exec(ctx, `
INSERT INTO transcription_trial_uses (user_id, document_id, used_at)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, document_id) DO UPDATE
SET used_at = EXCLUDED.used_at
WHERE transcription_trial_uses.used_at <= $4`, userID, documentID, int32(now), int32(since)); err != nil {
		return domain.TranscribeTrialState{}, fmt.Errorf("record transcribe trial: %w", err)
	}
	return s.state(ctx, userID, documentID, now, limit)
}

func (s *TranscribeTrialStore) state(ctx context.Context, userID, documentID int64, now, limit int) (domain.TranscribeTrialState, error) {
	rows, err := s.db.Query(ctx, `
SELECT document_id, used_at
FROM transcription_trial_uses
WHERE user_id = $1 AND used_at > $2
ORDER BY used_at`, userID, int32(now-domain.TranscribeTrialWindowSeconds))
	if err != nil {
		return domain.TranscribeTrialState{}, fmt.Errorf("load transcribe trial: %w", err)
	}
	defer rows.Close()
	dates := make([]int, 0, limit)
	counted := false
	for rows.Next() {
		var docID int64
		var usedAt int32
		if err := rows.Scan(&docID, &usedAt); err != nil {
			return domain.TranscribeTrialState{}, fmt.Errorf("scan transcribe trial: %w", err)
		}
		if docID == documentID && documentID != 0 {
			counted = true
		}
		dates = append(dates, int(usedAt))
	}
	if err := rows.Err(); err != nil {
		return domain.TranscribeTrialState{}, fmt.Errorf("load transcribe trial: %w", err)
	}
	return domain.TranscribeTrialStateFromUses(dates, counted, limit), nil
}
