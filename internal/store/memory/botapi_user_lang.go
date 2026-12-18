package memory

import "context"

// SetBotAPIUserLanguageCode records the client language of a user, shown to
// bots as User.language_code. An empty code clears it.
func (s *BotAPIUpdateStore) SetBotAPIUserLanguageCode(_ context.Context, userID int64, langCode string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if langCode == "" {
		delete(s.langCodes, userID)
		return nil
	}
	if s.langCodes == nil {
		s.langCodes = make(map[int64]string)
	}
	s.langCodes[userID] = langCode
	return nil
}

// BotAPIUserLanguageCodes returns the known language codes of users.
func (s *BotAPIUpdateStore) BotAPIUserLanguageCodes(_ context.Context, userIDs []int64) (map[int64]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[int64]string, len(userIDs))
	for _, id := range userIDs {
		if code := s.langCodes[id]; code != "" {
			out[id] = code
		}
	}
	return out, nil
}
