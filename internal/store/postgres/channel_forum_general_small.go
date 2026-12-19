package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store/postgres/sqlcgen"
)

// wave3-small: the General forum topic's stored title and closed/hidden
// state (channel_forum_general_topics; no row = the default).

func generalForumTopicState(ctx context.Context, db sqlcgen.DBTX, channelID int64) (domain.GeneralForumTopicState, error) {
	state := domain.DefaultGeneralForumTopicState()
	err := db.QueryRow(ctx, `
SELECT title, closed, hidden FROM channel_forum_general_topics WHERE channel_id = $1`, channelID).
		Scan(&state.Title, &state.Closed, &state.Hidden)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DefaultGeneralForumTopicState(), nil
	}
	if err != nil {
		return domain.GeneralForumTopicState{}, fmt.Errorf("general forum topic state: %w", err)
	}
	if state.Title == "" {
		state.Title = domain.DefaultGeneralForumTopicTitle
	}
	return state, nil
}

// editGeneralForumTopic is EditForumTopic for topic id 1: Telegram's
// channels.editForumTopic rules for General (see
// domain.ApplyGeneralForumTopicEdit), with the topic_edit service message
// posted into General itself.
func (s *ChannelStore) editGeneralForumTopic(ctx context.Context, req domain.EditChannelForumTopicRequest, channel domain.Channel, member domain.ChannelMember) (domain.EditChannelForumTopicResult, error) {
	selfBoostsApplied := 0
	if channel.Megagroup {
		now := req.Date
		if now <= 0 {
			now = nowUnix()
		}
		var err error
		selfBoostsApplied, err = s.countActiveUserBoostsForPeer(ctx, s.db, req.UserID, domain.Peer{Type: domain.PeerTypeChannel, ID: req.ChannelID}, now)
		if err != nil {
			return domain.EditChannelForumTopicResult{}, err
		}
	}
	general := domain.ChannelForumTopic{ChannelID: req.ChannelID, TopicID: domain.ForumGeneralTopicID, CreatorUserID: channel.CreatorUserID}
	if !canManageForumTopic(channel, member, general, req.UserID, selfBoostsApplied) {
		return domain.EditChannelForumTopicResult{}, domain.ErrChannelAdminRequired
	}
	cur, err := generalForumTopicState(ctx, s.db, req.ChannelID)
	if err != nil {
		return domain.EditChannelForumTopicResult{}, err
	}
	next, action, err := domain.ApplyGeneralForumTopicEdit(cur, req)
	if err != nil {
		return domain.EditChannelForumTopicResult{}, err
	}
	res, err := s.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		UserID:    req.UserID,
		ChannelID: req.ChannelID,
		Action:    &action,
		Date:      req.Date,
	})
	if err != nil {
		return domain.EditChannelForumTopicResult{}, err
	}
	if _, err := s.db.Exec(ctx, `
INSERT INTO channel_forum_general_topics (channel_id, title, closed, hidden, updated_at)
VALUES ($1, $2, $3, $4, now())
ON CONFLICT (channel_id) DO UPDATE
SET title = EXCLUDED.title, closed = EXCLUDED.closed, hidden = EXCLUDED.hidden, updated_at = now()`,
		req.ChannelID, next.Title, next.Closed, next.Hidden); err != nil {
		return domain.EditChannelForumTopicResult{}, fmt.Errorf("update general forum topic: %w", err)
	}
	topic, err := s.GeneralForumTopic(ctx, req.UserID, req.ChannelID)
	if err != nil {
		return domain.EditChannelForumTopicResult{}, err
	}
	return domain.EditChannelForumTopicResult{
		Channel:    res.Channel,
		Topic:      topic,
		Message:    res.Message,
		Event:      res.Event,
		Recipients: res.Recipients,
	}, nil
}
