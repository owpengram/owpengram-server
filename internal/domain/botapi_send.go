package domain

// BotAPISendOptions carries the parameters every Bot API send method shares
// (sendMessage, sendPhoto, ..., sendLocation, sendRichMessage). The zero value
// is an ordinary send: notifications on, forwarding allowed, no reply, no
// thread, default link preview.
type BotAPISendOptions struct {
	// Silent is disable_notification.
	Silent bool
	// NoForwards is protect_content.
	NoForwards bool
	// TopMessageID is message_thread_id: the forum topic of a forum
	// supergroup. Telegram ignores it in other chats.
	TopMessageID int
	// EffectID is message_effect_id (private chats only).
	EffectID int64
	// Reply is reply_parameters, or the legacy reply_to_message_id and
	// allow_sending_without_reply pair.
	Reply BotAPIReplyParameters
	// LinkPreview is link_preview_options, or the legacy
	// disable_web_page_preview flag (text messages only).
	LinkPreview BotAPILinkPreviewOptions
	// InvertMedia is show_caption_above_media.
	InvertMedia bool
	// Spoiler is has_spoiler (photo, video, animation).
	Spoiler bool
	// DirectMessagesTopicID is direct_messages_topic_id: the user whose
	// topic of a channel direct messages chat gets the message
	// (wave4-content).
	DirectMessagesTopicID int64
	// SuggestedPost is suggested_post_parameters, for direct messages chats
	// only (wave4-content).
	SuggestedPost *SuggestedPost
}

// BotAPIReplyParameters is the Bot API ReplyParameters object.
type BotAPIReplyParameters struct {
	MessageID int
	// ChatID is the Bot API chat id of the replied-to message when it lives in
	// another chat; zero means the destination chat.
	ChatID int64
	// ChatUsername is reply_parameters.chat_id given as "@username"
	// (without the "@"); the gateway resolves it like a chat_id.
	ChatUsername string
	// AllowSendingWithoutReply sends the message without a reply instead of
	// failing when the replied-to message does not exist.
	AllowSendingWithoutReply bool
	Quote                    string
	QuoteEntities            []MessageEntity
	QuotePosition            int
}

// BotAPILinkPreviewOptions is the Bot API LinkPreviewOptions object.
type BotAPILinkPreviewOptions struct {
	Disabled         bool
	URL              string
	PreferSmallMedia bool
	PreferLargeMedia bool
	ShowAboveText    bool
}

// BotAPISendMediaInput is the content of one Bot API media send: a file kind
// (photo, document, audio, ...) with its file inputs, or a ready DirectMedia
// (location, live location, venue, contact), plus the caption.
type BotAPISendMediaInput struct {
	Kind          string
	File          BotAPIFileInput
	SecondaryFile BotAPIFileInput
	DirectMedia   *MessageMedia
	Caption       string
	Entities      []MessageEntity
}
