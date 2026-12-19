package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// wave4-business: the Bot API side of connected business bots on the
// postgres PasswordStore, and the Stars transfer from a business account to
// its bot on the wave-3 money base.

const businessConnectionColumns = `connection_id, owner_user_id, bot_user_id, COALESCE(rights::text, '{}'), enabled, date, updated_at`

func scanBusinessBotConnection(row pgx.Row) (domain.BusinessBotConnection, error) {
	var conn domain.BusinessBotConnection
	var rights string
	if err := row.Scan(&conn.ID, &conn.OwnerUserID, &conn.BotUserID, &rights, &conn.Enabled, &conn.Date, &conn.UpdatedAt); err != nil {
		return domain.BusinessBotConnection{}, err
	}
	if rights != "" && rights != "{}" {
		if err := json.Unmarshal([]byte(rights), &conn.Rights); err != nil {
			return domain.BusinessBotConnection{}, fmt.Errorf("decode business connection rights: %w", err)
		}
	}
	return conn, nil
}

func (s *PasswordStore) UpsertBusinessBotConnection(ctx context.Context, conn domain.BusinessBotConnection) (domain.BusinessBotConnection, error) {
	if conn.OwnerUserID <= 0 || conn.BotUserID <= 0 || conn.OwnerUserID == conn.BotUserID || conn.UpdatedAt <= 0 {
		return domain.BusinessBotConnection{}, domain.ErrBotBusinessMissing
	}
	rights, err := json.Marshal(conn.Rights)
	if err != nil {
		return domain.BusinessBotConnection{}, fmt.Errorf("encode business connection rights: %w", err)
	}
	if conn.Date <= 0 {
		conn.Date = conn.UpdatedAt
	}
	out, err := scanBusinessBotConnection(s.db.QueryRow(ctx, `
INSERT INTO business_bot_connections (connection_id, owner_user_id, bot_user_id, rights, enabled, date, updated_at)
VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7)
ON CONFLICT (owner_user_id, bot_user_id) DO UPDATE SET
  rights = EXCLUDED.rights, enabled = EXCLUDED.enabled, updated_at = EXCLUDED.updated_at
RETURNING `+businessConnectionColumns,
		domain.NewBusinessConnectionID(), conn.OwnerUserID, conn.BotUserID, string(rights), conn.Enabled, conn.Date, conn.UpdatedAt))
	if err != nil {
		return domain.BusinessBotConnection{}, fmt.Errorf("upsert business connection: %w", err)
	}
	return out, nil
}

func (s *PasswordStore) DisableBusinessBotConnections(ctx context.Context, ownerUserID, exceptBotUserID int64, date int) ([]domain.BusinessBotConnection, error) {
	rows, err := s.db.Query(ctx, `
UPDATE business_bot_connections SET enabled = false, updated_at = $3
WHERE owner_user_id = $1 AND bot_user_id <> $2 AND enabled
RETURNING `+businessConnectionColumns, ownerUserID, exceptBotUserID, date)
	if err != nil {
		return nil, fmt.Errorf("disable business connections: %w", err)
	}
	defer rows.Close()
	var out []domain.BusinessBotConnection
	for rows.Next() {
		conn, err := scanBusinessBotConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, conn)
	}
	return out, rows.Err()
}

