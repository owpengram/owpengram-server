package rpc

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave4-business: what a connected bot does in the business account's chats.
// Every action runs as the business account (messages are sent, edited,
// pinned and read by the owner, as in Telegram, where the customer sees the
// owner write) after the checks: the right is granted, the chat is in the
// recipients scope, and for sends the customer wrote in the last 24 hours.

// businessDeliver is botAPIDeliver for a business connection.
func (r *Router) businessDeliver(ctx context.Context, botID int64, conn domain.BusinessBotConnection, peer domain.Peer, out botAPIOutgoing, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if r.deps.Messages == nil {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	if out.forward != nil {
		return domain.Message{}, errors.New(businessErrAccessForbidden)
	}
	if err := businessRight(conn.Rights.Reply); err != nil {
		return domain.Message{}, err
	}
	if err := r.businessCheckChat(ctx, conn, peer, true); err != nil {
		return domain.Message{}, err
	}
	if opts.EffectID != 0 && r.messageEffectInvalid(ctx, opts.EffectID) {
		return domain.Message{}, effectIDInvalidErr()
	}
	owner := conn.OwnerUserID
	var reply *domain.MessageReply
	if opts.Reply.MessageID > 0 {
		found := false
		if opts.Reply.ChatID == 0 || opts.Reply.ChatID == peer.ID {
			if list, err := r.deps.Messages.GetMessages(ctx, owner, []int{opts.Reply.MessageID}); err == nil {
				for _, msg := range list.Messages {
					if msg.ID == opts.Reply.MessageID && msg.Peer == peer {
						found = true
					}
				}
			}
		}
		switch {
		case found:
			reply = &domain.MessageReply{MessageID: opts.Reply.MessageID}
		case !opts.Reply.AllowSendingWithoutReply:
			return domain.Message{}, domain.ErrReplyMessageIDInvalid
		}
	}
	res, err := r.deps.Messages.SendPrivateText(ctx, owner, domain.SendPrivateTextRequest{
		SenderUserID:    owner,
		RecipientUserID: peer.ID,
		RandomID:        randomNonZeroInt64(),
		Message:         out.text,
		Entities:        append([]domain.MessageEntity(nil), out.entities...),
		Media:           out.media,
		RichMessage:     out.rich,
		Silent:          opts.Silent,
		NoForwards:      opts.NoForwards,
		ReplyTo:         reply,
		GroupedID:       out.groupedID,
		Date:            int(r.clock.Now().Unix()),
		ReplyMarkup:     replyMarkup,
		Effect:          opts.EffectID,
	})
	if err != nil {
		return domain.Message{}, botAPIPrivateSendErr(err)
	}
	if !res.Duplicate {
		r.maybeEnqueueWebPageResolve(owner, peer, res.SenderMessage.ID, res.SenderMessage.Media)
		r.businessRecordSent(ctx, conn, peer, res.SenderMessage)
		r.enqueueBotAPIPrivateMessageUpdateAsync(withoutBusinessEcho(ctx, owner), res)
	}
	return res.SenderMessage, nil
}

func (r *Router) businessRecordSent(ctx context.Context, conn domain.BusinessBotConnection, peer domain.Peer, msg domain.Message) {
	svc, ok := r.businessConnections()
	if !ok || msg.ID <= 0 {
		return
	}
	if err := svc.RecordBusinessBotMessages(ctx, []domain.BusinessBotMessage{{
		OwnerUserID: conn.OwnerUserID, MessageID: msg.ID, PeerUserID: peer.ID, BotUserID: conn.BotUserID,
		ConnectionID: conn.ID, Outgoing: true, SentByBot: true, Date: msg.Date,
	}}); err != nil {
		r.log.Warn("record business message sent by bot")
	}
}

// businessSentByBot reports whether the connection's bot sent the message.
func (r *Router) businessSentByBot(ctx context.Context, conn domain.BusinessBotConnection, messageID int) bool {
	svc, ok := r.businessConnections()
	if !ok {
		return false
	}
	known, err := svc.ListBusinessBotMessages(ctx, conn.OwnerUserID, []int{messageID})
	if err != nil {
		return false
	}
	for _, msg := range known {
		if msg.MessageID == messageID && msg.SentByBot && msg.BotUserID == conn.BotUserID {
			return true
		}
	}
	return false
}

// businessMessage loads a message of the business chat from the owner's box.
func (r *Router) businessMessage(ctx context.Context, conn domain.BusinessBotConnection, peer domain.Peer, messageID int) (domain.Message, error) {
	if r.deps.Messages == nil || messageID <= 0 || messageID > domain.MaxMessageBoxID {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	list, err := r.deps.Messages.GetMessages(ctx, conn.OwnerUserID, []int{messageID})
	if err != nil {
		return domain.Message{}, err
	}
	for _, msg := range list.Messages {
		if msg.ID == messageID && msg.Peer == peer {
			return msg, nil
		}
	}
	return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
}

// businessEditTarget checks an edit: the owner's outgoing message in a chat
// in scope; one the bot did not send only within 48 hours, as in Telegram.
func (r *Router) businessEditTarget(ctx context.Context, conn domain.BusinessBotConnection, chatID int64, messageID int) (domain.Peer, domain.Message, error) {
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Peer{}, domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if err := businessRight(conn.Rights.Reply); err != nil {
		return domain.Peer{}, domain.Message{}, err
	}
	if err := r.businessCheckChat(ctx, conn, peer, false); err != nil {
		return domain.Peer{}, domain.Message{}, err
	}
	msg, err := r.businessMessage(ctx, conn, peer, messageID)
	if err != nil {
		return domain.Peer{}, domain.Message{}, err
	}
	if !msg.Out {
		return domain.Peer{}, domain.Message{}, errors.New("MESSAGE_AUTHOR_REQUIRED")
	}
	if !r.businessSentByBot(ctx, conn, messageID) && int(r.clock.Now().Unix())-msg.Date > domain.BusinessEditWindowSeconds {
		return domain.Peer{}, domain.Message{}, errors.New("MESSAGE_EDIT_TIME_EXPIRED")
	}
	return peer, msg, nil
}

func (r *Router) businessApplyEdit(ctx context.Context, conn domain.BusinessBotConnection, req domain.EditMessageRequest) (domain.Message, error) {
	req.OwnerUserID = conn.OwnerUserID
	req.EditDate = int(r.clock.Now().Unix())
	res, err := r.deps.Messages.EditMessage(ctx, conn.OwnerUserID, req)
	if err != nil {
		return domain.Message{}, messageEditErr(err)
	}
	r.enqueueBotAPIPrivateEditUpdatesAsync(withoutBusinessEcho(ctx, conn.OwnerUserID), res)
	self := res.Self()
	if self.Message.ID == 0 {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	return self.Message, nil
}

// businessEditText is editMessageText through a business connection.
func (r *Router) businessEditText(ctx context.Context, botID int64, conn domain.BusinessBotConnection, chatID int64, messageID int, text string, entities []domain.MessageEntity, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	if text == "" {
		return domain.Message{}, errors.New("MESSAGE_EMPTY")
	}
	if utf8.RuneCountInString(text) > domain.MaxMessageTextLength {
		return domain.Message{}, errors.New("MESSAGE_TOO_LONG")
	}
	if setReplyMarkup {
		if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
			return domain.Message{}, replyMarkupErr(err)
		}
	}
	peer, _, err := r.businessEditTarget(ctx, conn, chatID, messageID)
	if err != nil {
		return domain.Message{}, err
	}
	return r.businessApplyEdit(ctx, conn, domain.EditMessageRequest{
		Peer: peer, ID: messageID, Message: text,
		Entities:       append([]domain.MessageEntity(nil), r.augmentBotAPIAutoEntities(text, entities)...),
		SetReplyMarkup: setReplyMarkup, ReplyMarkup: replyMarkup, SetRichMessage: true,
	})
}

// businessEditCaption is editMessageCaption / editMessageReplyMarkup through
// a business connection. preserveText keeps the stored text.
func (r *Router) businessEditCaption(ctx context.Context, botID int64, conn domain.BusinessBotConnection, chatID int64, messageID int, preserveText bool, caption string, entities []domain.MessageEntity, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	if setReplyMarkup {
		if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
			return domain.Message{}, replyMarkupErr(err)
		}
	}
	peer, msg, err := r.businessEditTarget(ctx, conn, chatID, messageID)
	if err != nil {
		return domain.Message{}, err
	}
	if preserveText {
		caption, entities = msg.Body, msg.Entities
	} else {
		if utf8.RuneCountInString(caption) > domain.BotCaptionLengthLimit() {
			return domain.Message{}, errors.New("MESSAGE_TOO_LONG")
		}
		stored := botAPIStoredMessage{body: msg.Body, entities: msg.Entities, media: msg.Media}
		if !stored.captionable() {
			return domain.Message{}, errors.New("MESSAGE_HAS_NO_CAPTION")
		}
		entities = r.augmentBotAPIAutoEntities(caption, entities)
	}
	return r.businessApplyEdit(ctx, conn, domain.EditMessageRequest{
		Peer: peer, ID: messageID, Message: caption, Entities: append([]domain.MessageEntity(nil), entities...),
		SetReplyMarkup: setReplyMarkup, ReplyMarkup: replyMarkup,
	})
}

// businessEditMedia is editMessageMedia through a business connection.
func (r *Router) businessEditMedia(ctx context.Context, botID int64, conn domain.BusinessBotConnection, chatID int64, messageID int, input domain.BotAPIEditMediaInput, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	if r.deps.Files == nil {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	if setReplyMarkup {
		if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
			return domain.Message{}, replyMarkupErr(err)
		}
	}
	peer, msg, err := r.businessEditTarget(ctx, conn, chatID, messageID)
	if err != nil {
		return domain.Message{}, err
	}
	oldClass, editable := botAPIEditableMediaKind(msg.Media)
	if !editable {
		return domain.Message{}, errors.New(botAPIErrPrevMediaInvalid)
	}
	if msg.GroupedID != 0 {
		newClass := botAPIMediaGroupClass(input.Kind)
		if input.Kind == "animation" || input.Kind == "live_photo" || newClass != oldClass {
			return domain.Message{}, errors.New(botAPIErrMediaGroupInvalid)
		}
	}
	media, entities, err := r.botAPIEditMediaContent(ctx, botID, peer, input)
	if err != nil {
		return domain.Message{}, err
	}
	return r.businessApplyEdit(ctx, conn, domain.EditMessageRequest{
		Peer: peer, ID: messageID, Message: input.Caption, Entities: append([]domain.MessageEntity(nil), entities...),
		Media: media, SetReplyMarkup: setReplyMarkup, ReplyMarkup: replyMarkup,
	})
}

// businessSendChatAction shows the owner typing in the customer's chat.
func (r *Router) businessSendChatAction(ctx context.Context, conn domain.BusinessBotConnection, chatID int64, action domain.BotAPIChatAction) (bool, error) {
	tgAction, ok := tgBotAPIChatAction(action)
	if !ok {
		return false, errors.New("ACTION_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return false, errors.New("CHAT_ID_INVALID")
	}
	if err := businessRight(conn.Rights.Reply); err != nil {
		return false, err
	}
	if err := r.businessCheckChat(ctx, conn, peer, false); err != nil {
		return false, err
	}
	r.pushTypingUpdate(ctx, peer.ID, &tg.UpdateShort{
		Update: &tg.UpdateUserTyping{UserID: conn.OwnerUserID, Action: tgAction},
		Date:   int(r.clock.Now().Unix()),
	})
	return true, nil
}

// businessUpdatePinned pins or unpins a message of the business chat as the
// owner (message_id 0 unpins the most recent pinned message).
func (r *Router) businessUpdatePinned(ctx context.Context, conn domain.BusinessBotConnection, chatID int64, messageID int, pin, silent bool) (bool, error) {
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return false, errors.New("CHAT_ID_INVALID")
	}
	if err := businessRight(conn.Rights.Reply); err != nil {
		return false, err
	}
	if err := r.businessCheckChat(ctx, conn, peer, false); err != nil {
		return false, err
	}
	owner := conn.OwnerUserID
	if !pin && messageID == 0 {
		messageID = r.botAPILatestPrivatePinned(ctx, owner, peer)
	}
	if _, err := r.businessMessage(ctx, conn, peer, messageID); err != nil {
		return false, err
	}
	req := &tg.MessagesUpdatePinnedMessageRequest{Peer: &tg.InputPeerUser{UserID: peer.ID}, ID: messageID}
	req.SetSilent(silent)
	req.SetUnpin(!pin)
	_, err := r.onMessagesUpdatePinnedMessage(botAPIAdminContext(ctx, owner), req)
	return botAPINotModifiedOK(err)
}

// BotAPIReadBusinessMessage is readBusinessMessage: marks the customer's
// messages up to messageID read for the owner.
func (r *Router) BotAPIReadBusinessMessage(ctx context.Context, botID int64, connectionID string, chatID int64, messageID int) (bool, error) {
	conn, err := r.BotAPIBusinessConnectionForAction(ctx, botID, connectionID)
	if err != nil {
		return false, err
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return false, errors.New("CHAT_ID_INVALID")
	}
	if err := businessRight(conn.Rights.ReadMessages); err != nil {
		return false, err
	}
	if err := r.businessCheckChat(ctx, conn, peer, true); err != nil {
		return false, err
	}
	if _, err := r.businessMessage(ctx, conn, peer, messageID); err != nil {
		return false, err
	}
	owner := conn.OwnerUserID
	read, err := r.deps.Messages.ReadHistory(ctx, owner, domain.ReadHistoryRequest{
		OwnerUserID: owner, Peer: peer, MaxID: messageID, Date: int(r.clock.Now().Unix()),
	})
	if err != nil {
		return false, err
	}
	if read.Changed && read.InboxEvent.Pts != 0 {
		r.pushReadHistoryEvent(ctx, read.OwnerUserID, read.InboxEvent)
		if read.OutboxChanged && read.OutboxEvent.Pts != 0 {
			r.pushReadHistoryEvent(ctx, read.OutboxUserID, read.OutboxEvent)
		}
	}
	return true, nil
}

// BotAPIDeleteBusinessMessages is deleteBusinessMessages: 1-100 messages of
// one chat, deleted for both sides. The bot's own messages need
// can_delete_sent_messages, any other needs can_delete_all_messages.
func (r *Router) BotAPIDeleteBusinessMessages(ctx context.Context, botID int64, connectionID string, messageIDs []int) (bool, error) {
	conn, err := r.BotAPIBusinessConnectionForAction(ctx, botID, connectionID)
	if err != nil {
		return false, err
	}
	if len(messageIDs) == 0 || len(messageIDs) > domain.MaxBusinessDeleteMessageIDs {
		return false, errors.New("MESSAGE_IDS_INVALID")
	}
	if !conn.Rights.DeleteSentMessages && !conn.Rights.DeleteReceivedMessages {
		return false, errors.New(businessErrAccessForbidden)
	}
	if r.deps.Messages == nil {
		return false, errors.New("BOT_INVALID")
	}
	owner := conn.OwnerUserID
	list, err := r.deps.Messages.GetMessages(ctx, owner, messageIDs)
	if err != nil {
		return false, err
	}
	var chat domain.Peer
	ids := make([]int, 0, len(messageIDs))
	for _, msg := range list.Messages {
		if chat.ID == 0 {
			chat = msg.Peer
		} else if msg.Peer != chat {
			return false, errors.New("MESSAGE_IDS_INVALID")
		}
		if !conn.Rights.DeleteReceivedMessages && !r.businessSentByBot(ctx, conn, msg.ID) {
			return false, errors.New(businessErrAccessForbidden)
		}
		ids = append(ids, msg.ID)
	}
	if len(ids) == 0 {
		return true, nil
	}
	if err := r.businessCheckChat(ctx, conn, chat, false); err != nil {
		return false, err
	}
	delCtx := withoutBusinessEcho(ctx, owner)
	res, err := r.deps.Messages.DeleteMessages(delCtx, owner, domain.DeleteMessagesRequest{
		OwnerUserID: owner, IDs: ids, Revoke: true, Date: int(r.clock.Now().Unix()),
	})
	if err != nil {
		return false, err
	}
	if !r.hasReliableUpdateDispatch() {
		for _, deleted := range res.Deleted {
			if deleted.Event.Type != "" {
				r.pushUserUpdates(ctx, deleted.UserID, tgUpdateForOutboxEvent(deleted.Event))
			}
		}
	}
	r.enqueueBusinessDeleteUpdatesAsync(delCtx, res)
	return true, nil
}

// BotAPIBusinessMessageContext is what the Bot API needs to answer a message
// sent or edited through a business connection: the business account, the
// customer and the bot, and the message it replies to from the owner's box.
func (r *Router) BotAPIBusinessMessageContext(ctx context.Context, botID int64, msg domain.Message) (domain.UpdateEvent, error) {
	conn, ok := domain.BotAPIBusinessConnectionFrom(ctx)
	if !ok || conn.BotUserID != botID {
		return domain.UpdateEvent{}, errors.New(businessErrConnectionInvalid)
	}
	event := domain.UpdateEvent{Message: msg}
	if r.deps.Users != nil {
		for _, id := range []int64{conn.OwnerUserID, msg.Peer.ID, botID} {
			if id <= 0 {
				continue
			}
			if u, found, err := r.deps.Users.ByID(ctx, botID, id); err == nil && found {
				event.Users = append(event.Users, u)
			}
		}
	}
	if id := botAPISameChatReplyID(msg); id > 0 && r.deps.Messages != nil {
		if list, err := r.deps.Messages.GetMessages(ctx, conn.OwnerUserID, []int{id}); err == nil {
			for _, reply := range list.Messages {
				if reply.ID == id && reply.Peer == msg.Peer {
					reply := reply
					event.BotAPIReplyTo = &reply
				}
			}
		}
	}
	event.BotAPIEvent = &domain.BotAPIEvent{Business: &domain.BotAPIBusinessEvent{
		ConnectionID: conn.ID, OwnerUserID: conn.OwnerUserID, BotUserID: botID, MessageID: msg.ID,
		SentByBot: r.businessSentByBot(ctx, conn, msg.ID),
	}}
	return event, nil
}
