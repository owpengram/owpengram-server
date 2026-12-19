package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// wave5-managed: managed bot columns of bots (migration 20261224140000).

// setBotManagerTx records the manager bot of a bot created through
// bots.createBot, inside CreateBotAccount's transaction.
func setBotManagerTx(ctx context.Context, tx pgx.Tx, botUserID, managerBotID int64) error {
	if managerBotID == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE bots SET manager_bot_id = $2 WHERE bot_user_id = $1`, botUserID, managerBotID); err != nil {
		return fmt.Errorf("create bot account: set manager: %w", err)
	}
	return nil
}

// enrichManagedBotProfile reads the managed bot columns into profile.Managed.
func (s *BotStore) enrichManagedBotProfile(ctx context.Context, profile domain.BotProfile) (domain.BotProfile, error) {
	var (
		m       domain.ManagedBotSettings
		manager *int64
		users   []int64
	)
	err := s.db.QueryRow(ctx, `
SELECT can_manage_bots, manager_bot_id, access_restricted, access_user_ids
FROM bots WHERE bot_user_id = $1`, profile.BotUserID).Scan(&m.CanManageBots, &manager, &m.AccessRestricted, &users)
	if errors.Is(err, pgx.ErrNoRows) {
		return profile, nil
	}
	if err != nil {
		return profile, fmt.Errorf("enrich bot profile: managed: %w", err)
	}
	if manager != nil {
		m.ManagerBotID = *manager
	}
	if len(users) > 0 {
		m.AccessUserIDs = users
	}
	profile.Managed = m
	return profile, nil
}

// SetBotCanManageBots sets user.bot_can_manage_bots of a bot. Like the other
// profile writes it bumps bot_info_version, which also drops the bot profile
// cache of every instance.
func (s *BotStore) SetBotCanManageBots(ctx context.Context, botUserID int64, allowed bool) error {
	_, err := s.withBotInfoBumpRawTx(ctx, botUserID, func(tx pgx.Tx) error {
		return execBotRow(ctx, tx, "set bot can manage bots",
			`UPDATE bots SET can_manage_bots = $2, updated_at = now() WHERE bot_user_id = $1`, botUserID, allowed)
	})
	return err
}

// SetManagedBotAccess replaces the access settings of a bot.
func (s *BotStore) SetManagedBotAccess(ctx context.Context, botUserID int64, restricted bool, userIDs []int64) error {
	if userIDs == nil {
		userIDs = []int64{}
	}
	_, err := s.withBotInfoBumpRawTx(ctx, botUserID, func(tx pgx.Tx) error {
		return execBotRow(ctx, tx, "set managed bot access", `
UPDATE bots SET access_restricted = $2, access_user_ids = $3::bigint[], updated_at = now()
WHERE bot_user_id = $1`, botUserID, restricted, userIDs)
	})
	return err
}

// execBotRow runs one UPDATE of a bots row inside withBumpTx.
func execBotRow(ctx context.Context, tx pgx.Tx, what, sql string, args ...any) error {
	tag, err := tx.Exec(ctx, sql, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrBotNotFound
	}
	return nil
}
