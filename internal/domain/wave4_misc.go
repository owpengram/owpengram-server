package domain

import "errors"

// wave4-misc: shared domain values of the Bot API wave 4 "misc" area.

// ErrForumTopicClosed refuses a message into a closed forum topic (General
// included) from a member who cannot manage topics. Telegram answers the
// MTProto error TOPIC_CLOSED; the Bot API passes the code through.
var ErrForumTopicClosed = errors.New("TOPIC_CLOSED")

// GeneralForumTopicClosedFor reports whether a message the request would post
// lands in a closed General topic: a forum message that is not in any other
// topic (reply is the resolved reply header, nil for none). Service messages
// are never refused.
func GeneralForumTopicClosedFor(channel Channel, req SendChannelMessageRequest, reply *MessageReply, general GeneralForumTopicState) bool {
	if !channel.Forum || req.Action != nil || !general.Closed {
		return false
	}
	return reply == nil || !reply.ForumTopic
}
