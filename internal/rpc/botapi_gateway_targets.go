package rpc

import (
	"context"
	"errors"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// botAPIDeleteMessageWindow is the age limit for messages a bot deletes. TDLib
// refuses bots older messages in every chat type (MessagesManager
// can_delete_channel_message / the bot revoke_pm_time_limit), and the Bot API
// documents it for deleteMessage: "A message can only be deleted if it was
// sent less than 48 hours ago."
const botAPIDeleteMessageWindow = 48 * time.Hour

// botAPIMaxDeleteMessageIDs is the deleteMessages batch limit (Client.cpp
// process_delete_messages_query: get_message_ids(query, 100)).
const botAPIMaxDeleteMessageIDs = 100

// Stable error codes for the Bot API gateway. The 403 ones are answered with
// HTTP 403 by internal/botapi (see apiErrorStatus there).
const (
	botAPIErrUserBlocked       = "USER_IS_BLOCKED"          // Forbidden: bot was blocked by the user
	botAPIErrCantInitiate      = "BOT_CANT_INITIATE"        // Forbidden: bot can't initiate conversation with a user
	botAPIErrUserIsBot         = "USER_IS_BOT"              // Forbidden: bot can't send messages to bots
	botAPIErrUserDeactivated   = "INPUT_USER_DEACTIVATED"   // Forbidden: user is deactivated
	botAPIErrBotKicked         = "BOT_KICKED"               // Forbidden: bot was kicked from the supergroup/channel chat
	botAPIErrBotNotMember      = "BOT_NOT_MEMBER"           // Forbidden: bot is not a member of the supergroup/channel chat
	botAPIErrDeleteForbidden   = "MESSAGE_DELETE_FORBIDDEN" // Bad Request: message can't be deleted
	botAPIErrMessageIDsInvalid = "MESSAGE_IDS_INVALID"      // Bad Request: too many / no message identifiers
)

// BotAPIResolveChatUsername resolves a Bot API "@username" chat_id the way
// Client.cpp check_chat does (searchPublicChat + TdOnCheckChatCallback with
// by_username=true): public supergroups and channels resolve to their -100…
// id, a bot resolves to its user id, and an ordinary user's username is
// "chat not found" - bots address people only by numeric id.
func (r *Router) BotAPIResolveChatUsername(ctx context.Context, botID int64, username string) (int64, error) {
	if r == nil || botID == 0 {
		return 0, errors.New("BOT_INVALID")
	}
	username = domain.NormalizeUsername(username)
	if username == "" {
		return 0, errors.New("CHAT_ID_INVALID")
	}
	if r.deps.Channels != nil {
		channel, found, err := r.deps.Channels.ResolvePublicUsername(ctx, botID, username)
		if err == nil && found && channel.ID > 0 && !channel.Deleted {
			return -botAPIChannelChatIDBase - channel.ID, nil
		}
	}
	if identity, ok := r.deps.Users.(UserIdentityService); ok {
		user, found, err := identity.ResolveUsername(ctx, botID, username)
		if err == nil && found && user.Bot && !user.Deleted {
			return user.ID, nil
		}
	}
	return 0, errors.New("CHAT_ID_INVALID")
}

// botAPICheckPrivateRecipient is the gate in front of every Bot API message a
// bot sends into a private chat. Telegram refuses them with 403 unless the
// user has started the bot (Client.cpp maps USER_IS_BLOCKED to "bot was
// blocked by the user"; the server answers "bot can't initiate conversation
// with a user" otherwise). Without the gate any bot token could DM any user id.
//
// "Started" means the user wrote to the bot at least once (/start, any message,
// or the bot_allowed service message a Mini App / attach menu / login grant
// leaves in the chat), or granted write access explicitly (bots.allowSendMessage
// and the paths that call it). The history check is read-only on purpose: the
// explicit grant table has its own meaning (bots.canSendMessage, the
// bot_allowed service message on a first grant). Blocking is checked on every
// send because it can change at any time.
func (r *Router) botAPICheckPrivateRecipient(ctx context.Context, botID, userID int64) error {
	if conn, ok := domain.BotAPIBusinessConnectionFrom(ctx); ok { // wave4-business
		if err := businessRight(conn.Rights.Reply); err != nil {
			return err
		}
		return r.businessCheckChat(ctx, conn, domain.Peer{Type: domain.PeerTypeUser, ID: userID}, true)
	}
	if userID == botID {
		return nil
	}
	if r.deps.Users != nil {
		user, found, err := r.deps.Users.ByID(ctx, botID, userID)
		if err != nil {
			return err
		}
		if !found {
			return errors.New("CHAT_ID_INVALID")
		}
		if user.Deleted {
			return errors.New(botAPIErrUserDeactivated)
		}
		if user.Bot {
			return errors.New(botAPIErrUserIsBot)
		}
	}
	blocked, err := r.peerBlocksUser(ctx, botID, userID)
	if err != nil {
		return err
	}
	if blocked {
		return errors.New(botAPIErrUserBlocked)
	}
	started, err := r.botAPIUserStartedBot(ctx, botID, userID)
	if err != nil {
		return err
	}
	if !started {
		return errors.New(botAPIErrCantInitiate)
	}
	return nil
}

func (r *Router) botAPIUserStartedBot(ctx context.Context, botID, userID int64) (bool, error) {
	if r.deps.Bots != nil {
		allowed, err := r.deps.Bots.CanSendMessage(ctx, userID, botID)
		if err != nil {
			return false, err
		}
		if allowed {
			return true, nil
		}
	}
	if r.deps.Messages == nil {
		return false, nil
	}
	list, err := r.deps.Messages.GetHistory(ctx, botID, domain.MessageFilter{
		HasPeer:      true,
		Peer:         domain.Peer{Type: domain.PeerTypeUser, ID: userID},
		SenderUserID: userID,
		Limit:        1,
	})
	if err != nil {
		return false, err
	}
	for _, msg := range list.Messages {
		if msg.Out || msg.Peer.Type != domain.PeerTypeUser || msg.Peer.ID != userID {
			continue
		}
		return true, nil
	}
	return false, nil
}

// botAPIChannelAccessErr maps a channel membership failure to what
// Client.cpp check_chat_access answers: a kicked bot gets 403 "bot was kicked",
// a bot that is not a member of a public chat gets 403 "bot is not a member";
// a private chat the bot cannot see stays "chat not found" so ids of private
// chats are not confirmed to strangers. ok=false means err is not about access.
func (r *Router) botAPIChannelAccessErr(ctx context.Context, channelID int64, err error) (error, bool) {
	switch {
	case errors.Is(err, domain.ErrChannelUserBanned):
		kind := "_FROM_SUPERGROUP"
		if r.deps.Channels != nil {
			if channel, lookupErr := r.deps.Channels.GetJoinableChannel(ctx, domain.OfficialSystemUserID, channelID); lookupErr == nil && channel.Broadcast && !channel.Megagroup {
				kind = "_FROM_CHANNEL"
			}
		}
		return errors.New(botAPIErrBotKicked + kind), true
	case errors.Is(err, domain.ErrChannelPrivate):
		if r.deps.Channels != nil {
			if channel, lookupErr := r.deps.Channels.GetJoinableChannel(ctx, domain.OfficialSystemUserID, channelID); lookupErr == nil &&
				!channel.Deleted && channel.Username != "" {
				if channel.Broadcast && !channel.Megagroup {
					return errors.New(botAPIErrBotNotMember + "_OF_CHANNEL"), true
				}
				return errors.New(botAPIErrBotNotMember + "_OF_SUPERGROUP"), true
			}
		}
		return errors.New("CHAT_ID_INVALID"), true
	case errors.Is(err, domain.ErrChannelInvalid), errors.Is(err, domain.ErrChannelDeleted):
		return errors.New("CHAT_ID_INVALID"), true
	}
	return nil, false
}

// BotAPIDeleteMessage implements Bot API deleteMessage: the message must exist
// in that chat ("message to delete not found" otherwise, Client.cpp
// check_message with allow_empty=false) and the bot must be allowed to delete
// it ("message can't be deleted").
func (r *Router) BotAPIDeleteMessage(ctx context.Context, botID, chatID int64, messageID int) (bool, error) {
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		if _, ok := botAPIPeerFromChatID(chatID); !ok {
			return false, errors.New("CHAT_ID_INVALID")
		}
		return false, errors.New("MESSAGE_ID_INVALID")
	}
	return r.botAPIDeleteMessages(ctx, botID, chatID, []int{messageID}, false)
}

