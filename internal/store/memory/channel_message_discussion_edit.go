package memory

import "telesrv/internal/domain"

// liveDiscussionCopyIndexLocked finds the automatic copy of a broadcast post
// in its linked discussion group (postgres liveDiscussionCopyTx).
func (s *ChannelStore) liveDiscussionCopyIndexLocked(channel domain.Channel, post domain.ChannelMessage) (domain.Channel, int, bool) {
	if !channel.Broadcast || channel.Megagroup || post.Discussion == nil {
		return domain.Channel{}, 0, false
	}
	group, ok := s.channels[post.Discussion.ChannelID]
	if !ok || group.Deleted || !group.Megagroup {
		return domain.Channel{}, 0, false
	}
	idx, ok := s.findMessageIndexLocked(group.ID, post.Discussion.MessageID)
	if !ok || !domain.IsLiveDiscussionCopyOf(s.messages[group.ID][idx], post) {
		return domain.Channel{}, 0, false
	}
	return group, idx, true
}

// cascadeEditDiscussionCopyLocked mirrors a broadcast post edit onto its
// discussion copy (postgres cascadeEditDiscussionCopyTx).
func (s *ChannelStore) cascadeEditDiscussionCopyLocked(channel domain.Channel, post domain.ChannelMessage, req domain.EditChannelMessageRequest) *domain.EditChannelMessageResult {
	group, idx, ok := s.liveDiscussionCopyIndexLocked(channel, post)
	if !ok {
		return nil
	}
	copyMsg := s.messages[group.ID][idx]
	pts := s.nextChannelPtsLocked(group.ID)
	copyMsg.Body = post.Body
	copyMsg.Entities = append([]domain.MessageEntity(nil), post.Entities...)
	if req.Media != nil && post.Media != nil {
		media := *post.Media
		copyMsg.Media = &media
	}
	if req.SetReplyMarkup {
		copyMsg.ReplyMarkup = cloneReplyMarkup(post.ReplyMarkup)
	}
	if req.SetRichMessage {
		copyMsg.RichMessage = cloneRichMessage(post.RichMessage)
	}
	copyMsg.EditDate = post.EditDate
	copyMsg.Pts = pts
	s.messages[group.ID][idx] = copyMsg
	group.Pts = pts
	s.channels[group.ID] = group
	event := domain.ChannelUpdateEvent{
		ChannelID:    group.ID,
		Type:         domain.ChannelUpdateEditMessage,
		Pts:          pts,
		PtsCount:     1,
		Date:         post.EditDate,
		Message:      cloneChannelMessage(copyMsg),
		SenderUserID: req.UserID,
	}
	s.appendChannelEventLocked(event)
	return &domain.EditChannelMessageResult{
		Channel:    group,
		Message:    cloneChannelMessage(copyMsg),
		Event:      cloneChannelEvent(event),
		Recipients: s.activeMemberIDsLocked(group.ID, 0, 0),
	}
}

// cascadeDiscussionWebPageLocked resolves the copy's pending link preview
// together with the post's (postgres cascadeDiscussionWebPageTx).
func (s *ChannelStore) cascadeDiscussionWebPageLocked(channel domain.Channel, post domain.ChannelMessage, req domain.EditChannelMessageRequest) *domain.EditChannelMessageResult {
	group, idx, ok := s.liveDiscussionCopyIndexLocked(channel, post)
	if !ok || req.Media == nil {
		return nil
	}
	copyMsg := s.messages[group.ID][idx]
	if !domain.IsPendingWebPageMedia(copyMsg.Media, req.ExpectedWebPageID) {
		return nil
	}
	pts := s.nextChannelPtsLocked(group.ID)
	media := *req.Media
	copyMsg.Media = &media
	copyMsg.Pts = pts
	s.messages[group.ID][idx] = copyMsg
	group.Pts = pts
	s.channels[group.ID] = group
	event := domain.ChannelUpdateEvent{
		ChannelID:    group.ID,
		Type:         domain.ChannelUpdateWebPage,
		Pts:          pts,
		PtsCount:     1,
		Date:         copyMsg.Date,
		Message:      cloneChannelMessage(copyMsg),
		SenderUserID: req.UserID,
	}
	s.appendChannelEventLocked(event)
	return &domain.EditChannelMessageResult{
		Channel:    group,
		Message:    cloneChannelMessage(copyMsg),
		Event:      cloneChannelEvent(event),
		Recipients: s.activeMemberIDsLocked(group.ID, 0, 0),
	}
}
