package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store/postgres/sqlcgen"
)

// wave5-joinq: guard bots and join request queries.

// JoinRequestQueryStore keeps the guard bot of each chat and the join
// requests handed to guard bots.
type JoinRequestQueryStore struct {
	db sqlcgen.DBTX
}

func NewJoinRequestQueryStore(db sqlcgen.DBTX) *JoinRequestQueryStore {
	return &JoinRequestQueryStore{db: db}
}

func (s *JoinRequestQueryStore) ready() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("join request query store is not configured")
	}
	return nil
}

// ChannelGuardBot returns the chat's guard bot, 0 for none.
func (s *JoinRequestQueryStore) ChannelGuardBot(ctx context.Context, channelID int64) (int64, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	var botID int64
	err := s.db.QueryRow(ctx, `SELECT bot_user_id FROM channel_guard_bots WHERE channel_id = $1`, channelID).Scan(&botID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("get channel guard bot: %w", err)
	}
	return botID, nil
}

// SetChannelGuardBot sets (botUserID != 0) or removes the chat's guard bot.
func (s *JoinRequestQueryStore) SetChannelGuardBot(ctx context.Context, channelID, botUserID int64, now int) error {
	if err := s.ready(); err != nil {
		return err
	}
	if channelID <= 0 {
		return fmt.Errorf("set channel guard bot: invalid channel id %d", channelID)
	}
	if botUserID == 0 {
		if _, err := s.db.Exec(ctx, `DELETE FROM channel_guard_bots WHERE channel_id = $1`, channelID); err != nil {
			return fmt.Errorf("clear channel guard bot: %w", err)
		}
		return nil
	}
	if _, err := s.db.Exec(ctx, `
INSERT INTO channel_guard_bots (channel_id, bot_user_id, updated_at)
VALUES ($1, $2, $3)
ON CONFLICT (channel_id) DO UPDATE SET bot_user_id = EXCLUDED.bot_user_id, updated_at = EXCLUDED.updated_at`,
		channelID, botUserID, now); err != nil {
		return fmt.Errorf("set channel guard bot: %w", err)
	}
	return nil
}

// CreateJoinRequestQuery stores a new query.
func (s *JoinRequestQueryStore) CreateJoinRequestQuery(ctx context.Context, q domain.JoinRequestQuery) error {
	if err := s.ready(); err != nil {
		return err
	}
	if q.ID == 0 || q.ChannelID <= 0 || q.UserID <= 0 || q.BotUserID <= 0 || !q.State.Valid() {
		return fmt.Errorf("create join request query: invalid query")
	}
	if q.UpdatedAt == 0 {
		q.UpdatedAt = q.Date
	}
	if _, err := s.db.Exec(ctx, `
INSERT INTO chat_join_request_queries
  (id, channel_id, user_id, bot_user_id, invite_hash, state, web_app_url, date, answer_deadline, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		q.ID, q.ChannelID, q.UserID, q.BotUserID, q.InviteHash, string(q.State), q.WebAppURL, q.Date, q.AnswerDeadline, q.UpdatedAt); err != nil {
		return fmt.Errorf("create join request query: %w", err)
	}
	return nil
}

const joinRequestQueryColumns = `id, channel_id, user_id, bot_user_id, invite_hash, state, web_app_url, date, answer_deadline, updated_at`

func scanJoinRequestQuery(row pgx.Row) (domain.JoinRequestQuery, error) {
	var q domain.JoinRequestQuery
	var state string
	if err := row.Scan(&q.ID, &q.ChannelID, &q.UserID, &q.BotUserID, &q.InviteHash, &state, &q.WebAppURL, &q.Date, &q.AnswerDeadline, &q.UpdatedAt); err != nil {
		return domain.JoinRequestQuery{}, err
	}
	q.State = domain.JoinRequestQueryState(state)
	return q, nil
}

// JoinRequestQuery returns one query by id.
func (s *JoinRequestQueryStore) JoinRequestQuery(ctx context.Context, id int64) (domain.JoinRequestQuery, bool, error) {
	if err := s.ready(); err != nil {
		return domain.JoinRequestQuery{}, false, err
	}
	q, err := scanJoinRequestQuery(s.db.QueryRow(ctx, `SELECT `+joinRequestQueryColumns+` FROM chat_join_request_queries WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.JoinRequestQuery{}, false, nil
	}
	if err != nil {
		return domain.JoinRequestQuery{}, false, fmt.Errorf("get join request query: %w", err)
	}
	return q, true, nil
}

