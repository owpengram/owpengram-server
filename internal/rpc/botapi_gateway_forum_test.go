package rpc

import (
	"strings"
	"testing"
	"time"

	"telesrv/internal/domain"
)

func wantBotAPIText(t *testing.T, what string, err error, text string) {
	t.Helper()
	if err == nil || !strings.EqualFold(err.Error(), text) {
		t.Fatalf("%s: err = %v, want %q", what, err, text)
	}
}

// wave2-profile: Bot API forum topic methods need a forum supergroup and the
// can_manage_topics / can_delete_messages / can_pin_messages rights.
func TestBotAPIForumTopics(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	chatID := -botAPIChannelChatIDBase - f.channel.ID

	_, err := f.router.BotAPICreateForumTopic(f.ctx, f.bot.ID, chatID, "Ideas", 0, 0)
	wantBotAPIText(t, "create in a non-forum", err, "The chat is not a forum")

	if _, err := f.channels.SetForum(f.ctx, f.owner.ID, f.channel.ID, true, false, false); err != nil {
		t.Fatalf("enable forum: %v", err)
	}
	_, err = f.router.BotAPICreateForumTopic(f.ctx, f.bot.ID, chatID, "Ideas", 0, 0)
	wantBotAPIText(t, "create without rights", err, "Not enough rights to create a topic")
	ownerTopic, err := f.channels.CreateForumTopic(f.ctx, f.owner.ID, domain.CreateChannelForumTopicRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, Title: "Owner's", RandomID: 91000, Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("owner topic: %v", err)
	}
	_, err = f.router.BotAPIEditForumTopic(f.ctx, f.bot.ID, chatID, ownerTopic.Topic.TopicID, domain.EditChannelForumTopicRequest{Closed: botAPIForumBool(true)})
	wantBotAPIText(t, "close a foreign topic without rights", err, "Not enough rights to close or open the topic")

	if _, err := f.channels.EditAdmin(f.ctx, f.owner.ID, domain.EditChannelAdminRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, MemberID: f.bot.ID,
		AdminRights: domain.ChannelAdminRights{ManageTopics: true}, Date: 60,
	}); err != nil {
		t.Fatalf("promote bot: %v", err)
	}
	_, err = f.router.BotAPICreateForumTopic(f.ctx, f.bot.ID, chatID, "Ideas", 0x123456, 0)
	wantBotAPIText(t, "bad color", err, "Invalid icon color specified")
	_, err = f.router.BotAPICreateForumTopic(f.ctx, f.bot.ID, chatID, "   ", 0, 0)
	wantBotAPIText(t, "empty name", err, "Name must be non-empty")

	topic, err := f.router.BotAPICreateForumTopic(f.ctx, f.bot.ID, chatID, "Ideas", 0xFFD67E, 0)
	if err != nil || topic.TopicID <= 1 || topic.Title != "Ideas" || topic.IconColor != 0xFFD67E {
		t.Fatalf("create = %+v,%v", topic, err)
	}
	title := "Ideas v2"
	if ok, err := f.router.BotAPIEditForumTopic(f.ctx, f.bot.ID, chatID, topic.TopicID, domain.EditChannelForumTopicRequest{Title: &title}); err != nil || !ok {
		t.Fatalf("edit = %v,%v", ok, err)
	}
	if ok, err := f.router.BotAPIEditForumTopic(f.ctx, f.bot.ID, chatID, topic.TopicID, domain.EditChannelForumTopicRequest{Closed: botAPIForumBool(true)}); err != nil || !ok {
		t.Fatalf("close = %v,%v", ok, err)
	}
	// Closing again changes nothing; TDLib treats TOPIC_NOT_MODIFIED as success.
	if ok, err := f.router.BotAPIEditForumTopic(f.ctx, f.bot.ID, chatID, topic.TopicID, domain.EditChannelForumTopicRequest{Closed: botAPIForumBool(true)}); err != nil || !ok {
		t.Fatalf("close again = %v, %v", ok, err)
	}
	// With can_manage_topics the bot may close other members' topics too.
	if ok, err := f.router.BotAPIEditForumTopic(f.ctx, f.bot.ID, chatID, ownerTopic.Topic.TopicID, domain.EditChannelForumTopicRequest{Closed: botAPIForumBool(true)}); err != nil || !ok {
		t.Fatalf("close foreign topic = %v,%v", ok, err)
	}
	// The General topic has no stored state to edit.
	_, err = f.router.BotAPIEditForumTopic(f.ctx, f.bot.ID, chatID, domain.ForumGeneralTopicID, domain.EditChannelForumTopicRequest{Closed: botAPIForumBool(true)})
	wantBotAPIText(t, "edit General", err, "message thread not found")
	_, err = f.router.BotAPIEditForumTopic(f.ctx, f.bot.ID, chatID, 99999, domain.EditChannelForumTopicRequest{Closed: botAPIForumBool(false)})
	wantBotAPIText(t, "missing topic", err, "message thread not found")

	// Unpin and delete need their own rights.
	_, err = f.router.BotAPIUnpinAllForumTopicMessages(f.ctx, f.bot.ID, chatID, topic.TopicID)
	wantBotAPIText(t, "unpin without right", err, "Not enough rights to unpin messages")
	_, err = f.router.BotAPIDeleteForumTopic(f.ctx, f.bot.ID, chatID, topic.TopicID)
	wantBotAPIText(t, "delete without right", err, "Not enough rights to delete the topic")
	_, err = f.router.BotAPIDeleteForumTopic(f.ctx, f.bot.ID, chatID, domain.ForumGeneralTopicID)
	wantBotAPIText(t, "delete General", err, "The General topic can't be deleted")

	if _, err := f.channels.EditAdmin(f.ctx, f.owner.ID, domain.EditChannelAdminRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, MemberID: f.bot.ID,
		AdminRights: domain.ChannelAdminRights{ManageTopics: true, PinMessages: true, DeleteMessages: true}, Date: 70,
	}); err != nil {
		t.Fatalf("promote bot: %v", err)
	}
	// One pinned message in the topic, one in General: only the topic's goes.
	inTopic, err := f.channels.SendMessage(f.ctx, f.owner.ID, domain.SendChannelMessageRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, RandomID: 91001, Message: "topic pin", Date: int(time.Now().Unix()),
		ReplyTo: &domain.MessageReply{MessageID: topic.TopicID, TopMessageID: topic.TopicID, ForumTopic: true},
	})
	if err != nil {
		t.Fatalf("send in topic: %v", err)
	}
	inGeneral, err := f.channels.SendMessage(f.ctx, f.owner.ID, domain.SendChannelMessageRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, RandomID: 91002, Message: "general pin", Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("send in general: %v", err)
	}
	for _, id := range []int{inTopic.Message.ID, inGeneral.Message.ID} {
		if _, err := f.channels.UpdatePinnedMessage(f.ctx, f.owner.ID, domain.UpdateChannelPinnedMessageRequest{
			UserID: f.owner.ID, ChannelID: f.channel.ID, MessageID: id, Pinned: true, Date: int(time.Now().Unix()),
		}); err != nil {
			t.Fatalf("pin %d: %v", id, err)
		}
	}
	if ok, err := f.router.BotAPIUnpinAllForumTopicMessages(f.ctx, f.bot.ID, chatID, topic.TopicID); err != nil || !ok {
		t.Fatalf("unpin all topic = %v,%v", ok, err)
	}
	pinned, err := f.channels.GetHistory(f.ctx, f.owner.ID, domain.ChannelHistoryFilter{ChannelID: f.channel.ID, PinnedOnly: true, Limit: 10})
	if err != nil || len(pinned.Messages) != 1 || pinned.Messages[0].ID != inGeneral.Message.ID {
		t.Fatalf("pinned after topic unpin = %+v,%v", pinned.Messages, err)
	}
	if ok, err := f.router.BotAPIUnpinAllForumTopicMessages(f.ctx, f.bot.ID, chatID, domain.ForumGeneralTopicID); err != nil || !ok {
		t.Fatalf("unpin all General = %v,%v", ok, err)
	}
	pinned, err = f.channels.GetHistory(f.ctx, f.owner.ID, domain.ChannelHistoryFilter{ChannelID: f.channel.ID, PinnedOnly: true, Limit: 10})
	if err != nil || len(pinned.Messages) != 0 {
		t.Fatalf("pinned after General unpin = %+v,%v", pinned.Messages, err)
	}

	if ok, err := f.router.BotAPIDeleteForumTopic(f.ctx, f.bot.ID, chatID, topic.TopicID); err != nil || !ok {
		t.Fatalf("delete = %v,%v", ok, err)
	}
	left, err := f.channels.GetMessages(f.ctx, f.owner.ID, f.channel.ID, []int{inTopic.Message.ID, topic.TopicID})
	if err != nil || len(left.Messages) != 0 {
		t.Fatalf("topic messages after delete = %+v,%v", left.Messages, err)
	}
}

// A bot that is not in the forum learns nothing about it.
func TestBotAPIForumTopicsNonMember(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	chatID := -botAPIChannelChatIDBase - f.channel.ID
	if _, err := f.channels.SetForum(f.ctx, f.owner.ID, f.channel.ID, true, false, false); err != nil {
		t.Fatalf("enable forum: %v", err)
	}
	if _, err := f.channels.LeaveChannel(f.ctx, f.bot.ID, f.channel.ID, 50); err != nil {
		t.Fatalf("bot leaves: %v", err)
	}
	_, err := f.router.BotAPICreateForumTopic(f.ctx, f.bot.ID, chatID, "x", 0, 0)
	// A private group the bot left is "chat not found", like any unknown chat.
	wantBotAPIErr(t, "create after leaving", err, "CHAT_ID_INVALID")
}

func botAPIForumBool(v bool) *bool { return &v }
