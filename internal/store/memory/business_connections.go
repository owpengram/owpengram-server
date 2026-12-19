package memory

import (
	"context"
	"sort"
	"sync"

	"telesrv/internal/domain"
)

// wave4-business: memory BusinessConnectionStore on PasswordStore. The state
// lives beside the store (keyed by the store pointer) so the shared struct
// stays untouched.

type businessConnState struct {
	mu          sync.Mutex
	connections map[string]domain.BusinessBotConnection
	messages    map[businessMessageKey]domain.BusinessBotMessage
	stories     map[businessMessageKey]domain.BusinessBotStory
}

type businessMessageKey struct {
	owner int64
	id    int
}

var businessConnStates sync.Map // *PasswordStore -> *businessConnState

func (s *PasswordStore) businessConns() *businessConnState {
	if v, ok := businessConnStates.Load(s); ok {
		return v.(*businessConnState)
	}
	v, _ := businessConnStates.LoadOrStore(s, &businessConnState{
		connections: map[string]domain.BusinessBotConnection{},
		messages:    map[businessMessageKey]domain.BusinessBotMessage{},
		stories:     map[businessMessageKey]domain.BusinessBotStory{},
	})
	return v.(*businessConnState)
}

func (s *PasswordStore) UpsertBusinessBotConnection(_ context.Context, conn domain.BusinessBotConnection) (domain.BusinessBotConnection, error) {
	if conn.OwnerUserID <= 0 || conn.BotUserID <= 0 || conn.OwnerUserID == conn.BotUserID || conn.UpdatedAt <= 0 {
		return domain.BusinessBotConnection{}, domain.ErrBotBusinessMissing
	}
	st := s.businessConns()
	st.mu.Lock()
	defer st.mu.Unlock()
	for id, existing := range st.connections {
		if existing.OwnerUserID == conn.OwnerUserID && existing.BotUserID == conn.BotUserID {
			existing.Rights, existing.Enabled, existing.UpdatedAt = conn.Rights, conn.Enabled, conn.UpdatedAt
			st.connections[id] = existing
			return existing, nil
		}
	}
	conn.ID = domain.NewBusinessConnectionID()
	if conn.Date <= 0 {
		conn.Date = conn.UpdatedAt
	}
	st.connections[conn.ID] = conn
	return conn, nil
}

func (s *PasswordStore) DisableBusinessBotConnections(_ context.Context, ownerUserID, exceptBotUserID int64, date int) ([]domain.BusinessBotConnection, error) {
	st := s.businessConns()
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []domain.BusinessBotConnection
	for id, conn := range st.connections {
		if conn.OwnerUserID != ownerUserID || conn.BotUserID == exceptBotUserID || !conn.Enabled {
			continue
		}
		conn.Enabled, conn.UpdatedAt = false, date
		st.connections[id] = conn
		out = append(out, conn)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *PasswordStore) GetBusinessBotConnection(_ context.Context, connectionID string) (domain.BusinessBotConnection, bool, error) {
	st := s.businessConns()
	st.mu.Lock()
	defer st.mu.Unlock()
	conn, ok := st.connections[connectionID]
	return conn, ok, nil
}

func (s *PasswordStore) GetBusinessBotConnectionByPair(_ context.Context, ownerUserID, botUserID int64) (domain.BusinessBotConnection, bool, error) {
	st := s.businessConns()
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, conn := range st.connections {
		if conn.OwnerUserID == ownerUserID && conn.BotUserID == botUserID {
			return conn, true, nil
		}
	}
	return domain.BusinessBotConnection{}, false, nil
}

func (s *PasswordStore) RecordBusinessBotMessages(_ context.Context, messages []domain.BusinessBotMessage) error {
	st := s.businessConns()
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, msg := range messages {
		if msg.OwnerUserID <= 0 || msg.MessageID <= 0 {
			continue
		}
		key := businessMessageKey{msg.OwnerUserID, msg.MessageID}
		if prev, ok := st.messages[key]; ok && prev.SentByBot {
			msg.SentByBot = true
		}
		st.messages[key] = msg
	}
	return nil
}

func (s *PasswordStore) ListBusinessBotMessages(_ context.Context, ownerUserID int64, ids []int) ([]domain.BusinessBotMessage, error) {
	st := s.businessConns()
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]domain.BusinessBotMessage, 0, len(ids))
	for _, id := range ids {
		if msg, ok := st.messages[businessMessageKey{ownerUserID, id}]; ok {
			out = append(out, msg)
		}
	}
	return out, nil
}

func (s *PasswordStore) DeleteBusinessBotMessages(_ context.Context, ownerUserID int64, ids []int) error {
	st := s.businessConns()
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, id := range ids {
		delete(st.messages, businessMessageKey{ownerUserID, id})
	}
	return nil
}

func (s *PasswordStore) RecordBusinessBotStory(_ context.Context, story domain.BusinessBotStory) error {
	st := s.businessConns()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.stories[businessMessageKey{story.OwnerUserID, story.StoryID}] = story
	return nil
}

func (s *PasswordStore) GetBusinessBotStory(_ context.Context, ownerUserID int64, storyID int) (domain.BusinessBotStory, bool, error) {
	st := s.businessConns()
	st.mu.Lock()
	defer st.mu.Unlock()
	story, ok := st.stories[businessMessageKey{ownerUserID, storyID}]
	return story, ok, nil
}

func (s *PasswordStore) DeleteBusinessBotStory(_ context.Context, ownerUserID int64, storyID int) error {
	st := s.businessConns()
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.stories, businessMessageKey{ownerUserID, storyID})
	return nil
}
