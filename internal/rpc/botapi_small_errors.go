package rpc

// wave3-small error markers (texts in internal/botapi/errors_small.go).
const (
	botAPIErrPrivateBan          = "BOTAPI_PRIVATE_BAN"            // can't ban members in private chats
	botAPIErrPrivateLeave        = "BOTAPI_PRIVATE_LEAVE"          // can't leave private chats
	botAPIErrMediaGroupEmpty     = "BOTAPI_MEDIA_GROUP_EMPTY"      // there are no messages to send
	botAPIErrMediaGroupTooMany   = "BOTAPI_MEDIA_GROUP_TOO_MANY"   // too many messages to send as an album
	botAPIErrMessagePollNotFound = "BOTAPI_MESSAGE_POLL_NOT_FOUND" // stopPoll on a message without a poll
)
