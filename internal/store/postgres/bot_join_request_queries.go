package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// wave5-joinq: whether a bot may be a chat's guard bot (Bot API
// supports_join_request_queries, user.bot_guard).

// SetBotJoinRequestQueries turns join request queries on or off for a bot
// and bumps its bot_info_version so clients refetch the user.
func (s *BotStore) SetBotJoinRequestQueries(ctx context.Context, botUserID int64, enabled bool) (int, error) {
	return s.withBotInfoBumpRawTx(ctx, botUserID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE bots SET join_request_queries = $2 WHERE bot_user_id = $1`, botUserID, enabled); err != nil {
			return fmt.Errorf("set bot join request queries: %w", err)
		}
		return nil
	})
}
