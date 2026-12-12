package memory

import (
	"context"
	"sync"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// TranscribeTrialStore is the in-memory store.TranscribeTrialStore.
type TranscribeTrialStore struct {
	mu   sync.Mutex
	uses map[int64]map[int64]int // user -> document -> used_at
}

// NewTranscribeTrialStore creates an empty trial counter.
func NewTranscribeTrialStore() *TranscribeTrialStore {
	return &TranscribeTrialStore{uses: make(map[int64]map[int64]int)}
}

var _ store.TranscribeTrialStore = (*TranscribeTrialStore)(nil)

func (s *TranscribeTrialStore) TranscribeTrialState(_ context.Context, userID, documentID int64, now, limit int) (domain.TranscribeTrialState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateLocked(userID, documentID, now, limit), nil
}

func (s *TranscribeTrialStore) RecordTranscribeTrial(_ context.Context, userID, documentID int64, now, limit int) (domain.TranscribeTrialState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	since := now - domain.TranscribeTrialWindowSeconds
	docs := s.uses[userID]
	if docs == nil {
		docs = make(map[int64]int)
		s.uses[userID] = docs
	}
	for doc, usedAt := range docs {
		if usedAt <= since && doc != documentID {
			delete(docs, doc)
		}
	}
	if usedAt, ok := docs[documentID]; !ok || usedAt <= since {
		docs[documentID] = now
	}
	return s.stateLocked(userID, documentID, now, limit), nil
}

func (s *TranscribeTrialStore) stateLocked(userID, documentID int64, now, limit int) domain.TranscribeTrialState {
	since := now - domain.TranscribeTrialWindowSeconds
	dates := make([]int, 0)
	counted := false
	for doc, usedAt := range s.uses[userID] {
		if usedAt <= since {
			continue
		}
		if doc == documentID && documentID != 0 {
			counted = true
		}
		dates = append(dates, usedAt)
	}
	return domain.TranscribeTrialStateFromUses(dates, counted, limit)
}
