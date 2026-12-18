package postgres

import (
	"context"
	"fmt"
)

// SetBotAPIUserLanguageCode records the client language of a user, shown to
// bots as User.language_code. An empty code clears it.
func (s *BotAPIUpdateStore) SetBotAPIUserLanguageCode(ctx context.Context, userID int64, langCode string) error {
	if langCode == "" {
		if _, err := s.db.Exec(ctx, `DELETE FROM bot_api_user_language_codes WHERE user_id = $1`, userID); err != nil {
			return fmt.Errorf("clear bot api user language: %w", err)
		}
		return nil
	}
	if _, err := s.db.Exec(ctx, `
INSERT INTO bot_api_user_language_codes (user_id, lang_code, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (user_id) DO UPDATE SET lang_code = EXCLUDED.lang_code, updated_at = now()
WHERE bot_api_user_language_codes.lang_code <> EXCLUDED.lang_code`, userID, langCode); err != nil {
		return fmt.Errorf("set bot api user language: %w", err)
	}
	return nil
}

// BotAPIUserLanguageCodes returns the known language codes of users.
func (s *BotAPIUpdateStore) BotAPIUserLanguageCodes(ctx context.Context, userIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT user_id, lang_code FROM bot_api_user_language_codes WHERE user_id = ANY($1::bigint[])`, userIDs)
	if err != nil {
		return nil, fmt.Errorf("get bot api user languages: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var code string
		if err := rows.Scan(&id, &code); err != nil {
			return nil, fmt.Errorf("scan bot api user language: %w", err)
		}
		out[id] = code
	}
	return out, rows.Err()
}
