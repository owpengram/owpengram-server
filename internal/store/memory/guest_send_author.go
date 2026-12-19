package memory

import "telesrv/internal/domain"

// wave5-guest: a guest bot's answer is the caller's send authored by the bot.

func memoryPrivateSendAuthor(req domain.SendPrivateTextRequest) domain.Peer {
	if req.GuestBotID != 0 {
		return domain.Peer{Type: domain.PeerTypeUser, ID: req.GuestBotID}
	}
	return domain.Peer{Type: domain.PeerTypeUser, ID: req.SenderUserID}
}

func memoryChannelSendAuthor(req domain.SendChannelMessageRequest) domain.Peer {
	if req.GuestBotID != 0 {
		return domain.Peer{Type: domain.PeerTypeUser, ID: req.GuestBotID}
	}
	return domain.Peer{Type: domain.PeerTypeUser, ID: req.UserID}
}
