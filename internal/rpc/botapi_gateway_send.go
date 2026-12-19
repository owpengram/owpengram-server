package rpc

import (
	"context"
	"errors"
	"strings"
	"time"

	"telesrv/internal/domain"
)

// botAPIOutgoing is the content of one Bot API send after the HTTP request
// was parsed: text (or caption) with entities, optional media and optional
// rich message.
type botAPIOutgoing struct {
	text     string
	entities []domain.MessageEntity
	media    *domain.MessageMedia
	rich     *domain.MessageRichMessage
	// forward is the forward header of forwardMessage(s); nil otherwise.
	forward *domain.MessageForward
	// groupedID puts the message into an album (sendMediaGroup, and copies
	// or forwards of an album).
	groupedID int64
}

// botAPIDeliver writes one Bot API message through the same private/channel
// state machines MTProto sends use, applying the options every send method
// shares: disable_notification, protect_content, message_effect_id,
// message_thread_id and reply_parameters.
//
// As in tdlib/telegram-bot-api (check_reply_parameters ->
// TdOnCheckMessageCallback), a reply to a message that does not exist fails
// with REPLY_MESSAGE_ID_INVALID unless allow_sending_without_reply is set, in
// which case the message is sent without the reply (still in its topic).
func (r *Router) botAPIDeliver(ctx context.Context, botID int64, peer domain.Peer, out botAPIOutgoing, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if conn, ok := domain.BotAPIBusinessConnectionFrom(ctx); ok { // wave4-business
		return r.businessDeliver(ctx, botID, conn, peer, out, replyMarkup, opts)
	}
	if out.forward == nil { // wave3-games: a game message starts with its game button
		if err := checkGameReplyMarkup(out.media, replyMarkup); err != nil {
			return domain.Message{}, botAPIMsgsRPCErr(err)
		}
	}
	// message_effect_id is for private chats only (Bot API spec).
	if opts.EffectID != 0 && (peer.Type != domain.PeerTypeUser || r.messageEffectInvalid(ctx, opts.EffectID)) {
		return domain.Message{}, effectIDInvalidErr()
	}
	// wave4-content: channel direct messages chats.
	if msg, handled, err := r.botAPIDeliverDirectMessages(ctx, botID, peer, out, replyMarkup, opts); handled {
		return msg, err
	}
	if peer.Type == domain.PeerTypeUser {
		if r.deps.Messages == nil {
			return domain.Message{}, errors.New("BOT_INVALID")
		}
		if err := r.botAPICheckPrivateRecipient(ctx, botID, peer.ID); err != nil {
			return domain.Message{}, err
		}
	}
	thread, err := r.botAPIMessageThread(ctx, botID, peer, opts.TopMessageID)
	if err != nil {
		return domain.Message{}, err
	}
	threadReply := botAPIThreadReply(peer, thread)
	reply := threadReply
	if opts.Reply.MessageID > 0 {
		explicit, err := r.botAPIReply(ctx, botID, peer, thread, opts.Reply)
		switch {
		case err == nil:
			reply = explicit
		case !opts.Reply.AllowSendingWithoutReply || !botAPIReplyNotFound(err):
			return domain.Message{}, err
		}
	}
	msg, err := r.botAPIDeliverOnce(ctx, botID, peer, out, replyMarkup, opts, reply)
	if err != nil && reply != threadReply && opts.Reply.AllowSendingWithoutReply && botAPIReplyNotFound(err) {
		reply = threadReply
		msg, err = r.botAPIDeliverOnce(ctx, botID, peer, out, replyMarkup, opts, reply)
	}
	if err != nil && reply == threadReply && threadReply != nil && botAPIReplyNotFound(err) {
		// The only reply was the topic root: the topic itself is missing.
		return domain.Message{}, errors.New("MESSAGE_THREAD_ID_INVALID")
	}
	return msg, err
}

func (r *Router) botAPIDeliverOnce(ctx context.Context, botID int64, peer domain.Peer, out botAPIOutgoing, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions, reply *domain.MessageReply) (domain.Message, error) {
	if peer.Type == domain.PeerTypeChannel {
		return r.botAPISendChannelOutgoing(ctx, botID, peer.ID, out, replyMarkup, opts.Silent, opts.NoForwards, reply)
	}
	res, err := r.deps.Messages.SendPrivateText(ctx, botID, domain.SendPrivateTextRequest{
		SenderUserID:    botID,
		RecipientUserID: peer.ID,
		RandomID:        randomNonZeroInt64(),
		Message:         out.text,
		Entities:        append([]domain.MessageEntity(nil), out.entities...),
		Media:           out.media,
		RichMessage:     out.rich,
		Silent:          opts.Silent,
		NoForwards:      opts.NoForwards,
		ReplyTo:         reply,
		Forward:         out.forward,
		GroupedID:       out.groupedID,
		Date:            int(time.Now().Unix()),
		ReplyMarkup:     replyMarkup,
		Effect:          opts.EffectID,
	})
	if err != nil {
		return domain.Message{}, botAPIPrivateSendErr(err)
	}
	if !res.Duplicate {
		// A link preview starts as a pending placeholder; resolve it out of
		// band exactly like messages.sendMessage does.
		r.maybeEnqueueWebPageResolve(botID, peer, res.SenderMessage.ID, res.SenderMessage.Media)
	}
	return res.SenderMessage, nil
}

