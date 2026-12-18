package botapi

import (
	"telesrv/internal/domain"
)

// Projection pieces of the Bot API wave 2 "msgs" area: Dice, the video cover
// and start timestamp, and external_reply (Client.cpp JsonMessage /
// JsonExternalReplyInfo).

// apiDiceMedia projects a dice message as Message.dice.
func apiDiceMedia(media *domain.MessageMedia) map[string]any {
	if media == nil || media.Dice == nil || media.Dice.Emoticon == "" {
		return nil
	}
	return map[string]any{"dice": map[string]any{"emoji": media.Dice.Emoticon, "value": media.Dice.Value}}
}

// apiAddVideoCover adds Video.cover and Video.start_timestamp to a projected
// document media.
func apiAddVideoCover(projected map[string]any, media *domain.MessageMedia) map[string]any {
	if projected == nil || media == nil {
		return projected
	}
	video, ok := projected["video"].(map[string]any)
	if !ok {
		return projected
	}
	if media.VideoCover != nil {
		if sizes := apiPhotoSizes(*media.VideoCover); len(sizes) > 0 {
			video["cover"] = sizes
		}
	}
	if media.VideoTimestamp > 0 {
		video["start_timestamp"] = media.VideoTimestamp
	}
	return projected
}

// apiMessageIsExternalReply reports a reply to a message of another chat (or
// a stored external reply snapshot); Telegram sends those as external_reply
// instead of reply_to_message.
func apiMessageIsExternalReply(msg domain.Message) bool {
	reply := msg.ReplyTo
	if reply == nil || reply.StoryID != 0 {
		return false
	}
	if reply.External != nil {
		return true
	}
	return reply.MessageID > 0 && reply.Peer.ID != 0 && reply.Peer != msg.Peer
}

// apiExternalReply projects ExternalReplyInfo: the origin of the replied
// message, its chat and id when it is in a supergroup or channel, and its
// media as of the time of the reply.
func apiExternalReply(msg domain.Message, users map[int64]domain.User, channels map[int64]domain.Channel) map[string]any {
	reply := msg.ReplyTo
	if !apiMessageIsExternalReply(msg) {
		return nil
	}
	var origin domain.MessageForward
	var media *domain.MessageMedia
	if reply.External != nil {
		origin = reply.External.From
		media = reply.External.Media
	}
	if origin.From.ID == 0 && origin.FromName == "" {
		origin.From = reply.Peer
		if reply.Peer.Type == domain.PeerTypeChannel {
			origin.ChannelPost = reply.MessageID
		}
	}
	if origin.Date <= 0 {
		origin.Date = msg.Date
	}
	probe := map[string]any{}
	apiMessageForwardFields(probe, domain.Message{Peer: msg.Peer, Forward: &origin}, users, channels)
	out := map[string]any{}
	if value, ok := probe["forward_origin"]; ok {
		out["origin"] = value
	} else {
		out["origin"] = map[string]any{"type": "hidden_user", "sender_user_name": origin.FromName, "date": origin.Date}
	}
	if reply.Peer.Type == domain.PeerTypeChannel && reply.Peer.ID != 0 {
		out["chat"] = apiChat(reply.Peer, users, channels)
		if reply.MessageID > 0 {
			out["message_id"] = reply.MessageID
		}
	}
	projected := apiMessageMedia(media, users, channels)
	for key, value := range projected {
		out[key] = value
	}
	if media != nil && media.Spoiler && apiMediaSupportsSpoiler(projected) {
		out["has_media_spoiler"] = true
	}
	if options := apiLinkPreviewOptions(media); options != nil {
		out["link_preview_options"] = options
	}
	return out
}