// BotAPIDeleteMessages implements Bot API deleteMessages: up to 100 ids, ids that
// do not exist are skipped (Client.cpp check_messages with allow_empty=true),
// and nothing is deleted when any found message may not be deleted.
func (r *Router) BotAPIDeleteMessages(ctx context.Context, botID, chatID int64, messageIDs []int) (bool, error) {
	if len(messageIDs) > botAPIMaxDeleteMessageIDs {
		return false, errors.New(botAPIErrMessageIDsInvalid)
	}
	for _, id := range messageIDs {
		if id <= 0 || id > domain.MaxMessageBoxID {
			return false, errors.New(botAPIErrMessageIDsInvalid)
		}
	}
	return r.botAPIDeleteMessages(ctx, botID, chatID, messageIDs, true)
}

func (r *Router) botAPIDeleteMessages(ctx context.Context, botID, chatID int64, messageIDs []int, allowMissing bool) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return false, errors.New("CHAT_ID_INVALID")
	}
	ids := uniqueBotAPIMessageIDs(messageIDs)
	if len(ids) == 0 {
		return true, nil
	}
	if peer.Type == domain.PeerTypeChannel {
		return r.botAPIDeleteChannelMessages(ctx, botID, peer.ID, ids, allowMissing)
	}
	return r.botAPIDeletePrivateMessages(ctx, botID, peer, ids, allowMissing)
}

