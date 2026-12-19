package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// wave3-small: the General topic's title and state are stored.
func TestGeneralForumTopicStatePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 152, Phone: "+1888" + suffix + "01", FirstName: "ForumOwner"})
	if err != nil {
		t.Fatal(err)
	}
	var channelID int64
	t.Cleanup(func() {
		if channelID != 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", owner.ID)
	})
	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{CreatorUserID: owner.ID, Title: "Forum " + suffix, Megagroup: true, Forum: true, Date: 1700000700})
	if err != nil {
		t.Fatal(err)
	}
	channelID = created.Channel.ID
	g, err := channels.GeneralForumTopic(ctx, owner.ID, channelID)
	if err != nil || g.Title != "General" || g.Closed || g.Hidden {
		t.Fatalf("default General = %+v, %v", g, err)
	}
	yes := true
	title := "Lobby"
	res, err := channels.EditForumTopic(ctx, domain.EditChannelForumTopicRequest{UserID: owner.ID, ChannelID: channelID, TopicID: 1, Title: &title, Date: 1700000701})
	if err != nil || res.Topic.Title != "Lobby" || res.Message.Action == nil || res.Message.Action.Title != "Lobby" || res.Message.ReplyTo != nil {
		t.Fatalf("edit = %+v, %v", res, err)
	}
	res, err = channels.EditForumTopic(ctx, domain.EditChannelForumTopicRequest{UserID: owner.ID, ChannelID: channelID, TopicID: 1, Hidden: &yes, Date: 1700000702})
	if err != nil || !res.Topic.Hidden || !res.Topic.Closed || res.Topic.Title != "Lobby" {
		t.Fatalf("hide = %+v, %v", res.Topic, err)
	}
	g, err = channels.GeneralForumTopic(ctx, owner.ID, channelID)
	if err != nil || g.Title != "Lobby" || !g.Closed || !g.Hidden {
		t.Fatalf("stored General = %+v, %v", g, err)
	}
}
