package rpc

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// Bot API wave 2 "profile": forum topic methods (createForumTopic,
// editForumTopic, close/reopen/deleteForumTopic, unpinAllForumTopicMessages
// and the General topic variants). They run the same channel store calls and
// fan-out as the MTProto messages.*ForumTopic handlers, with the rights the
// Bot API asks of a bot checked first (TDLib's own checks and texts).

// botAPITextError is a Bot API error whose description is a human text
// ("Bad Request: not enough rights to create a topic").
type botAPITextError string

func (e botAPITextError) Error() string             { return string(e) }
func (e botAPITextError) BotAPIErrorMarker() string { return string(e) }

// Telegram forum topic icon colors (Bot API createForumTopic icon_color).
var botAPIForumTopicIconColors = map[int]bool{
	0x6FB9F0: true, 0xFFD67E: true, 0xCB86DB: true, 0x8EEE98: true, 0xFF93B2: true, 0xFB6F5F: true,
}

// botAPIForumRight names the admin right a forum action needs.
type botAPIForumRight int

const (
	botAPIForumManageTopics botAPIForumRight = iota
	botAPIForumDeleteMessages
	botAPIForumPinMessages
)

// botAPIForumChannel resolves a Bot API chat id to a forum supergroup the bot
// is a member of and checks the admin right the action needs. denied is the
// text Telegram answers without the right.
func (r *Router) botAPIForumChannel(ctx context.Context, botID, chatID int64, right botAPIForumRight, denied string, allowTopicCreator bool) (domain.ChannelView, error) {
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok || peer.Type != domain.PeerTypeChannel || r.deps.Channels == nil {
		return domain.ChannelView{}, errors.New("CHAT_ID_INVALID")
	}
	view, err := r.deps.Channels.GetChannel(ctx, botID, peer.ID)
	if err != nil {
		if mapped, ok := r.botAPIChannelAccessErr(ctx, peer.ID, err); ok {
			return domain.ChannelView{}, mapped
		}
		return domain.ChannelView{}, errors.New("CHAT_ID_INVALID")
	}
	if view.Forbidden || view.Channel.Deleted {
		return domain.ChannelView{}, errors.New("CHAT_ID_INVALID")
	}
	if !view.Channel.Megagroup || !view.Channel.Forum {
		return domain.ChannelView{}, botAPITextError("The chat is not a forum")
	}
	self := view.Self
	if self.Role == domain.ChannelRoleCreator || allowTopicCreator {
		return view, nil
	}
	allowed := false
	if self.Role == domain.ChannelRoleAdmin {
		switch right {
		case botAPIForumManageTopics:
			allowed = self.AdminRights.ManageTopics
		case botAPIForumDeleteMessages:
			allowed = self.AdminRights.DeleteMessages
		case botAPIForumPinMessages:
			allowed = self.AdminRights.PinMessages
		}
	}
	if !allowed {
		return domain.ChannelView{}, botAPITextError(denied)
	}
	return view, nil
}

// botAPIForumErr maps a store failure of a forum action.
func (r *Router) botAPIForumErr(ctx context.Context, channelID int64, err error, denied string) error {
	if mapped, ok := r.botAPIChannelAccessErr(ctx, channelID, err); ok {
		return mapped
	}
	switch {
	case errors.Is(err, domain.ErrChannelForumMissing):
		return botAPITextError("The chat is not a forum")
	case errors.Is(err, domain.ErrMessageIDInvalid):
		return botAPITextError("message thread not found")
	case errors.Is(err, domain.ErrChannelAdminRequired):
		return botAPITextError(denied)
	case errors.Is(err, domain.ErrChannelNotModified):
		return errors.New("TOPIC_NOT_MODIFIED")
	}
	return err
}

// botAPIForumTopicName cleans a topic name as TDLib's create/edit_forum_topic
// do (wave3-small): an empty name is refused, a long one is cut to maxLen.
func botAPIForumTopicName(name string, maxLen int) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", botAPITextError("Name must be non-empty")
	}
	if utf8.RuneCountInString(name) > maxLen {
		name = strings.TrimSpace(string([]rune(name)[:maxLen]))
	}
	return name, nil
}

