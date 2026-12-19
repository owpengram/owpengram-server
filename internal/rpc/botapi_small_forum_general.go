package rpc

import (
	"context"
	"errors"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// BotAPIEditGeneralForumTopic implements editGeneralForumTopic and
// close/reopen/hide/unhideGeneralForumTopic (wave3-small). They need
// can_manage_topics, as in TDLib (ForumTopicManager edit_forum_topic and
// toggle_forum_topic_is_closed/is_hidden), and an edit that changes nothing
// answers true: TDLib treats TOPIC_NOT_MODIFIED as success.
func (r *Router) BotAPIEditGeneralForumTopic(ctx context.Context, botID, chatID int64, edit domain.EditChannelForumTopicRequest) (bool, error) {
	denied := "Not enough rights to edit the topic"
	if edit.Closed != nil || edit.Hidden != nil {
		denied = "Not enough rights to close or open the topic"
	}
	view, err := r.botAPIForumChannel(ctx, botID, chatID, botAPIForumManageTopics, denied, false)
	if err != nil {
		return false, err
	}
	if edit.Title != nil {
		name, err := botAPIForumTopicName(*edit.Title, domain.MaxChannelForumTopicTitleLength)
		if err != nil {
			return false, err
		}
		edit.Title = &name
	}
	edit.IconEmojiID = nil
	edit.UserID = botID
	edit.ChannelID = view.Channel.ID
	edit.TopicID = domain.ForumGeneralTopicID
	edit.Date = int(r.clock.Now().Unix())
	res, err := r.deps.Channels.EditForumTopic(ctx, botID, edit)
	if errors.Is(err, domain.ErrChannelNotModified) {
		return true, nil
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