func uniqueBotAPIMessageIDs(ids []int) []int {
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (r *Router) botAPIDeleteTooOld(date int) bool {
	return date > 0 && r.clock.Now().Sub(time.Unix(int64(date), 0)) > botAPIDeleteMessageWindow
}

func (r *Router) botAPIDeletePrivateMessages(ctx context.Context, botID int64, peer domain.Peer, ids []int, allowMissing bool) (bool, error) {
	if r.deps.Messages == nil {
		return false, errors.New("BOT_INVALID")
	}
	list, err := r.deps.Messages.GetMessages(ctx, botID, ids)
	if err != nil {
		return false, err
	}
	byID := make(map[int]domain.Message, len(list.Messages))
	for _, msg := range list.Messages {
		// Private message ids are per-box: an id that belongs to another chat
		// of the bot is "not found" here, never deleted by accident.
		if msg.Peer == peer {
			byID[msg.ID] = msg
		}
	}
	found := make([]int, 0, len(ids))
	for _, id := range ids {
		msg, ok := byID[id]
		if !ok {
			if !allowMissing {
				return false, errors.New("MESSAGE_ID_INVALID")
			}
			continue
		}
		if r.botAPIDeleteTooOld(msg.Date) {
			return false, errors.New(botAPIErrDeleteForbidden)
		}
		found = append(found, id)
	}
	if len(found) == 0 {
		return true, nil
	}
	if _, err := r.deps.Messages.DeleteMessages(ctx, botID, domain.DeleteMessagesRequest{
		OwnerUserID: botID,
		IDs:         found,
		Revoke:      true,
		Date:        int(r.clock.Now().Unix()),
	}); err != nil {
		return false, err
	}
	return true, nil
}

func (r *Router) botAPIDeleteChannelMessages(ctx context.Context, botID, channelID int64, ids []int, allowMissing bool) (bool, error) {
	if r.deps.Channels == nil {
		return false, errors.New("CHAT_ID_INVALID")
	}
	history, err := r.deps.Channels.GetMessages(ctx, botID, channelID, ids)
	if err != nil {
		if mapped, ok := r.botAPIChannelAccessErr(ctx, channelID, err); ok {
			return false, mapped
		}
		return false, channelDeleteErr(err)
	}
	byID := make(map[int]domain.ChannelMessage, len(history.Messages))
	for _, msg := range history.Messages {
		if msg.ChannelID == 0 || msg.ChannelID == channelID {
			byID[msg.ID] = msg
		}
	}
	found := make([]int, 0, len(ids))
	foreign := false
	for _, id := range ids {
		msg, ok := byID[id]
		if !ok {
			if !allowMissing {
				return false, errors.New("MESSAGE_ID_INVALID")
			}
			continue
		}
		// The chat creation (and forum topic creation) service messages can
		// never be deleted; the store would skip them silently.
		if id <= 1 || (msg.Action != nil && (msg.Action.Type == domain.ChannelActionCreate || msg.Action.Type == domain.ChannelActionTopicCreate)) {
			return false, errors.New(botAPIErrDeleteForbidden)
		}
		if r.botAPIDeleteTooOld(msg.Date) {
			return false, errors.New(botAPIErrDeleteForbidden)
		}
		if msg.SenderUserID != botID {
			foreign = true
		}
		found = append(found, id)
	}
	if len(found) == 0 {
		return true, nil
	}
	// Other people's messages need the creator role or can_delete_messages.
	// Checked here for the whole batch first, so a refused batch deletes
	// nothing whatever the store does; the store checks again.
	if foreign {
		view, err := r.deps.Channels.GetChannel(ctx, botID, channelID)
		if err != nil {
			if mapped, ok := r.botAPIChannelAccessErr(ctx, channelID, err); ok {
				return false, mapped
			}
			return false, channelDeleteErr(err)
		}
		self := view.Self
		if view.Forbidden || !(self.Role == domain.ChannelRoleCreator || (self.Role == domain.ChannelRoleAdmin && self.AdminRights.DeleteMessages)) {
			return false, errors.New(botAPIErrDeleteForbidden)
		}
	}
	res, err := r.deps.Channels.DeleteMessages(ctx, botID, domain.DeleteChannelMessagesRequest{
		UserID:    botID,
		ChannelID: channelID,
		IDs:       found,
		Date:      int(r.clock.Now().Unix()),
	})
	if err != nil {
		if mapped, ok := r.botAPIChannelAccessErr(ctx, channelID, err); ok {
			return false, mapped
		}
		return false, channelDeleteErr(err)
	}
	if res.Event.Pts != 0 {
		// Same fan-out as channels.deleteMessages.
		r.enqueueChannelFanout(ctx, channelFanoutMessageBox, botID, res.Channel.ID, res.Event.Pts, res.Recipients, func(_ context.Context, viewerUserID int64) *tg.Updates {
			return r.channelDeleteMessagesUpdates(viewerUserID, res.Channel, res.Event)
		})
		for _, cascade := range res.DiscussionDeletes {
			cascade := cascade
			r.enqueueChannelFanout(ctx, channelFanoutMessageBox, botID, cascade.Channel.ID, cascade.Event.Pts, cascade.Recipients, func(_ context.Context, viewerUserID int64) *tg.Updates {
				return r.channelDeleteMessagesUpdates(viewerUserID, cascade.Channel, cascade.Event)
			})
		}
	}
	return true, nil
}

// botAPIEditChannelMessageText is the supergroup/channel branch of
// editMessageText: the same durable channel edit path the rich and caption
// edits use. The store allows only the bot's own messages (or posts it may
// edit as an admin), like Telegram.
func (r *Router) botAPIEditChannelMessageText(ctx context.Context, botID, channelID int64, messageID int, text string, entities []domain.MessageEntity, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	if r.deps.Channels == nil {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	res, err := r.deps.Channels.EditMessage(ctx, botID, domain.EditChannelMessageRequest{
		UserID: botID, ChannelID: channelID, ID: messageID,
		Message: text, Entities: append([]domain.MessageEntity(nil), entities...),
		SetReplyMarkup: setReplyMarkup, ReplyMarkup: replyMarkup,
		// A plain-text edit replaces a previous rich payload, as in the
		// private branch.
		SetRichMessage: true,
		EditDate:       int(r.clock.Now().Unix()),
	})
	if err != nil {
		return domain.Message{}, r.botAPIChannelEditErr(ctx, channelID, err)
	}
	r.enqueueChannelEditMessageFanout(ctx, botID, res)
	return botAPIMessageFromChannel(botID, res.Message), nil
}

// botAPIChannelEditErr is channelEditErr with the Bot API membership errors
// (kicked / not a member / chat not found) of botAPIChannelAccessErr first.
func (r *Router) botAPIChannelEditErr(ctx context.Context, channelID int64, err error) error {
	if mapped, ok := r.botAPIChannelAccessErr(ctx, channelID, err); ok {
		return mapped
	}
	return channelEditErr(err)
}

// BotAPIEditInlineMessageCaption implements editMessageCaption for an
// inline_message_id, through messages.editInlineBotMessage like
// BotAPIEditInlineMessageText. Only media messages have a caption.
func (r *Router) BotAPIEditInlineMessageCaption(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, caption string, entities []domain.MessageEntity, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (bool, error) {
	if r == nil || botID == 0 || !r.userIsBot(ctx, botID) {
		return false, errors.New("BOT_INVALID")
	}
	if len([]rune(caption)) > domain.BotCaptionLengthLimit() {
		return false, errors.New("MESSAGE_TOO_LONG")
	}
	if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
		return false, replyMarkupErr(err)
	}
	media, err := r.botAPIInlineMessageMedia(ctx, botID, inlineMessageID)
	if err != nil {
		return false, err
	}
	if !(botAPIStoredMessage{media: media}).captionable() {
		return false, errors.New("MESSAGE_HAS_NO_CAPTION")
	}
	if setReplyMarkup {
		if err := r.prepareTelegramLoginMarkup(ctx, botID, replyMarkup); err != nil {
			return false, replyMarkupErr(err)
		}
	}
	req := &tg.MessagesEditInlineBotMessageRequest{ID: tgInputBotInlineMessageID(inlineMessageID)}
	req.SetMessage(caption)
	entities, err = r.gateCustomEmojiDomainEntities(ctx, botID, domain.Peer{}, r.augmentBotAPIAutoEntities(caption, entities))
	if err != nil {
		return false, err
	}
	if len(entities) > 0 {
		req.SetEntities(tgMessageEntities(entities))
	}
	if setReplyMarkup {
		req.SetReplyMarkup(botAPIInlineEditMarkup(replyMarkup))
	}
	return r.onMessagesEditInlineBotMessage(WithUserID(ctx, botID), req)
}

// BotAPIEditInlineMessageReplyMarkup implements editMessageReplyMarkup for an
// inline_message_id: only the keyboard changes; nil removes it.
func (r *Router) BotAPIEditInlineMessageReplyMarkup(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, replyMarkup *domain.MessageReplyMarkup) (bool, error) {
	if r == nil || botID == 0 || !r.userIsBot(ctx, botID) {
		return false, errors.New("BOT_INVALID")
	}
	if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
		return false, replyMarkupErr(err)
	}
	if err := r.prepareTelegramLoginMarkup(ctx, botID, replyMarkup); err != nil {
		return false, replyMarkupErr(err)
	}
	req := &tg.MessagesEditInlineBotMessageRequest{ID: tgInputBotInlineMessageID(inlineMessageID)}
	req.SetReplyMarkup(botAPIInlineEditMarkup(replyMarkup))
	return r.onMessagesEditInlineBotMessage(WithUserID(ctx, botID), req)
}

func botAPIInlineEditMarkup(replyMarkup *domain.MessageReplyMarkup) tg.ReplyMarkupClass {
	wire := tgReplyMarkup(replyMarkup)
	if wire == nil {
		return &tg.ReplyInlineMarkup{}
	}
	return wire
}

// botAPIInlineMessageMedia loads the media of the message behind an inline
// message id, private or channel, so caption edits can be refused on text.
func (r *Router) botAPIInlineMessageMedia(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID) (*domain.MessageMedia, error) {
	wire := tgInputBotInlineMessageID(inlineMessageID)
	target, found, err := r.privateMessageFromInlineID(ctx, botID, wire)
	if err != nil {
		return nil, err
	}
	if found {
		return target.Media, nil
	}
	_, channelTarget, found, err := r.channelMessageFromInlineID(ctx, botID, wire)
	if err != nil {
		return nil, err
	}
	if found {
		return channelTarget.Media, nil
	}
	return nil, errors.New("MESSAGE_ID_INVALID")
}
