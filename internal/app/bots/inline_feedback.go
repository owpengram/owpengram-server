package bots

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// wave2-updates: BotFather /setinlinefeedback. When enabled, a Bot API bot
// gets chosen_inline_result after a user sends one of its inline results.
// Telegram offers sampling rates; any rate above zero turns it on here.

type botInlineFeedbackStore interface {
	BotInlineFeedback(ctx context.Context, botUserID int64) (bool, error)
	SetBotInlineFeedback(ctx context.Context, botUserID int64, enabled bool) error
}

// InlineFeedback reports whether the bot asked for chosen_inline_result.
func (s *Service) InlineFeedback(ctx context.Context, botUserID int64) (bool, error) {
	if s == nil || botUserID == 0 {
		return false, nil
	}
	store, ok := s.bots.(botInlineFeedbackStore)
	if !ok {
		return false, nil
	}
	return store.BotInlineFeedback(ctx, botUserID)
}

// SetInlineFeedback turns chosen_inline_result on or off.
func (s *Service) SetInlineFeedback(ctx context.Context, botUserID int64, enabled bool) error {
	store, ok := s.bots.(botInlineFeedbackStore)
	if !ok || botUserID == 0 {
		return domain.ErrBotInfoInvalid
	}
	return store.SetBotInlineFeedback(ctx, botUserID, enabled)
}

func inlineFeedbackPrompt(username string, enabled bool) string {
	status := "DISABLED"
	if enabled {
		status = "ENABLED"
	}
	return fmt.Sprintf("If enabled, @%s will receive updates about the inline results users choose (chosen_inline_result).\nCurrent value is: %s.", username, status)
}

func (s *Service) applySetInlineFeedback(ctx context.Context, botID int64, text string) (botReply, error) {
	value := strings.ToLower(strings.TrimSpace(text))
	var enabled bool
	switch {
	case value == "enable" || value == "enabled" || value == "on" || value == "yes":
		enabled = true
	case value == "disable" || value == "disabled" || value == "off" || value == "no" || value == "0%":
		enabled = false
	case strings.HasSuffix(value, "%") && value != "0%":
		// Telegram's rates (1%, 10%, ... 100%): every rate turns it on.
		enabled = true
	default:
		return botReply{Text: "Please send 'enable' or 'disable', or /cancel."}, domain.ErrBotInfoInvalid
	}
	if err := s.SetInlineFeedback(ctx, botID, enabled); err != nil {
		s.log.Error("botfather: set inline feedback", zap.Int64("bot_user_id", botID), zap.Error(err))
		return botReply{}, err
	}
	state := "DISABLED"
	if enabled {
		state = "ENABLED"
	}
	return botReply{Text: fmt.Sprintf("Success! Inline feedback settings updated. New status is %s /help", state)}, nil
}