// botAPIMessageThread validates message_thread_id the way
// Client::check_message_topic does: it selects a topic in forum supergroups
// (the General topic cannot be addressed), is ignored in other supergroups
// and channels, and private chats here have no topics.
func (r *Router) botAPIMessageThread(ctx context.Context, botID int64, peer domain.Peer, thread int) (int, error) {
	if thread <= 0 {
		return 0, nil
	}
	if peer.Type != domain.PeerTypeChannel {
		return 0, errors.New("MESSAGE_THREAD_ID_INVALID")
	}
	if r.deps.Channels == nil {
		return 0, errors.New("CHAT_ID_INVALID")
	}
	view, err := r.deps.Channels.GetChannel(ctx, botID, peer.ID)
	if err != nil || view.Forbidden {
		return 0, errors.New("CHAT_ID_INVALID")
	}
	if !view.Channel.Forum {
		return 0, nil
	}
	if thread == 1 {
		return 0, errors.New("MESSAGE_THREAD_ID_INVALID")
	}
	return thread, nil
}

// botAPIThreadReply is the reply header of a message that only goes into a
// forum topic: a reply to the topic root, as Telegram clients send it.
func botAPIThreadReply(peer domain.Peer, thread int) *domain.MessageReply {
	if thread <= 0 {
		return nil
	}
	return &domain.MessageReply{Peer: peer, MessageID: thread, TopMessageID: thread}
}

// botAPIReply builds the reply header for an explicit reply_parameters
// message_id (thread is the forum topic, 0 outside forums). A reply into
// another chat (reply_parameters.chat_id) needs the bot to see that message;
// channel sources are checked here because the private store only checks
// private sources.
func (r *Router) botAPIReply(ctx context.Context, botID int64, peer domain.Peer, thread int, params domain.BotAPIReplyParameters) (*domain.MessageReply, error) {
	source := peer
	if params.ChatID == 0 && params.ChatUsername != "" {
		// reply_parameters.chat_id as "@username" (Client.cpp check_chat).
		chatID, err := r.BotAPIResolveChatUsername(ctx, botID, params.ChatUsername)
		if err != nil {
			return nil, errors.New("REPLY_MESSAGE_ID_INVALID")
		}
		params.ChatID = chatID
	}
	if params.ChatID != 0 {
		parsed, ok := botAPIPeerFromChatID(params.ChatID)
		if !ok {
			return nil, errors.New("REPLY_MESSAGE_ID_INVALID")
		}
		source = parsed
	}
	if source != peer && source.Type == domain.PeerTypeChannel {
		if r.deps.Channels == nil {
			return nil, errors.New("REPLY_MESSAGE_ID_INVALID")
		}
		history, err := r.deps.Channels.GetMessages(ctx, botID, source.ID, []int{params.MessageID})
		if err != nil || len(history.Messages) != 1 || history.Messages[0].ID != params.MessageID {
			return nil, errors.New("REPLY_MESSAGE_ID_INVALID")
		}
	}
	reply := &domain.MessageReply{
		Peer:          source,
		MessageID:     params.MessageID,
		TopMessageID:  thread,
		QuoteText:     params.Quote,
		QuoteEntities: append([]domain.MessageEntity(nil), params.QuoteEntities...),
		QuoteOffset:   params.QuotePosition,
	}
	if params.Quote == "" {
		reply.QuoteEntities, reply.QuoteOffset = nil, 0
	}
	return reply, nil
}

func botAPIReplyNotFound(err error) bool {
	return err != nil && (errors.Is(err, domain.ErrReplyMessageIDInvalid) ||
		strings.Contains(strings.ToUpper(err.Error()), "REPLY_MESSAGE_ID_INVALID"))
}

// botAPIPrivateSendErr turns private store errors that have a Bot API marker
// into it; anything else is passed through unchanged.
func botAPIPrivateSendErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrReplyMessageIDInvalid):
		return errors.New("REPLY_MESSAGE_ID_INVALID")
	case errors.Is(err, domain.ErrQuoteTextInvalid):
		return errors.New("QUOTE_TEXT_INVALID")
	default:
		return err
	}
}

// botAPILinkPreviewMedia builds the link preview of a Bot API text message
// from link_preview_options: none when disabled, otherwise the preview of
// options.URL or of the first link in the text, sized and placed as asked.
func (r *Router) botAPILinkPreviewMedia(ctx context.Context, text string, entities []domain.MessageEntity, options domain.BotAPILinkPreviewOptions) *domain.MessageMedia {
	if options.Disabled {
		return nil
	}
	rawURL := options.URL
	if rawURL == "" {
		var ok bool
		rawURL, ok = firstPreviewableURL(text, tgMessageEntities(entities))
		if !ok {
			return nil
		}
	}
	return r.webPagePendingOrCachedMedia(ctx, rawURL, options.ShowAboveText, options.PreferLargeMedia, options.PreferSmallMedia)
}
