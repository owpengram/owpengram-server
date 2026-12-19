package postgres

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

// wave4-misc: a closed topic, General included, refuses messages from members
// that cannot manage topics with ErrForumTopicClosed; the creator still
// posts.
func TestChannelStoreClosedTopicRefusesMembers(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner := createTestUser(t, ctx, users, "+1776"+suffix+"01", "ClosedOwner", "")
	member := createTestUser(t, ctx, users, "+1776"+suffix+"02", "ClosedMember", "")
	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID, Title: "Closed " + suffix, Megagroup: true, Forum: true,
		MemberUserIDs: []int64{member.ID}, Date: 1700002000,
	})
	if err != nil {
		t.Fatalf("create forum: %v", err)
	}
	channelID := created.Channel.ID
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1::bigint[])", []int64{owner.ID, member.ID})
	})
	if _, err := channels.EditChannelDefaultBannedRights(ctx, domain.EditChannelDefaultBannedRightsRequest{
		UserID: owner.ID, ChannelID: channelID, Date: 1700002001,
		BannedRights: domain.ChannelBannedRights{PinMessages: true, ManageTopics: true},
	}); err != nil {
		t.Fatalf("default rights: %v", err)
	}
	topic, err := channels.CreateForumTopic(ctx, domain.CreateChannelForumTopicRequest{
		UserID: owner.ID, ChannelID: channelID, Title: "Topic " + suffix, RandomID: 7001, Date: 1700002002,
	})
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	closeTopic := func(id int, closed bool) {
		t.Helper()
		if _, err := channels.EditForumTopic(ctx, domain.EditChannelForumTopicRequest{
			UserID: owner.ID, ChannelID: channelID, TopicID: id, Closed: &closed, Date: 1700002003,
		}); err != nil {
			t.Fatalf("close topic %d=%v: %v", id, closed, err)
		}
	}
	randomID := int64(7100)
	send := func(userID int64, topicID int) error {
		randomID++
		req := domain.SendChannelMessageRequest{UserID: userID, ChannelID: channelID, RandomID: randomID, Message: "hi", Date: 1700002010}
		if topicID != 0 {
			req.ReplyTo = &domain.MessageReply{MessageID: topicID, TopMessageID: topicID, ForumTopic: true}
		}
		_, err := channels.SendChannelMessage(ctx, req)
		return err
	}
	closeTopic(topic.Topic.TopicID, true)
	if err := send(member.ID, topic.Topic.TopicID); !errors.Is(err, domain.ErrForumTopicClosed) {
		t.Fatalf("member into closed topic: %v", err)
	}
	if err := send(owner.ID, topic.Topic.TopicID); err != nil {
		t.Fatalf("owner into closed topic: %v", err)
	}
	closeTopic(domain.ForumGeneralTopicID, true)
	if err := send(member.ID, 0); !errors.Is(err, domain.ErrForumTopicClosed) {
		t.Fatalf("member into closed General: %v", err)
	}
	if err := send(owner.ID, 0); err != nil {
		t.Fatalf("owner into closed General: %v", err)
	}
	closeTopic(domain.ForumGeneralTopicID, false)
	if err := send(member.ID, 0); err != nil {
		t.Fatalf("member into reopened General: %v", err)
	}
}
