package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

var _ store.BotProfileLocalizedStore = (*BotStore)(nil)

// SetBotLocalizedInfo implements store.BotProfileLocalizedStore.
func (s *BotStore) SetBotLocalizedInfo(ctx context.Context, botUserID int64, langCode string, upd domain.BotInfoUpdate) (int, error) {
	if langCode == "" {
		return 0, domain.ErrBotInfoInvalid
	}
	var version int
	err := withTx(ctx, s.db, "set bot localized info", func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bots WHERE bot_user_id = $1)`, botUserID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return domain.ErrBotNotFound
		}
		current, found, err := scanBotLocalizedInfo(tx.QueryRow(ctx, `
SELECT lang_code, name, about, description FROM bot_localized_info
WHERE bot_user_id = $1 AND lang_code = $2 FOR UPDATE`, botUserID, langCode))
		if err != nil {
			return err
		}
		current.LangCode = langCode
		next := current.Apply(upd)
		if next.IsZero() {
			if _, err := tx.Exec(ctx, `DELETE FROM bot_localized_info WHERE bot_user_id = $1 AND lang_code = $2`, botUserID, langCode); err != nil {
				return err
			}
		} else {
			if !found {
				var count int
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM bot_localized_info WHERE bot_user_id = $1`, botUserID).Scan(&count); err != nil {
					return err
				}
				if count >= domain.MaxBotLocalizedLanguages {
					return domain.ErrBotLocalizedLimit
				}
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO bot_localized_info (bot_user_id, lang_code, name, about, description, updated_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (bot_user_id, lang_code) DO UPDATE SET
    name = EXCLUDED.name, about = EXCLUDED.about, description = EXCLUDED.description, updated_at = now()`,
				botUserID, langCode, nullableText(next.HasName, next.Name), nullableText(next.HasAbout, next.About),
				nullableText(next.HasDescription, next.Description)); err != nil {
				return err
			}
		}
		ver, err := s.q.WithTx(tx).BumpBotInfoVersion(ctx, botUserID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrBotNotFound
			}
			return err
		}
		version = int(ver)
		return nil
	})
	if err != nil {
		if errors.Is(err, domain.ErrBotNotFound) || errors.Is(err, domain.ErrBotLocalizedLimit) {
			return 0, err
		}
		return 0, fmt.Errorf("set bot localized info: %w", err)
	}
	return version, nil
}

// GetBotLocalizedInfo implements store.BotProfileLocalizedStore.
func (s *BotStore) GetBotLocalizedInfo(ctx context.Context, botUserID int64, langCode string) (domain.BotLocalizedInfo, bool, error) {
	if langCode == "" {
		return domain.BotLocalizedInfo{}, false, nil
	}
	info, found, err := scanBotLocalizedInfo(s.db.QueryRow(ctx, `
SELECT lang_code, name, about, description FROM bot_localized_info
WHERE bot_user_id = $1 AND lang_code = $2`, botUserID, langCode))
	if err != nil {
		return domain.BotLocalizedInfo{}, false, fmt.Errorf("get bot localized info: %w", err)
	}
	return info, found, nil
}

func scanBotLocalizedInfo(row pgx.Row) (domain.BotLocalizedInfo, bool, error) {
	var info domain.BotLocalizedInfo
	var name, about, description *string
	if err := row.Scan(&info.LangCode, &name, &about, &description); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.BotLocalizedInfo{}, false, nil
		}
		return domain.BotLocalizedInfo{}, false, err
	}
	if name != nil {
		info.Name, info.HasName = *name, *name != ""
	}
	if about != nil {
		info.About, info.HasAbout = *about, *about != ""
	}
	if description != nil {
		info.Description, info.HasDescription = *description, *description != ""
	}
	return info, true, nil
}

func nullableText(set bool, value string) *string {
	if !set || value == "" {
		return nil
	}
	return &value
}

// SetBotDefaultAdminRights implements store.BotProfileLocalizedStore.
func (s *BotStore) SetBotDefaultAdminRights(ctx context.Context, botUserID int64, forChannels bool, rights domain.ChannelAdminRights) (int, error) {
	payload, err := json.Marshal(rights)
	if err != nil {
		return 0, fmt.Errorf("set bot default admin rights: encode: %w", err)
	}
	var version int
	err = withTx(ctx, s.db, "set bot default admin rights", func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bots WHERE bot_user_id = $1)`, botUserID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return domain.ErrBotNotFound
		}
		if rights == (domain.ChannelAdminRights{}) {
			_, err = tx.Exec(ctx, `DELETE FROM bot_default_admin_rights WHERE bot_user_id = $1 AND for_channels = $2`, botUserID, forChannels)
		} else {
			_, err = tx.Exec(ctx, `
INSERT INTO bot_default_admin_rights (bot_user_id, for_channels, rights, updated_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (bot_user_id, for_channels) DO UPDATE SET rights = EXCLUDED.rights, updated_at = now()`,
				botUserID, forChannels, payload)
		}
		if err != nil {
			return err
		}
		ver, err := s.q.WithTx(tx).BumpBotInfoVersion(ctx, botUserID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrBotNotFound
			}
			return err
		}
		version = int(ver)
		return nil
	})
	if err != nil {
		if errors.Is(err, domain.ErrBotNotFound) {
			return 0, err
		}
		return 0, fmt.Errorf("set bot default admin rights: %w", err)
	}
	return version, nil
}

// GetBotDefaultAdminRights implements store.BotProfileLocalizedStore.
func (s *BotStore) GetBotDefaultAdminRights(ctx context.Context, botUserID int64, forChannels bool) (domain.ChannelAdminRights, bool, error) {
	var payload []byte
	err := s.db.QueryRow(ctx, `SELECT rights FROM bot_default_admin_rights WHERE bot_user_id = $1 AND for_channels = $2`,
		botUserID, forChannels).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ChannelAdminRights{}, false, nil
	}
	if err != nil {
		return domain.ChannelAdminRights{}, false, fmt.Errorf("get bot default admin rights: %w", err)
	}
	var rights domain.ChannelAdminRights
	if err := json.Unmarshal(payload, &rights); err != nil {
		return domain.ChannelAdminRights{}, false, fmt.Errorf("get bot default admin rights: decode: %w", err)
	}
	return rights, true, nil
}
