package memory

import (
	"context"
	"fmt"
	"sync"
)

// The in-memory inline feedback probabilities live beside the store rather
// than in BotProfile, like the postgres column they mirror.
var botInlineFeedback sync.Map // map[*BotStore]*botInlineFeedbackFlags

type botInlineFeedbackFlags struct {
	mu       sync.Mutex
	permille map[int64]int
}

func (s *BotStore) inlineFeedbackFlags() *botInlineFeedbackFlags {
	flags, _ := botInlineFeedback.LoadOrStore(s, &botInlineFeedbackFlags{permille: map[int64]int{}})
	return flags.(*botInlineFeedbackFlags)
}

// BotInlineFeedbackPermille returns the chosen_inline_result probability of a
// bot, in thousandths.
func (s *BotStore) BotInlineFeedbackPermille(_ context.Context, botUserID int64) (int, error) {
	flags := s.inlineFeedbackFlags()
	flags.mu.Lock()
	defer flags.mu.Unlock()
	return flags.permille[botUserID], nil
}

// SetBotInlineFeedbackPermille sets the chosen_inline_result probability of a
// bot, in thousandths (0..1000).
func (s *BotStore) SetBotInlineFeedbackPermille(_ context.Context, botUserID int64, permille int) error {
	if permille < 0 || permille > 1000 {
		return fmt.Errorf("set bot inline feedback: probability %d out of range", permille)
	}
	flags := s.inlineFeedbackFlags()
	flags.mu.Lock()
	defer flags.mu.Unlock()
	if permille > 0 {
		flags.permille[botUserID] = permille
	} else {
		delete(flags.permille, botUserID)
	}
	return nil
}
