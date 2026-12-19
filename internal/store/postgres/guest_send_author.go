package postgres

import "telesrv/internal/domain"

// wave5-guest: a guest bot's answer is the caller's send authored by the bot.

func privateSendAuthor(req domain.SendPrivateTextRequest) int64 {
	if req.GuestBotID != 0 {
		return req.GuestBotID
	}
	return req.SenderUserID
}

func channelSendAuthor(req domain.SendChannelMessageRequest) domain.Peer {
	if req.GuestBotID != 0 {
		return domain.Peer{Type: domain.PeerTypeUser, ID: req.GuestBotID}
	}
	return domain.Peer{Type: domain.PeerTypeUser, ID: req.UserID}
}
