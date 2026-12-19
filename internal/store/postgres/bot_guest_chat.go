package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// SetBotGuestChat turns guest mode (user.bot_guestchat) on or off and bumps
// bot_info_version so clients refetch the bot. wave5-guest
func (s *BotStore) SetBotGuestChat(ctx context.Context, botUserID int64, enabled bool) (int, error) {
	return s.withBotInfoBumpRawTx(ctx, botUserID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE bots SET guest_chat = $2, updated_at = now() WHERE bot_user_id = $1`, botUserID, enabled); err != nil {
			return fmt.Errorf("set bot guest chat: %w", err)
		}
		return nil
	})
}
