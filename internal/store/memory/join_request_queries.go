package memory

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"telesrv/internal/domain"
)

// wave5-joinq: guard bots and join request queries, in memory.

// JoinRequestQueryStore keeps the guard bot of each chat and the join
// requests handed to guard bots.
type JoinRequestQueryStore struct {
	mu      sync.Mutex
	guards  map[int64]int64
	queries map[int64]domain.JoinRequestQuery
}

func NewJoinRequestQueryStore() *JoinRequestQueryStore {
	return &JoinRequestQueryStore{guards: map[int64]int64{}, queries: map[int64]domain.JoinRequestQuery{}}
}

// ChannelGuardBot returns the chat's guard bot, 0 for none.
func (s *JoinRequestQueryStore) ChannelGuardBot(_ context.Context, channelID int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.guards[channelID], nil
}

// SetChannelGuardBot sets (botUserID != 0) or removes the chat's guard bot.
func (s *JoinRequestQueryStore) SetChannelGuardBot(_ context.Context, channelID, botUserID int64, _ int) error {
	if channelID <= 0 {
		return fmt.Errorf("set channel guard bot: invalid channel id %d", channelID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if botUserID == 0 {
		delete(s.guards, channelID)
	} else {
		s.guards[channelID] = botUserID
	}
	return nil
}

// CreateJoinRequestQuery stores a new query.
func (s *JoinRequestQueryStore) CreateJoinRequestQuery(_ context.Context, q domain.JoinRequestQuery) error {
	if q.ID == 0 || q.ChannelID <= 0 || q.UserID <= 0 || q.BotUserID <= 0 || !q.State.Valid() {
		return fmt.Errorf("create join request query: invalid query")
	}
	if q.UpdatedAt == 0 {
		q.UpdatedAt = q.Date
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.queries[q.ID]; exists {
		return fmt.Errorf("create join request query: duplicate id %d", q.ID)
	}
	s.queries[q.ID] = q
	return nil
}

// JoinRequestQuery returns one query by id.
func (s *JoinRequestQueryStore) JoinRequestQuery(_ context.Context, id int64) (domain.JoinRequestQuery, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, ok := s.queries[id]
	return q, ok, nil
}

// LatestJoinRequestQuery returns the newest query of a user in a chat.
func (s *JoinRequestQueryStore) LatestJoinRequestQuery(_ context.Context, channelID, userID int64) (domain.JoinRequestQuery, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var latest domain.JoinRequestQuery
	found := false
	for _, q := range s.queries {
		if q.ChannelID != channelID || q.UserID != userID {
			continue
		}
		if !found || q.Date > latest.Date || (q.Date == latest.Date && q.ID > latest.ID) {
			latest, found = q, true
		}
	}
	return latest, found, nil
}

func joinRequestQueryStateIn(state domain.JoinRequestQueryState, states []domain.JoinRequestQueryState) bool {
	for _, s := range states {
		if s == state {
			return true
		}
	}
	return false
}

// TransitionJoinRequestQuery moves a query to state `to` if it is in one of
// the states `from`. A non-empty webAppURL replaces the stored one.
func (s *JoinRequestQueryStore) TransitionJoinRequestQuery(_ context.Context, id int64, from []domain.JoinRequestQueryState, to domain.JoinRequestQueryState, webAppURL string, now int) (domain.JoinRequestQuery, bool, error) {
	if !to.Valid() || len(from) == 0 {
		return domain.JoinRequestQuery{}, false, fmt.Errorf("transition join request query: invalid states")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q, ok := s.queries[id]
	if !ok || !joinRequestQueryStateIn(q.State, from) {
		return domain.JoinRequestQuery{}, false, nil
	}
	q.State = to
	if webAppURL != "" {
		q.WebAppURL = webAppURL
	}
	q.UpdatedAt = now
	s.queries[id] = q
	return q, true, nil
}

// ChannelJoinRequestQueries lists a chat's queries in the given states,
// oldest first.
func (s *JoinRequestQueryStore) ChannelJoinRequestQueries(_ context.Context, channelID int64, states []domain.JoinRequestQueryState) ([]domain.JoinRequestQuery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.JoinRequestQuery
	for _, q := range s.queries {
		if q.ChannelID == channelID && joinRequestQueryStateIn(q.State, states) {
			out = append(out, q)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