func (s *PasswordStore) GetBusinessBotConnection(ctx context.Context, connectionID string) (domain.BusinessBotConnection, bool, error) {
	if connectionID == "" || len(connectionID) > 64 {
		return domain.BusinessBotConnection{}, false, nil
	}
	conn, err := scanBusinessBotConnection(s.db.QueryRow(ctx,
		`SELECT `+businessConnectionColumns+` FROM business_bot_connections WHERE connection_id = $1`, connectionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BusinessBotConnection{}, false, nil
	}
	if err != nil {
		return domain.BusinessBotConnection{}, false, fmt.Errorf("get business connection: %w", err)
	}
	return conn, true, nil
}

func (s *PasswordStore) GetBusinessBotConnectionByPair(ctx context.Context, ownerUserID, botUserID int64) (domain.BusinessBotConnection, bool, error) {
	conn, err := scanBusinessBotConnection(s.db.QueryRow(ctx,
		`SELECT `+businessConnectionColumns+` FROM business_bot_connections WHERE owner_user_id = $1 AND bot_user_id = $2`,
		ownerUserID, botUserID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BusinessBotConnection{}, false, nil
	}
	if err != nil {
		return domain.BusinessBotConnection{}, false, fmt.Errorf("get business connection by pair: %w", err)
	}
	return conn, true, nil
}

func (s *PasswordStore) RecordBusinessBotMessages(ctx context.Context, messages []domain.BusinessBotMessage) error {
	for _, msg := range messages {
		if msg.OwnerUserID <= 0 || msg.MessageID <= 0 || msg.PeerUserID <= 0 || msg.BotUserID <= 0 || msg.ConnectionID == "" || msg.Date <= 0 {
			continue
		}
		if _, err := s.db.Exec(ctx, `
INSERT INTO business_bot_messages (owner_user_id, message_id, peer_user_id, bot_user_id, connection_id, outgoing, sent_by_bot, date)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (owner_user_id, message_id) DO UPDATE SET
  bot_user_id = EXCLUDED.bot_user_id, connection_id = EXCLUDED.connection_id,
  sent_by_bot = business_bot_messages.sent_by_bot OR EXCLUDED.sent_by_bot`,
			msg.OwnerUserID, msg.MessageID, msg.PeerUserID, msg.BotUserID, msg.ConnectionID, msg.Outgoing, msg.SentByBot && msg.Outgoing, msg.Date); err != nil {
			return fmt.Errorf("record business message: %w", err)
		}
	}
	return nil
}

func (s *PasswordStore) ListBusinessBotMessages(ctx context.Context, ownerUserID int64, ids []int) ([]domain.BusinessBotMessage, error) {
	if ownerUserID <= 0 || len(ids) == 0 {
		return nil, nil
	}
	ids32 := make([]int32, 0, len(ids))
	for _, id := range ids {
		if id > 0 {
			ids32 = append(ids32, int32(id))
		}
	}
	rows, err := s.db.Query(ctx, `
SELECT owner_user_id, message_id, peer_user_id, bot_user_id, connection_id, outgoing, sent_by_bot, date
FROM business_bot_messages WHERE owner_user_id = $1 AND message_id = ANY($2::int[])
ORDER BY message_id`, ownerUserID, ids32)
	if err != nil {
		return nil, fmt.Errorf("list business messages: %w", err)
	}
	defer rows.Close()
	var out []domain.BusinessBotMessage
	for rows.Next() {
		var msg domain.BusinessBotMessage
		if err := rows.Scan(&msg.OwnerUserID, &msg.MessageID, &msg.PeerUserID, &msg.BotUserID, &msg.ConnectionID,
			&msg.Outgoing, &msg.SentByBot, &msg.Date); err != nil {
			return nil, err
		}
		out = append(out, msg)
	}
	return out, rows.Err()
}

func (s *PasswordStore) DeleteBusinessBotMessages(ctx context.Context, ownerUserID int64, ids []int) error {
	if ownerUserID <= 0 || len(ids) == 0 {
		return nil
	}
	ids32 := make([]int32, 0, len(ids))
	for _, id := range ids {
		ids32 = append(ids32, int32(id))
	}
	if _, err := s.db.Exec(ctx, `DELETE FROM business_bot_messages WHERE owner_user_id = $1 AND message_id = ANY($2::int[])`,
		ownerUserID, ids32); err != nil {
		return fmt.Errorf("delete business messages: %w", err)
	}
	return nil
}

func (s *PasswordStore) RecordBusinessBotStory(ctx context.Context, story domain.BusinessBotStory) error {
	if _, err := s.db.Exec(ctx, `
INSERT INTO business_bot_stories (owner_user_id, story_id, bot_user_id, connection_id, date)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (owner_user_id, story_id) DO UPDATE SET bot_user_id = EXCLUDED.bot_user_id, connection_id = EXCLUDED.connection_id`,
		story.OwnerUserID, story.StoryID, story.BotUserID, story.ConnectionID, story.Date); err != nil {
		return fmt.Errorf("record business story: %w", err)
	}
	return nil
}

func (s *PasswordStore) GetBusinessBotStory(ctx context.Context, ownerUserID int64, storyID int) (domain.BusinessBotStory, bool, error) {
	var story domain.BusinessBotStory
	err := s.db.QueryRow(ctx, `
SELECT owner_user_id, story_id, bot_user_id, connection_id, date FROM business_bot_stories
WHERE owner_user_id = $1 AND story_id = $2`, ownerUserID, storyID).Scan(
		&story.OwnerUserID, &story.StoryID, &story.BotUserID, &story.ConnectionID, &story.Date)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BusinessBotStory{}, false, nil
	}
	if err != nil {
		return domain.BusinessBotStory{}, false, fmt.Errorf("get business story: %w", err)
	}
	return story, true, nil
}

func (s *PasswordStore) DeleteBusinessBotStory(ctx context.Context, ownerUserID int64, storyID int) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM business_bot_stories WHERE owner_user_id = $1 AND story_id = $2`, ownerUserID, storyID); err != nil {
		return fmt.Errorf("delete business story: %w", err)
	}
	return nil
}

// TransferBusinessStars moves Stars from a business account's personal
// balance to its connected bot's wallet (transferBusinessAccountStars). It
// is one transaction on the wave-3 money base:
//
//   - debitUserStarsKeyedTx locks the owner's balance row, applies the
//     purchased-only rule (TELESRV_STARS_PAID_ONLY_BOT_PAYMENTS) and writes
//     the keyed stars_transactions row;
//   - applyBotStarsWalletTx credits the bot wallet with the same key as its
//     bot_stars_payments receipt; the credit is held as pending for
//     TELESRV_STARS_EARNINGS_HOLD_DAYS like other bot earnings.
//
// A replay with the same key moves nothing and answers the stored balances.
// Two transfers racing on one balance serialize on the row lock, so the
// second sees the first's debit and cannot overdraw.
func (s *StarGiftLifecycleStore) TransferBusinessStars(ctx context.Context, req domain.BusinessStarsTransfer) (domain.BusinessStarsTransferResult, error) {
	out, err := s.transferBusinessStars(ctx, req)
	if err != nil && isUniqueViolation(err) {
		// A concurrent replay of the same key won the insert: answer it.
		return s.transferBusinessStars(ctx, req)
	}
	return out, err
}

func (s *StarGiftLifecycleStore) transferBusinessStars(ctx context.Context, req domain.BusinessStarsTransfer) (domain.BusinessStarsTransferResult, error) {
	if !req.Valid() {
		return domain.BusinessStarsTransferResult{}, domain.ErrStarsInvalidAmount
	}
	key := "business-transfer:" + req.Key
	var out domain.BusinessStarsTransferResult
	err := withTx(ctx, s.db, "transfer business stars", func(tx pgx.Tx) error {
		// Lock the owner's balance first, so a concurrent call with the same
		// key waits here and then finds the receipt instead of failing on
		// the balance the first call already spent.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM stars_balances WHERE user_id=$1 FOR UPDATE`, req.OwnerUserID); err != nil {
			return err
		}
		if botBalance, found, err := botStarsReceipt(ctx, tx, key); err != nil {
			return err
		} else if found {
			out = domain.BusinessStarsTransferResult{BotBalance: botBalance, Duplicate: true}
			return tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance FROM stars_balances WHERE user_id=$1), 0)`,
				req.OwnerUserID).Scan(&out.OwnerBalance)
		}
		ownerBalance, err := debitUserStarsKeyedTx(ctx, tx, req.OwnerUserID, req.Amount, domain.StarsReasonBusinessTransfer,
			domain.Peer{Type: domain.PeerTypeUser, ID: req.BotUserID}, req.Date, "", key)
		if err != nil {
			return err
		}
		botBalance, err := s.applyBotStarsWalletTx(ctx, tx, domain.BotStarsCredit{
			BotUserID: req.BotUserID, PayerUserID: req.OwnerUserID, Amount: req.Amount,
			Reason: domain.StarsReasonBusinessTransfer, InvoiceKey: key, Date: req.Date,
		})
		if err != nil {
			return err
		}
		out = domain.BusinessStarsTransferResult{OwnerBalance: ownerBalance, BotBalance: botBalance}
		return nil
	})
	return out, err
}
