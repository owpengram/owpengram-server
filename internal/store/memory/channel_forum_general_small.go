package memory

import (
	"context"
	"time"

	"telesrv/internal/domain"
)

// wave3-small: the General forum topic's title and closed/hidden state.

func (s *ChannelStore) generalForumTopicStateLocked(channelID int64) domain.GeneralForumTopicState {
	if state, ok := s.generalTopics[channelID]; ok {
		return state
	}
	return domain.DefaultGeneralForumTopicState()
}

// editGeneralForumTopic is EditForumTopic for topic id 1 (see
// domain.ApplyGeneralForumTopicEdit). Called without s.mu held.
func (s *ChannelStore) editGeneralForumTopic(ctx context.Context, req domain.EditChannelForumTopicRequest, channel domain.Channel, member domain.ChannelMember) (domain.EditChannelForumTopicResult, error) {
	s.mu.Lock()
	selfBoostsApplied := 0
	if channel.Megagroup {
		now := req.Date
		if now == 0 {
			now = int(time.Now().Unix())
		}
		selfBoostsApplied = s.selfBoostsAppliedLocked(req.UserID, req.ChannelID, now)
	}
	general := domain.ChannelForumTopic{ChannelID: req.ChannelID, TopicID: domain.ForumGeneralTopicID, CreatorUserID: channel.CreatorUserID}
	if !canManageForumTopic(channel, member, general, req.UserID, selfBoostsApplied) {
		s.mu.Unlock()
		return domain.EditChannelForumTopicResult{}, domain.ErrChannelAdminRequired
	}
	next, action, err := domain.ApplyGeneralForumTopicEdit(s.generalForumTopicStateLocked(req.ChannelID), req)
	s.mu.Unlock()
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
	s.mu.Lock()
	if s.generalTopics == nil {
		s.generalTopics = make(map[int64]domain.GeneralForumTopicState)
	}
	s.generalTopics[req.ChannelID] = next
	s.mu.Unlock()
	topic, err := s.GeneralForumTopic(ctx, req.UserID, req.ChannelID)
	if err != nil {
		return domain.EditChannelForumTopicResult{}, err
	}
	return domain.EditChannelForumTopicResult{
		Channel:    res.Channel,
		Topic:      topic,
		Message:    res.Message,
		Event:      cloneChannelEvent(res.Event),
		Recipients: append([]int64(nil), res.Recipients...),
	}, nil
}
