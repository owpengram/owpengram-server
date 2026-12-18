package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// BotInlineFeedback reports whether the bot asked for chosen_inline_result
// (BotFather /setinlinefeedback). An unknown bot has it off.
func (s *BotStore) BotInlineFeedback(ctx context.Context, botUserID int64) (bool, error) {
	var enabled bool
	err := s.db.QueryRow(ctx, `SELECT inline_feedback FROM bots WHERE bot_user_id = $1`, botUserID).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get bot inline feedback: %w", err)
	}
	return enabled, nil
}

// SetBotInlineFeedback turns chosen_inline_result on or off for a bot.
func (s *BotStore) SetBotInlineFeedback(ctx context.Context, botUserID int64, enabled bool) error {
	if _, err := s.db.Exec(ctx, `UPDATE bots SET inline_feedback = $2 WHERE bot_user_id = $1`, botUserID, enabled); err != nil {
		return fmt.Errorf("set bot inline feedback: %w", err)
	}
	return nil
}
