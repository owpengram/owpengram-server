package memory

import (
	"context"
	"sync"
)

// The in-memory inline feedback flags live beside the store rather than in
// BotProfile, like the postgres column they mirror.
var botInlineFeedback sync.Map // map[*BotStore]*botInlineFeedbackFlags

type botInlineFeedbackFlags struct {
	mu      sync.Mutex
	enabled map[int64]bool
}

func (s *BotStore) inlineFeedbackFlags() *botInlineFeedbackFlags {
	flags, _ := botInlineFeedback.LoadOrStore(s, &botInlineFeedbackFlags{enabled: map[int64]bool{}})
	return flags.(*botInlineFeedbackFlags)
}

// BotInlineFeedback reports whether the bot asked for chosen_inline_result.
func (s *BotStore) BotInlineFeedback(_ context.Context, botUserID int64) (bool, error) {
	flags := s.inlineFeedbackFlags()
	flags.mu.Lock()
	defer flags.mu.Unlock()
	return flags.enabled[botUserID], nil
}

// SetBotInlineFeedback turns chosen_inline_result on or off for a bot.
func (s *BotStore) SetBotInlineFeedback(_ context.Context, botUserID int64, enabled bool) error {
	flags := s.inlineFeedbackFlags()
	flags.mu.Lock()
	defer flags.mu.Unlock()
	if enabled {
		flags.enabled[botUserID] = true
	} else {
		delete(flags.enabled, botUserID)
	}
	return nil
}
