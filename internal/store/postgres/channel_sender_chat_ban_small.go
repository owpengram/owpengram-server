package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// wave3-small: channels banned as message senders (send_as) in a supergroup
// or channel, stored in channel_banned_sender_chats.

// SetChannelSenderChatBanned bans or unbans a sender channel. The caller must
// be an active creator or admin with the ban right; the sender must be
// another existing channel. A ban or unban is written to the admin log.
func (s *ChannelStore) SetChannelSenderChatBanned(ctx context.Context, req domain.SetChannelSenderChatBanRequest) (domain.SetChannelSenderChatBanResult, error) {
	if req.UserID == 0 || req.ChannelID == 0 || req.SenderChatID == 0 {
		return domain.SetChannelSenderChatBanResult{}, domain.ErrChannelInvalid
	}
	if req.Date == 0 {
		req.Date = nowUnix()
	}
	beginner, ok := s.db.(txBeginner)
	if !ok {
		return domain.SetChannelSenderChatBanResult{}, fmt.Errorf("ban sender chat: db does not support transactions")
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return domain.SetChannelSenderChatBanResult{}, fmt.Errorf("begin ban sender chat: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()
	channel, member, err := s.getChannelForMember(ctx, tx, req.UserID, req.ChannelID)
	if err != nil {
		return domain.SetChannelSenderChatBanResult{}, err
	}
	if !domain.CanBanChannelMembers(member) {
		return domain.SetChannelSenderChatBanResult{}, domain.ErrChannelAdminRequired
	}
	if req.SenderChatID == req.ChannelID {
		return domain.SetChannelSenderChatBanResult{}, domain.ErrChannelInvalid
	}
	if _, err := getChannelByID(ctx, tx, req.SenderChatID); err != nil {
		return domain.SetChannelSenderChatBanResult{}, domain.ErrChannelInvalid
	}
	var prev domain.ChannelBannedSenderChat
	err = tx.QueryRow(ctx, `
SELECT kicked_by, date FROM channel_banned_sender_chats
WHERE channel_id = $1 AND sender_chat_id = $2 FOR UPDATE`, req.ChannelID, req.SenderChatID).Scan(&prev.KickedBy, &prev.Date)
	wasBanned := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return domain.SetChannelSenderChatBanResult{}, fmt.Errorf("read sender chat ban: %w", err)
	}
	prev.ChannelID, prev.SenderChatID = req.ChannelID, req.SenderChatID
	left := domain.ChannelMember{ChannelID: req.ChannelID, SenderChatID: req.SenderChatID, Status: domain.ChannelMemberLeft}
	banned := domain.BannedSenderChatMember(domain.ChannelBannedSenderChat{ChannelID: req.ChannelID, SenderChatID: req.SenderChatID, KickedBy: req.UserID, Date: req.Date})
	out := domain.SetChannelSenderChatBanResult{Channel: channel}
	if wasBanned {
		out.Previous = domain.BannedSenderChatMember(prev)
	} else {
		out.Previous = left
	}
	if wasBanned == req.Banned {
		out.Current = out.Previous
		return out, nil
	}
	logType := domain.ChannelAdminLogParticipantUnban
	if req.Banned {
		if _, err := tx.Exec(ctx, `
INSERT INTO channel_banned_sender_chats (channel_id, sender_chat_id, kicked_by, date)
VALUES ($1, $2, $3, $4)`, req.ChannelID, req.SenderChatID, req.UserID, req.Date); err != nil {
			return domain.SetChannelSenderChatBanResult{}, fmt.Errorf("ban sender chat: %w", err)
		}
		out.Current = banned
		logType = domain.ChannelAdminLogParticipantBan
	} else {
		if _, err := tx.Exec(ctx, `
DELETE FROM channel_banned_sender_chats WHERE channel_id = $1 AND sender_chat_id = $2`, req.ChannelID, req.SenderChatID); err != nil {
			return domain.SetChannelSenderChatBanResult{}, fmt.Errorf("unban sender chat: %w", err)
		}
		out.Current = left
	}
	prevLog, curLog := out.Previous, out.Current
	if err := s.insertChannelAdminLogTx(ctx, tx, domain.ChannelAdminLogEvent{
		ChannelID:       req.ChannelID,
		UserID:          req.UserID,
		Date:            req.Date,
		Type:            logType,
		PrevParticipant: &prevLog,
		NewParticipant:  &curLog,
	}); err != nil {
		return domain.SetChannelSenderChatBanResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.SetChannelSenderChatBanResult{}, fmt.Errorf("commit ban sender chat: %w", err)
	}
	committed = true
	out.Changed = true
	return out, nil
}

// ChannelSenderChatBanned reports whether senderChatID is banned in channelID.
func (s *ChannelStore) ChannelSenderChatBanned(ctx context.Context, channelID, senderChatID int64) (bool, error) {
	var one int
	err := s.db.QueryRow(ctx, `
SELECT 1 FROM channel_banned_sender_chats WHERE channel_id = $1 AND sender_chat_id = $2`, channelID, senderChatID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("sender chat banned: %w", err)
	}
	return true, nil
}

// ListChannelBannedSenderChats lists the banned sender channels of a chat,
// newest first, at most limit (0 = 200).
func (s *ChannelStore) ListChannelBannedSenderChats(ctx context.Context, channelID int64, limit int) ([]domain.ChannelBannedSenderChat, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	rows, err := s.db.Query(ctx, `
SELECT sender_chat_id, kicked_by, date FROM channel_banned_sender_chats
WHERE channel_id = $1 ORDER BY date DESC, sender_chat_id DESC LIMIT $2`, channelID, limit)
	if err != nil {
		return nil, fmt.Errorf("list banned sender chats: %w", err)
	}
	defer rows.Close()
	var out []domain.ChannelBannedSenderChat
	for rows.Next() {
		ban := domain.ChannelBannedSenderChat{ChannelID: channelID}
		if err := rows.Scan(&ban.SenderChatID, &ban.KickedBy, &ban.Date); err != nil {
			return nil, err
		}
		out = append(out, ban)
	}
	return out, rows.Err()
}

// SenderChatChannels loads the channels named by sender chat bans, for
// drawing them in the banned list and admin log (they posted in the chat, so
// the admins already see them as message senders).
func (s *ChannelStore) SenderChatChannels(ctx context.Context, ids []int64) ([]domain.Channel, error) {
	return listChannelsByIDs(ctx, s.db, ids)
}
