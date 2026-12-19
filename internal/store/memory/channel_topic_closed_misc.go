package memory

import "telesrv/internal/domain"

// wave4-misc: a closed General topic refuses messages from members who cannot
// manage topics, like any other closed topic (TOPIC_CLOSED). Called with s.mu
// held.
func (s *ChannelStore) checkGeneralForumTopicOpenLocked(req domain.SendChannelMessageRequest, member domain.ChannelMember, channel domain.Channel, selfBoostsApplied int, reply *domain.MessageReply) error {
	if !domain.GeneralForumTopicClosedFor(channel, req, reply, s.generalForumTopicStateLocked(req.ChannelID)) {
		return nil
	}
	general := domain.ChannelForumTopic{ChannelID: req.ChannelID, TopicID: domain.ForumGeneralTopicID, CreatorUserID: channel.CreatorUserID}
	if canPostIntoClosedForumTopic(channel, member, general, req.UserID, selfBoostsApplied) {
		return nil
	}
	return domain.ErrForumTopicClosed
}

// canPostIntoClosedForumTopic: who may still post into a closed topic. Those
// who may manage the topic (its creator, members whose topic rights are not
// restricted) and administrators with can_manage_topics.
func canPostIntoClosedForumTopic(channel domain.Channel, member domain.ChannelMember, topic domain.ChannelForumTopic, userID int64, selfBoostsApplied int) bool {
	if member.Role == domain.ChannelRoleCreator || (member.Role == domain.ChannelRoleAdmin && member.AdminRights.ManageTopics) {
		return true
	}
	return canManageForumTopic(channel, member, topic, userID, selfBoostsApplied)
}
