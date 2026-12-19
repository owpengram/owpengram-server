package domain

// wave3-small domain types.

// SetChannelHistoryTTLResult is a changed auto-delete timer of a channel or
// supergroup and the messageActionSetMessagesTTL service message it posted.
// Changed is false (and Message zero) when the period was already set.
type SetChannelHistoryTTLResult struct {
	Channel    Channel
	Changed    bool
	Message    ChannelMessage
	Event      ChannelUpdateEvent
	Recipients []int64
}
