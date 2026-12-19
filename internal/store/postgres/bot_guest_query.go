package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store/postgres/sqlcgen"
)

// BotGuestQueryStore is the Postgres store.BotGuestQueryStore (wave5-guest).
type BotGuestQueryStore struct {
	db sqlcgen.DBTX
}

// NewBotGuestQueryStore returns a store on db.
func NewBotGuestQueryStore(db sqlcgen.DBTX) *BotGuestQueryStore {
	return &BotGuestQueryStore{db: db}
}

// botGuestQueryCleanupBatch bounds the expired rows one insert removes.
const botGuestQueryCleanupBatch = 100

func (s *BotGuestQueryStore) CreateBotGuestQuery(ctx context.Context, query domain.BotGuestQuery) error {
	if !query.Valid() || query.AnsweredAt != 0 {
		return domain.ErrBotGuestQueryInvalid
	}
	if _, err := s.db.Exec(ctx, `
DELETE FROM bot_guest_queries
WHERE query_id IN (SELECT query_id FROM bot_guest_queries WHERE expires_at <= $1 LIMIT $2)`,
		query.Date, botGuestQueryCleanupBatch); err != nil {
		return fmt.Errorf("drop expired bot guest queries: %w", err)
	}
	if _, err := s.db.Exec(ctx, `
INSERT INTO bot_guest_queries (query_id, bot_user_id, caller_user_id, peer_type, peer_id,
  message_id, reply_to_message_id, date, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		query.ID, query.BotUserID, query.CallerUserID, string(query.Peer.Type), query.Peer.ID,
		query.MessageID, query.ReplyToMessageID, query.Date, query.ExpiresAt); err != nil {
		return fmt.Errorf("create bot guest query: %w", err)
	}
	return nil
}

func (s *BotGuestQueryStore) ClaimBotGuestQuery(ctx context.Context, botUserID, queryID int64, now int) (domain.BotGuestQuery, bool, error) {
	var q domain.BotGuestQuery
	var peerType string
	err := s.db.QueryRow(ctx, `
UPDATE bot_guest_queries SET answered_at = $3
WHERE query_id = $1 AND bot_user_id = $2 AND answered_at = 0 AND expires_at > $3
RETURNING query_id, bot_user_id, caller_user_id, peer_type, peer_id, message_id,
  reply_to_message_id, date, expires_at, answered_at`, queryID, botUserID, now).Scan(
		&q.ID, &q.BotUserID, &q.CallerUserID, &peerType, &q.Peer.ID, &q.MessageID,
		&q.ReplyToMessageID, &q.Date, &q.ExpiresAt, &q.AnsweredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BotGuestQuery{}, false, nil
	}
	if err != nil {
		return domain.BotGuestQuery{}, false, fmt.Errorf("claim bot guest query: %w", err)
	}
	q.Peer.Type = domain.PeerType(peerType)
	return q, true, nil
}

func (s *BotGuestQueryStore) ReleaseBotGuestQuery(ctx context.Context, botUserID, queryID int64) error {
	if _, err := s.db.Exec(ctx, `UPDATE bot_guest_queries SET answered_at = 0 WHERE query_id = $1 AND bot_user_id = $2`,
		queryID, botUserID); err != nil {
		return fmt.Errorf("release bot guest query: %w", err)
	}
	return nil
}
