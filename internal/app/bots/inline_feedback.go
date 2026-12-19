package bots

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// BotFather /setinlinefeedback. As in Telegram the setting is a probability:
// the share of chosen inline results the bot is told about through
// chosen_inline_result (core.telegram.org/bots/inline recommends 1/10, 1/100
// or 1/1000 for popular bots). It is stored in thousandths: 0 is disabled,
// 1000 is every result.

type botInlineFeedbackStore interface {
	BotInlineFeedbackPermille(ctx context.Context, botUserID int64) (int, error)
	SetBotInlineFeedbackPermille(ctx context.Context, botUserID int64, permille int) error
}

// InlineFeedbackMaxPermille is "every result".
const InlineFeedbackMaxPermille = 1000

// inlineFeedbackChoices are the BotFather keyboard values, in thousandths.
var inlineFeedbackChoices = []int{0, 1, 10, 100, 200, 300, 400, 500, 600, 700, 800, 900, 1000}

// InlineFeedbackPermille returns the chosen_inline_result probability of a
// bot, in thousandths.
func (s *Service) InlineFeedbackPermille(ctx context.Context, botUserID int64) (int, error) {
	if s == nil || botUserID == 0 {
		return 0, nil
	}
	store, ok := s.bots.(botInlineFeedbackStore)
	if !ok {
		return 0, nil
	}
	return store.BotInlineFeedbackPermille(ctx, botUserID)
}

// SetInlineFeedbackPermille sets the chosen_inline_result probability.
func (s *Service) SetInlineFeedbackPermille(ctx context.Context, botUserID int64, permille int) error {
	store, ok := s.bots.(botInlineFeedbackStore)
	if !ok || botUserID == 0 || permille < 0 || permille > InlineFeedbackMaxPermille {
		return domain.ErrBotInfoInvalid
	}
	return store.SetBotInlineFeedbackPermille(ctx, botUserID, permille)
}

// InlineFeedback reports whether the bot gets any chosen_inline_result.
func (s *Service) InlineFeedback(ctx context.Context, botUserID int64) (bool, error) {
	permille, err := s.InlineFeedbackPermille(ctx, botUserID)
	return permille > 0, err
}

// SetInlineFeedback turns chosen_inline_result on (every result) or off.
func (s *Service) SetInlineFeedback(ctx context.Context, botUserID int64, enabled bool) error {
	permille := 0
	if enabled {
		permille = InlineFeedbackMaxPermille
	}
	return s.SetInlineFeedbackPermille(ctx, botUserID, permille)
}

// formatInlineFeedback shows a probability the way the keyboard offers it.
func formatInlineFeedback(permille int) string {
	if permille <= 0 {
		return "Disabled"
	}
	if permille%10 == 0 {
		return strconv.Itoa(permille/10) + "%"
	}
	return strconv.FormatFloat(float64(permille)/10, 'f', -1, 64) + "%"
}

// parseInlineFeedback reads a keyboard value ("Disabled", "10%", "0.1%") or
// the older enable/disable words.
func parseInlineFeedback(text string) (int, bool) {
	value := strings.ToLower(strings.TrimSpace(text))
	switch value {
	case "disable", "disabled", "off", "no":
		return 0, true
	case "enable", "enabled", "on", "yes":
		return InlineFeedbackMaxPermille, true
	}
	number, ok := strings.CutSuffix(value, "%")
	if !ok {
		return 0, false
	}
	percent, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
	if err != nil || percent < 0 || percent > 100 {
		return 0, false
	}
	permille := percent * 10
	if permille != float64(int(permille)) {
		return 0, false
	}
	return int(permille), true
}

func inlineFeedbackKeyboard() *domain.MessageReplyMarkup {
	rows := make([][]domain.MarkupButton, 0, 4)
	row := []domain.MarkupButton{}
	for _, choice := range inlineFeedbackChoices {
		row = append(row, domain.MarkupButton{Type: domain.MarkupButtonText, Text: formatInlineFeedback(choice)})
		if len(row) == 4 {
			rows = append(rows, row)
			row = []domain.MarkupButton{}
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupKeyboard, Keyboard: rows, Resize: true, SingleUse: true}
}

func inlineFeedbackPrompt(username string, permille int) string {
	return fmt.Sprintf("Choose how often @%s should receive updates about the inline results users choose (chosen_inline_result). For popular bots a low probability such as 1%% is recommended.\nCurrent value is: %s.", username, formatInlineFeedback(permille))
}

func (s *Service) applySetInlineFeedback(ctx context.Context, botID int64, text string) (botReply, error) {
	permille, ok := parseInlineFeedback(text)
	if !ok {
		return botReply{Text: "Please choose one of the values on the keyboard, or /cancel.", ReplyMarkup: inlineFeedbackKeyboard()}, domain.ErrBotInfoInvalid
	}
	if err := s.SetInlineFeedbackPermille(ctx, botID, permille); err != nil {
		s.log.Error("botfather: set inline feedback", zap.Int64("bot_user_id", botID), zap.Error(err))
		return botReply{}, err
	}
	return botReply{Text: fmt.Sprintf("Success! Inline feedback settings updated. New value is %s. /help", formatInlineFeedback(permille))}, nil
}
