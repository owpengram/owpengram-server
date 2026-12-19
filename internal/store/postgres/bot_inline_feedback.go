package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// BotInlineFeedbackPermille returns the probability, in thousandths, that the
// bot is told about a chosen inline result (BotFather /setinlinefeedback). An
// unknown bot has it off.
func (s *BotStore) BotInlineFeedbackPermille(ctx context.Context, botUserID int64) (int, error) {
	var permille int16
	err := s.db.QueryRow(ctx, `SELECT inline_feedback_permille FROM bots WHERE bot_user_id = $1`, botUserID).Scan(&permille)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("get bot inline feedback: %w", err)
	}
	return int(permille), nil
}

// SetBotInlineFeedbackPermille sets the chosen_inline_result probability of a
// bot, in thousandths (0..1000).
func (s *BotStore) SetBotInlineFeedbackPermille(ctx context.Context, botUserID int64, permille int) error {
	if permille < 0 || permille > 1000 {
		return fmt.Errorf("set bot inline feedback: probability %d out of range", permille)
	}
	if _, err := s.db.Exec(ctx, `UPDATE bots SET inline_feedback_permille = $2 WHERE bot_user_id = $1`, botUserID, int16(permille)); err != nil {
		return fmt.Errorf("set bot inline feedback: %w", err)
	}
	return nil
}