// BotAPICreateForumTopic implements createForumTopic. iconColor 0 means the
// default (the first Telegram color).
func (r *Router) BotAPICreateForumTopic(ctx context.Context, botID, chatID int64, name string, iconColor int, iconEmojiID int64) (domain.ChannelForumTopic, error) {
	const denied = "Not enough rights to create a topic"
	view, err := r.botAPIForumChannel(ctx, botID, chatID, botAPIForumManageTopics, denied, false)
	if err != nil {
		return domain.ChannelForumTopic{}, err
	}
	name, err = botAPIForumTopicName(name, domain.MaxChannelForumTopicTitleLength)
	if err != nil {
		return domain.ChannelForumTopic{}, err
	}
	if iconColor == 0 {
		iconColor = 0x6FB9F0
	}
	if !botAPIForumTopicIconColors[iconColor] {
		return domain.ChannelForumTopic{}, botAPITextError("Invalid icon color specified")
	}
	res, err := r.deps.Channels.CreateForumTopic(ctx, botID, domain.CreateChannelForumTopicRequest{
		UserID:      botID,
		ChannelID:   view.Channel.ID,
		Title:       name,
		IconColor:   iconColor,
		IconEmojiID: iconEmojiID,
		RandomID:    randomNonZeroInt64(),
		Date:        int(r.clock.Now().Unix()),
	})
	if err != nil {
		return domain.ChannelForumTopic{}, r.botAPIForumErr(ctx, view.Channel.ID, err, denied)
	}
	if !res.Duplicate {
		r.enqueueChannelMessageFanout(ctx, botID, domain.SendChannelMessageResult{
			Channel: res.Channel, Message: res.Message, Event: res.Event, Recipients: res.Recipients,
		}, nil)
	}
	return res.Topic, nil
}

// BotAPIEditForumTopic implements editForumTopic and close/reopenForumTopic:
// edit carries only the fields to change. A no-op edit answers true, as
// TDLib treats TOPIC_NOT_MODIFIED as success.
func (r *Router) BotAPIEditForumTopic(ctx context.Context, botID, chatID int64, topicID int, edit domain.EditChannelForumTopicRequest) (bool, error) {
	denied := "Not enough rights to edit the topic"
	if edit.Closed != nil {
		denied = "Not enough rights to close or open the topic"
	}
	// The General topic is virtual in the channel store: nothing to edit.
	if topicID <= domain.ForumGeneralTopicID || topicID > domain.MaxMessageBoxID {
		return false, botAPITextError("message thread not found")
	}
	// The topic creator may edit, close and reopen its own topic; any other
	// topic needs can_manage_topics (the store alone would also let a member
	// with the pin permission through).
	view, err := r.botAPIForumChannel(ctx, botID, chatID, botAPIForumManageTopics, denied, true)
	if err != nil {
		return false, err
	}
	list, err := r.deps.Channels.GetForumTopicsByID(ctx, botID, view.Channel.ID, []int{topicID})
	if err != nil {
		return false, r.botAPIForumErr(ctx, view.Channel.ID, err, denied)
	}
	var topic *domain.ChannelForumTopic
	for i := range list.Topics {
		if list.Topics[i].TopicID == topicID {
			topic = &list.Topics[i]
		}
	}
	if topic == nil {
		return false, botAPITextError("message thread not found")
	}
	self := view.Self
	if topic.CreatorUserID != botID && self.Role != domain.ChannelRoleCreator &&
		!(self.Role == domain.ChannelRoleAdmin && self.AdminRights.ManageTopics) {
		return false, botAPITextError(denied)
	}
	if edit.Title != nil {
		maxLen := domain.MaxChannelForumTopicTitleLength
		name, err := botAPIForumTopicName(*edit.Title, maxLen)
		if err != nil {
			return false, err
		}
		edit.Title = &name
	}
	edit.UserID = botID
	edit.ChannelID = view.Channel.ID
	edit.TopicID = topicID
	edit.Date = int(r.clock.Now().Unix())
	res, err := r.deps.Channels.EditForumTopic(ctx, botID, edit)
	if errors.Is(err, domain.ErrChannelNotModified) {
		return true, nil // wave3-small: TDLib treats TOPIC_NOT_MODIFIED as success
	}
	if err != nil {
		return false, r.botAPIForumErr(ctx, view.Channel.ID, err, denied)
	}
	sendRes := domain.SendChannelMessageResult{Channel: res.Channel, Message: res.Message, Event: res.Event, Recipients: res.Recipients}
	r.enqueueChannelMessageFanout(ctx, botID, sendRes, nil)
	r.pushChannelUpdates(ctx, botID, res.Channel.ID, res.Recipients, func(viewerUserID int64) *tg.Updates {
		return r.editForumTopicUpdates(viewerUserID, res.Channel, edit, res.Topic)
	})
	return true, nil
}

// botAPIMaxTopicDeletePages bounds one deleteForumTopic call; the store
// deletes a topic's history one page at a time (messages.deleteTopicHistory).
const botAPIMaxTopicDeletePages = 1000

