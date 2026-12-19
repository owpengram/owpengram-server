package memory

import (
	"context"
	"sync"

	"telesrv/internal/domain"
)

// BotGuestQueryStore is the in-memory store.BotGuestQueryStore (wave5-guest).
type BotGuestQueryStore struct {
	mu      sync.Mutex
	queries map[int64]domain.BotGuestQuery
}

// NewBotGuestQueryStore returns an empty store.
func NewBotGuestQueryStore() *BotGuestQueryStore {
	return &BotGuestQueryStore{queries: make(map[int64]domain.BotGuestQuery)}
}

func (s *BotGuestQueryStore) CreateBotGuestQuery(_ context.Context, query domain.BotGuestQuery) error {
	if !query.Valid() || query.AnsweredAt != 0 {
		return domain.ErrBotGuestQueryInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, q := range s.queries {
		if q.ExpiresAt <= query.Date {
			delete(s.queries, id)
		}
	}
	if _, exists := s.queries[query.ID]; exists {
		return domain.ErrBotGuestQueryInvalid
	}
	s.queries[query.ID] = query
	return nil
}

func (s *BotGuestQueryStore) ClaimBotGuestQuery(_ context.Context, botUserID, queryID int64, now int) (domain.BotGuestQuery, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, ok := s.queries[queryID]
	if !ok || q.BotUserID != botUserID || !q.Open(now) {
		return domain.BotGuestQuery{}, false, nil
	}
	q.AnsweredAt = now
	s.queries[queryID] = q
	return q, true, nil
}

func (s *BotGuestQueryStore) ReleaseBotGuestQuery(_ context.Context, botUserID, queryID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if q, ok := s.queries[queryID]; ok && q.BotUserID == botUserID {
		q.AnsweredAt = 0
		s.queries[queryID] = q
	}
	return nil
}
