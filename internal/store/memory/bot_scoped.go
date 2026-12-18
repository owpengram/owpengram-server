package memory

import (
	"context"

	"telesrv/internal/domain"
)

func (s *BotStore) SetBotScopedCommands(_ context.Context, botUserID int64, bucket domain.BotCommandBucket, commands []domain.BotCommand) (int, error) {
	s.mu.Lock()
	if _, ok := s.byID[botUserID]; !ok {
		s.mu.Unlock()
		return 0, domain.ErrBotNotFound
	}
	if s.scopedCommands == nil {
		s.scopedCommands = make(map[int64]map[domain.BotCommandBucket][]domain.BotCommand)
	}
	byBucket := s.scopedCommands[botUserID]
	if len(commands) == 0 {
		delete(byBucket, bucket)
	} else {
		if byBucket == nil {
			byBucket = make(map[domain.BotCommandBucket][]domain.BotCommand)
			s.scopedCommands[botUserID] = byBucket
		}
		byBucket[bucket] = append([]domain.BotCommand(nil), commands...)
	}
	s.mu.Unlock()
	ver, ok := s.users.bumpBotInfoVersion(botUserID)
	if !ok {
		return 0, domain.ErrBotNotFound
	}
	return ver, nil
}

func (s *BotStore) GetBotScopedCommands(_ context.Context, botUserID int64, buckets []domain.BotCommandBucket) (map[domain.BotCommandBucket][]domain.BotCommand, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[domain.BotCommandBucket][]domain.BotCommand)
	byBucket := s.scopedCommands[botUserID]
	for _, bucket := range buckets {
		if commands, ok := byBucket[bucket]; ok {
			out[bucket] = append([]domain.BotCommand(nil), commands...)
		}
	}
	return out, nil
}

func (s *BotStore) SetBotUserMenuButton(_ context.Context, botUserID, userID int64, button domain.BotMenuButton) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[botUserID]; !ok {
		return domain.ErrBotNotFound
	}
	key := [2]int64{botUserID, userID}
	if button.Type == domain.BotMenuButtonDefault {
		delete(s.userMenuButtons, key)
		return nil
	}
	if s.userMenuButtons == nil {
		s.userMenuButtons = make(map[[2]int64]domain.BotMenuButton)
	}
	s.userMenuButtons[key] = button
	return nil
}

func (s *BotStore) GetBotUserMenuButton(_ context.Context, botUserID, userID int64) (domain.BotMenuButton, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	button, ok := s.userMenuButtons[[2]int64{botUserID, userID}]
	return button, ok, nil
}
