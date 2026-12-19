package account

import (
	"context"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// wave4-business: the Bot API business connections, passed through to the
// business store when it keeps them (store.BusinessConnectionStore).

func (s *Service) businessConnections() (store.BusinessConnectionStore, bool) {
	if s == nil || s.business == nil {
		return nil, false
	}
	conns, ok := s.business.(store.BusinessConnectionStore)
	return conns, ok
}

// BusinessConnectionsAvailable reports whether the store keeps connections.
func (s *Service) BusinessConnectionsAvailable() bool {
	_, ok := s.businessConnections()
	return ok
}

func (s *Service) UpsertBusinessBotConnection(ctx context.Context, conn domain.BusinessBotConnection) (domain.BusinessBotConnection, error) {
	conns, ok := s.businessConnections()
	if !ok {
		return domain.BusinessBotConnection{}, domain.ErrBotBusinessMissing
	}
	return conns.UpsertBusinessBotConnection(ctx, conn)
}

func (s *Service) DisableBusinessBotConnections(ctx context.Context, ownerUserID, exceptBotUserID int64, date int) ([]domain.BusinessBotConnection, error) {
	conns, ok := s.businessConnections()
	if !ok {
		return nil, nil
	}
	return conns.DisableBusinessBotConnections(ctx, ownerUserID, exceptBotUserID, date)
}

func (s *Service) GetBusinessBotConnection(ctx context.Context, connectionID string) (domain.BusinessBotConnection, bool, error) {
	conns, ok := s.businessConnections()
	if !ok {
		return domain.BusinessBotConnection{}, false, nil
	}
	return conns.GetBusinessBotConnection(ctx, connectionID)
}

func (s *Service) GetBusinessBotConnectionByPair(ctx context.Context, ownerUserID, botUserID int64) (domain.BusinessBotConnection, bool, error) {
	conns, ok := s.businessConnections()
	if !ok {
		return domain.BusinessBotConnection{}, false, nil
	}
	return conns.GetBusinessBotConnectionByPair(ctx, ownerUserID, botUserID)
}

func (s *Service) RecordBusinessBotMessages(ctx context.Context, messages []domain.BusinessBotMessage) error {
	conns, ok := s.businessConnections()
	if !ok || len(messages) == 0 {
		return nil
	}
	return conns.RecordBusinessBotMessages(ctx, messages)
}

func (s *Service) ListBusinessBotMessages(ctx context.Context, ownerUserID int64, ids []int) ([]domain.BusinessBotMessage, error) {
	conns, ok := s.businessConnections()
	if !ok || len(ids) == 0 {
		return nil, nil
	}
	return conns.ListBusinessBotMessages(ctx, ownerUserID, ids)
}

func (s *Service) DeleteBusinessBotMessages(ctx context.Context, ownerUserID int64, ids []int) error {
	conns, ok := s.businessConnections()
	if !ok || len(ids) == 0 {
		return nil
	}
	return conns.DeleteBusinessBotMessages(ctx, ownerUserID, ids)
}

func (s *Service) RecordBusinessBotStory(ctx context.Context, story domain.BusinessBotStory) error {
	conns, ok := s.businessConnections()
	if !ok {
		return nil
	}
	return conns.RecordBusinessBotStory(ctx, story)
}

func (s *Service) GetBusinessBotStory(ctx context.Context, ownerUserID int64, storyID int) (domain.BusinessBotStory, bool, error) {
	conns, ok := s.businessConnections()
	if !ok {
		return domain.BusinessBotStory{}, false, nil
	}
	return conns.GetBusinessBotStory(ctx, ownerUserID, storyID)
}

func (s *Service) DeleteBusinessBotStory(ctx context.Context, ownerUserID int64, storyID int) error {
	conns, ok := s.businessConnections()
	if !ok {
		return nil
	}
	return conns.DeleteBusinessBotStory(ctx, ownerUserID, storyID)
}