// LatestJoinRequestQuery returns the newest query of a user in a chat.
func (s *JoinRequestQueryStore) LatestJoinRequestQuery(ctx context.Context, channelID, userID int64) (domain.JoinRequestQuery, bool, error) {
	if err := s.ready(); err != nil {
		return domain.JoinRequestQuery{}, false, err
	}
	q, err := scanJoinRequestQuery(s.db.QueryRow(ctx, `
SELECT `+joinRequestQueryColumns+`
FROM chat_join_request_queries
WHERE channel_id = $1 AND user_id = $2
ORDER BY date DESC, id DESC
LIMIT 1`, channelID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.JoinRequestQuery{}, false, nil
	}
	if err != nil {
		return domain.JoinRequestQuery{}, false, fmt.Errorf("get latest join request query: %w", err)
	}
	return q, true, nil
}

func joinRequestQueryStateStrings(states []domain.JoinRequestQueryState) []string {
	out := make([]string, 0, len(states))
	for _, state := range states {
		out = append(out, string(state))
	}
	return out
}

// TransitionJoinRequestQuery moves a query to state `to` if it is in one of
// the states `from`. A non-empty webAppURL replaces the stored one. It
// reports false when the query is missing or in another state.
func (s *JoinRequestQueryStore) TransitionJoinRequestQuery(ctx context.Context, id int64, from []domain.JoinRequestQueryState, to domain.JoinRequestQueryState, webAppURL string, now int) (domain.JoinRequestQuery, bool, error) {
	if err := s.ready(); err != nil {
		return domain.JoinRequestQuery{}, false, err
	}
	if !to.Valid() || len(from) == 0 {
		return domain.JoinRequestQuery{}, false, fmt.Errorf("transition join request query: invalid states")
	}
	q, err := scanJoinRequestQuery(s.db.QueryRow(ctx, `
UPDATE chat_join_request_queries
SET state = $3,
    web_app_url = CASE WHEN $4::text = '' THEN web_app_url ELSE $4::text END,
    updated_at = $5
WHERE id = $1 AND state = ANY($2::text[])
RETURNING `+joinRequestQueryColumns, id, joinRequestQueryStateStrings(from), string(to), webAppURL, now))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.JoinRequestQuery{}, false, nil
	}
	if err != nil {
		return domain.JoinRequestQuery{}, false, fmt.Errorf("transition join request query: %w", err)
	}
	return q, true, nil
}

// ChannelJoinRequestQueries lists a chat's queries in the given states,
// oldest first.
func (s *JoinRequestQueryStore) ChannelJoinRequestQueries(ctx context.Context, channelID int64, states []domain.JoinRequestQueryState) ([]domain.JoinRequestQuery, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `
SELECT `+joinRequestQueryColumns+`
FROM chat_join_request_queries
WHERE channel_id = $1 AND state = ANY($2::text[])
ORDER BY date, id`, channelID, joinRequestQueryStateStrings(states))
	if err != nil {
		return nil, fmt.Errorf("list join request queries: %w", err)
	}
	defer rows.Close()
	var out []domain.JoinRequestQuery
	for rows.Next() {
		q, err := scanJoinRequestQuery(rows)
		if err != nil {
			return nil, fmt.Errorf("scan join request query: %w", err)
		}
		out = append(out, q)
	}
	return out, rows.Err()
}
