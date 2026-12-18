package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"telesrv/internal/domain"
)

// SetBotScopedCommands implements store.BotScopedStore.
func (s *BotStore) SetBotScopedCommands(ctx context.Context, botUserID int64, bucket domain.BotCommandBucket, commands []domain.BotCommand) (int, error) {
	payload, err := json.Marshal(commands)
	if err != nil {
		return 0, fmt.Errorf("set bot scoped commands: encode: %w", err)
	}
	beginner, ok := s.db.(txBeginner)
	if !ok {
		return 0, fmt.Errorf("set bot scoped commands: db does not support transactions")
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("set bot scoped commands: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if len(commands) == 0 {
		_, err = tx.Exec(ctx, `DELETE FROM bot_scoped_commands WHERE bot_user_id = $1 AND scope = $2 AND lang_code = $3`,
			botUserID, bucket.Scope, bucket.LangCode)
	} else {
		_, err = tx.Exec(ctx, `
INSERT INTO bot_scoped_commands (bot_user_id, scope, lang_code, commands, updated_at)
VALUES ($1, $2, $3, $4, now())
ON CONFLICT (bot_user_id, scope, lang_code) DO UPDATE SET commands = EXCLUDED.commands, updated_at = now()`,
			botUserID, bucket.Scope, bucket.LangCode, payload)
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgerrcode.ForeignKeyViolation {
			return 0, domain.ErrBotNotFound
		}
		return 0, fmt.Errorf("set bot scoped commands: %w", err)
	}
	ver, err := s.q.WithTx(tx).BumpBotInfoVersion(ctx, botUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrBotNotFound
		}
		return 0, fmt.Errorf("set bot scoped commands: bump version: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("set bot scoped commands: commit: %w", err)
	}
	return int(ver), nil
}

// GetBotScopedCommands implements store.BotScopedStore.
func (s *BotStore) GetBotScopedCommands(ctx context.Context, botUserID int64, buckets []domain.BotCommandBucket) (map[domain.BotCommandBucket][]domain.BotCommand, error) {
	out := make(map[domain.BotCommandBucket][]domain.BotCommand)
	if len(buckets) == 0 {
		return out, nil
	}
	scopes := make([]string, 0, len(buckets))
	langs := make([]string, 0, len(buckets))
	for _, bucket := range buckets {
		scopes = append(scopes, bucket.Scope)
		langs = append(langs, bucket.LangCode)
	}
	rows, err := s.db.Query(ctx, `
SELECT c.scope, c.lang_code, c.commands
FROM bot_scoped_commands c
JOIN unnest($2::text[], $3::text[]) AS b(scope, lang_code) ON b.scope = c.scope AND b.lang_code = c.lang_code
WHERE c.bot_user_id = $1`, botUserID, scopes, langs)
	if err != nil {
		return nil, fmt.Errorf("get bot scoped commands: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var bucket domain.BotCommandBucket
		var payload []byte
		if err := rows.Scan(&bucket.Scope, &bucket.LangCode, &payload); err != nil {
			return nil, fmt.Errorf("get bot scoped commands: scan: %w", err)
		}
		var commands []domain.BotCommand
		if err := json.Unmarshal(payload, &commands); err != nil {
			return nil, fmt.Errorf("get bot scoped commands: decode: %w", err)
		}
		if len(commands) > 0 {
			out[bucket] = commands
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get bot scoped commands: %w", err)
	}
	return out, nil
}

// SetBotUserMenuButton implements store.BotScopedStore.
func (s *BotStore) SetBotUserMenuButton(ctx context.Context, botUserID, userID int64, button domain.BotMenuButton) error {
	if button.Type == domain.BotMenuButtonDefault {
		if _, err := s.db.Exec(ctx, `DELETE FROM bot_user_menu_buttons WHERE bot_user_id = $1 AND user_id = $2`, botUserID, userID); err != nil {
			return fmt.Errorf("delete bot user menu button: %w", err)
		}
		return nil
	}
	tag, err := s.db.Exec(ctx, `
INSERT INTO bot_user_menu_buttons (bot_user_id, user_id, menu_button_type, menu_button_text, menu_button_url, updated_at)
SELECT $1, $2, $3, $4, $5, now() WHERE EXISTS (SELECT 1 FROM bots WHERE bot_user_id = $1)
ON CONFLICT (bot_user_id, user_id) DO UPDATE SET
    menu_button_type = EXCLUDED.menu_button_type,
    menu_button_text = EXCLUDED.menu_button_text,
    menu_button_url = EXCLUDED.menu_button_url,
    updated_at = now()`, botUserID, userID, int16(button.Type), button.Text, button.URL)
	if err != nil {
		return fmt.Errorf("set bot user menu button: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrBotNotFound
	}
	return nil
}

// GetBotUserMenuButton implements store.BotScopedStore.
func (s *BotStore) GetBotUserMenuButton(ctx context.Context, botUserID, userID int64) (domain.BotMenuButton, bool, error) {
	var kind int16
	var button domain.BotMenuButton
	err := s.db.QueryRow(ctx, `
SELECT menu_button_type, menu_button_text, menu_button_url
FROM bot_user_menu_buttons WHERE bot_user_id = $1 AND user_id = $2`, botUserID, userID).Scan(&kind, &button.Text, &button.URL)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BotMenuButton{}, false, nil
	}
	if err != nil {
		return domain.BotMenuButton{}, false, fmt.Errorf("get bot user menu button: %w", err)
	}
	button.Type = domain.BotMenuButtonType(kind)
	return button, true, nil
}
