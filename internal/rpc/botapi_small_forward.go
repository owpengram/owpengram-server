package rpc

import (
	"context"

	"telesrv/internal/domain"
)

// botAPIForwardSourceChannelMessages loads the messages a bot forwards or
// copies from a supergroup or channel. Like Telegram, a bot in privacy mode
// may forward or copy any message of a chat it is a member of by id, so the
// privacy-mode filter of GetMessages does not apply here (wave3-small).
func (r *Router) botAPIForwardSourceChannelMessages(ctx context.Context, botID, channelID int64, ids []int) (domain.ChannelHistory, error) {
	type unfiltered interface {
		GetMessagesForBotForward(ctx context.Context, userID, channelID int64, ids []int) (domain.ChannelHistory, error)
	}
	if svc, ok := r.deps.Channels.(unfiltered); ok {
		return svc.GetMessagesForBotForward(ctx, botID, channelID, ids)
	}
	return r.deps.Channels.GetMessages(ctx, botID, channelID, ids)
}