// BotAPIDeleteForumTopic implements deleteForumTopic: the topic and all its
// messages. Needs can_delete_messages.
func (r *Router) BotAPIDeleteForumTopic(ctx context.Context, botID, chatID int64, topicID int) (bool, error) {
	const denied = "Not enough rights to delete the topic"
	if topicID <= 0 || topicID > domain.MaxMessageBoxID {
		return false, botAPITextError("message thread not found")
	}
	if topicID == domain.ForumGeneralTopicID {
		return false, botAPITextError("The General topic can't be deleted")
	}
	view, err := r.botAPIForumChannel(ctx, botID, chatID, botAPIForumDeleteMessages, denied, false)
	if err != nil {
		return false, err
	}
	for page := 0; page < botAPIMaxTopicDeletePages; page++ {
		res, err := r.deps.Channels.DeleteForumTopicHistory(ctx, botID, domain.DeleteChannelForumTopicHistoryRequest{
			UserID: botID, ChannelID: view.Channel.ID, TopicID: topicID, Date: int(r.clock.Now().Unix()),
		})
		if err != nil {
			if page > 0 && errors.Is(err, domain.ErrMessageIDInvalid) {
				break // the root went with the last page
			}
			return false, r.botAPIForumErr(ctx, view.Channel.ID, err, denied)
		}
		if res.Event.Pts != 0 {
			res := res
			r.enqueueChannelFanout(ctx, channelFanoutMessageBox, botID, res.Channel.ID, res.Event.Pts, res.Recipients, func(_ context.Context, viewerUserID int64) *tg.Updates {
				return r.channelDeleteMessagesUpdates(viewerUserID, res.Channel, res.Event)
			})
		}
		if res.Offset <= 0 || len(res.DeletedIDs) == 0 {
			break
		}
	}
	return true, nil
}

// botAPIMaxPinnedScan bounds how many pinned messages one unpin-all call
// reads.
const botAPIMaxPinnedScan = 1000

// BotAPIUnpinAllForumTopicMessages implements unpinAllForumTopicMessages and
// unpinAllGeneralForumTopicMessages (topicID 1): every pinned message of
// that topic is unpinned. Needs can_pin_messages.
func (r *Router) BotAPIUnpinAllForumTopicMessages(ctx context.Context, botID, chatID int64, topicID int) (bool, error) {
	const denied = "Not enough rights to unpin messages"
	if topicID <= 0 || topicID > domain.MaxMessageBoxID {
		return false, botAPITextError("message thread not found")
	}
	view, err := r.botAPIForumChannel(ctx, botID, chatID, botAPIForumPinMessages, denied, false)
	if err != nil {
		return false, err
	}
	history, err := r.deps.Channels.GetHistory(ctx, botID, domain.ChannelHistoryFilter{
		ChannelID: view.Channel.ID, PinnedOnly: true, Limit: botAPIMaxPinnedScan,
	})
	if err != nil {
		return false, r.botAPIForumErr(ctx, view.Channel.ID, err, denied)
	}
	for _, msg := range history.Messages {
		if botAPIChannelMessageTopic(msg) != topicID {
			continue
		}
		res, err := r.deps.Channels.UpdatePinnedMessage(ctx, botID, domain.UpdateChannelPinnedMessageRequest{
			UserID: botID, ChannelID: view.Channel.ID, MessageID: msg.ID, Pinned: false, Date: int(r.clock.Now().Unix()),
		})
		if err != nil {
			if errors.Is(err, domain.ErrChannelNotModified) {
				continue
			}
			return false, r.botAPIForumErr(ctx, view.Channel.ID, err, denied)
		}
		r.invalidateRPCProjectionForChannel(res.Channel.ID)
		r.enqueueChannelFanout(ctx, channelFanoutMessageBox, botID, res.Channel.ID, res.Event.Pts, res.Recipients, func(_ context.Context, viewerUserID int64) *tg.Updates {
			return r.channelPinnedUpdates(viewerUserID, res)
		})
	}
	return true, nil
}

// botAPIChannelMessageTopic is the forum topic a supergroup message belongs
// to: the topic root itself, the topic it replies into, or General.
func botAPIChannelMessageTopic(msg domain.ChannelMessage) int {
	if msg.Action != nil && msg.Action.Type == domain.ChannelActionTopicCreate {
		return msg.ID
	}
	if reply := msg.ReplyTo; reply != nil && reply.ForumTopic {
		if reply.TopMessageID > 0 {
			return reply.TopMessageID
		}
		if reply.MessageID > 0 {
			return reply.MessageID
		}
	}
	return domain.ForumGeneralTopicID
}
