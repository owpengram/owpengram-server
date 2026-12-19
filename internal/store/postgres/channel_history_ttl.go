package postgres

import (
	"context"
	"fmt"

	"telesrv/internal/domain"
)

// SetChannelHistoryTTL changes the auto-delete timer of a channel or
// supergroup and, as Telegram does, posts a messageActionSetMessagesTTL
// service message (wave3-small). An unchanged period posts nothing.
func (s *ChannelStore) SetChannelHistoryTTL(ctx context.Context, userID, channelID int64, period int, date int) (domain.SetChannelHistoryTTLResult, error) {
	if userID == 0 || channelID == 0 || period < 0 {
		return domain.SetChannelHistoryTTLResult{}, domain.ErrChannelInvalid
	}
	if date == 0 {
		date = nowUnix()
	}
	beginner, ok := s.db.(txBeginner)
	if !ok {
		return domain.SetChannelHistoryTTLResult{}, fmt.Errorf("set channel history ttl: db does not support transactions")
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return domain.SetChannelHistoryTTLResult{}, fmt.Errorf("begin set channel history ttl: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()
	channel, member, err := s.getChannelForMember(ctx, tx, userID, channelID)
	if err != nil {
		return domain.SetChannelHistoryTTLResult{}, err
	}
	if !canChangeChannelInfo(member) {
		return domain.SetChannelHistoryTTLResult{}, domain.ErrChannelAdminRequired
	}
	out := domain.SetChannelHistoryTTLResult{Channel: channel}
	if channel.TTLPeriod != period {
		if _, err := tx.Exec(ctx, `
UPDATE channels
SET ttl_period = $2,
    updated_at = now()
WHERE id = $1`, channelID, period); err != nil {
			return domain.SetChannelHistoryTTLResult{}, fmt.Errorf("set channel history ttl: %w", err)
		}
		channel.TTLPeriod = period
		msg, event, err := s.insertServiceMessage(ctx, tx, channel, userID, date, domain.ChannelMessageAction{
			Type:      domain.ChannelActionSetMessagesTTL,
			TTLPeriod: period,
		})
		if err != nil {
			return domain.SetChannelHistoryTTLResult{}, err
		}
		channel.TopMessageID = msg.ID
		channel.Pts = event.Pts
		if err := upsertChannelDialogTx(ctx, tx, userID, channel, msg, msg.ID, 0); err != nil {
			return domain.SetChannelHistoryTTLResult{}, err
		}
		out = domain.SetChannelHistoryTTLResult{Channel: channel, Changed: true, Message: msg, Event: event}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.SetChannelHistoryTTLResult{}, fmt.Errorf("commit set channel history ttl: %w", err)
	}
	committed = true
	out.Recipients, _ = s.ListActiveChannelMemberIDs(ctx, userID, channelID, 0)
	return out, nil
}

func (s *ChannelStore) ClaimExpiredChannelMessages(ctx context.Context, now, limit int) ([]domain.DeleteChannelMessagesRequest, error) {
	if now <= 0 || limit <= 0 {
		return nil, nil
	}
	if limit > domain.MaxDeleteHistoryBatch {
		limit = domain.MaxDeleteHistoryBatch
	}
	rows, err := s.db.Query(ctx, `
SELECT c.creator_user_id, m.channel_id, m.id
FROM channel_messages m
JOIN channels c ON c.id = m.channel_id
WHERE m.expires_at > 0
  AND m.expires_at <= $1
  AND NOT m.deleted
  AND NOT c.deleted
ORDER BY m.expires_at ASC, m.channel_id ASC, m.id ASC
LIMIT $2`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("claim expired channel messages: %w", err)
	}
	defer rows.Close()
	type key struct {
		userID    int64
		channelID int64
	}
	index := make(map[key]int)
	out := make([]domain.DeleteChannelMessagesRequest, 0)
	for rows.Next() {
		var userID, channelID int64
		var id int
		if err := rows.Scan(&userID, &channelID, &id); err != nil {
			return nil, fmt.Errorf("scan expired channel message: %w", err)
		}
		k := key{userID: userID, channelID: channelID}
		pos, ok := index[k]
		if !ok {
			pos = len(out)
			index[k] = pos
			out = append(out, domain.DeleteChannelMessagesRequest{
				UserID:    userID,
				ChannelID: channelID,
				Date:      now,
				IDs:       make([]int, 0, 8),
			})
		}
		out[pos].IDs = append(out[pos].IDs, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expired channel messages: %w", err)
	}
	return out, nil
}
