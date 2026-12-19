package rpc

import (
	"errors"
	"strings"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// wave4-misc: a closed forum topic (General included) refuses messages from
// members who cannot manage topics with TOPIC_CLOSED, for bots and for users;
// the topic creator and admins with can_manage_topics still post.
func TestClosedForumTopicRefusesNonAdmins(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	chatID := f.chatID()
	if _, err := f.channels.SetForum(f.ctx, f.owner.ID, f.channel.ID, true, false, false); err != nil {
		t.Fatalf("enable forum: %v", err)
	}
	member := f.addMember(t, "15550004201")
	// Members may neither pin nor manage topics (Telegram's defaults for
	// public groups); otherwise every member could post into closed topics.
	if _, err := f.channels.EditDefaultBannedRights(f.ctx, f.owner.ID, domain.EditChannelDefaultBannedRightsRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID,
		BannedRights: domain.ChannelBannedRights{PinMessages: true, ManageTopics: true},
	}); err != nil {
		t.Fatalf("default rights: %v", err)
	}
	created, err := f.channels.CreateForumTopic(f.ctx, f.owner.ID, domain.CreateChannelForumTopicRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, Title: "Rules", RandomID: 42001, Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	topicID := created.Topic.TopicID
	closeTopic := func(id int, closed bool) {
		t.Helper()
		if _, err := f.channels.EditForumTopic(f.ctx, f.owner.ID, domain.EditChannelForumTopicRequest{
			UserID: f.owner.ID, ChannelID: f.channel.ID, TopicID: id, Closed: &closed, Date: int(time.Now().Unix()),
		}); err != nil {
			t.Fatalf("close topic %d=%v: %v", id, closed, err)
		}
	}
	closeTopic(topicID, true)

	// The bot is a plain member.
	_, err = f.router.BotAPISendMessage(f.ctx, f.bot.ID, chatID, "hi", nil, nil, domain.BotAPISendOptions{TopMessageID: topicID})
	wantBotAPIText(t, "bot into a closed topic", err, "TOPIC_CLOSED")

	// A user client gets the MTProto error.
	userSend := func(userID int64, reply *domain.MessageReply) error {
		_, err := f.channels.SendMessage(f.ctx, userID, domain.SendChannelMessageRequest{
			UserID: userID, ChannelID: f.channel.ID, Message: "hello", ReplyTo: reply, Date: int(time.Now().Unix()),
		})
		return err
	}
	err = userSend(member.ID, &domain.MessageReply{TopMessageID: topicID})
	if !errors.Is(err, domain.ErrForumTopicClosed) {
		t.Fatalf("member into closed topic: %v", err)
	}
	if mapped := channelInvalidErr(err); mapped == nil || !strings.Contains(mapped.Error(), "TOPIC_CLOSED") {
		t.Fatalf("mtproto error = %v", mapped)
	}
	// The owner may post.
	if err := userSend(f.owner.ID, &domain.MessageReply{TopMessageID: topicID}); err != nil {
		t.Fatalf("owner into closed topic: %v", err)
	}

	// A closed General topic refuses plain messages too.
	closeTopic(domain.ForumGeneralTopicID, true)
	_, err = f.router.BotAPISendMessage(f.ctx, f.bot.ID, chatID, "hi", nil, nil, domain.BotAPISendOptions{})
	wantBotAPIText(t, "bot into closed General", err, "TOPIC_CLOSED")
	if err := userSend(member.ID, nil); !errors.Is(err, domain.ErrForumTopicClosed) {
		t.Fatalf("member into closed General: %v", err)
	}
	if err := userSend(f.owner.ID, nil); err != nil {
		t.Fatalf("owner into closed General: %v", err)
	}

	// can_manage_topics lifts both.
	f.promoteBot(t, domain.ChannelAdminRights{ManageTopics: true})
	if _, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, chatID, "hi", nil, nil, domain.BotAPISendOptions{TopMessageID: topicID}); err != nil {
		t.Fatalf("admin bot into closed topic: %v", err)
	}
	if _, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, chatID, "hi", nil, nil, domain.BotAPISendOptions{}); err != nil {
		t.Fatalf("admin bot into closed General: %v", err)
	}

	// Reopened topics take everyone's messages again.
	closeTopic(topicID, false)
	closeTopic(domain.ForumGeneralTopicID, false)
	if err := userSend(member.ID, &domain.MessageReply{TopMessageID: topicID}); err != nil {
		t.Fatalf("member into reopened topic: %v", err)
	}
	if err := userSend(member.ID, nil); err != nil {
		t.Fatalf("member into reopened General: %v", err)
	}
}
