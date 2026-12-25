package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// TestEditBroadcastPostMirrorsDiscussionCopyPostgres: an edit of a broadcast
// post is applied to the post's automatic copy in the linked discussion group
// (text, entities, edit date) with its own durable group event, and the copy's
// pending link preview is resolved together with the post's.
func TestEditBroadcastPostMirrorsDiscussionCopyPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 1771, Phone: "+1771" + suffix + "01", FirstName: "CopyEditOwner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	member, err := users.Create(ctx, domain.User{AccessHash: 1772, Phone: "+1772" + suffix + "02", FirstName: "CopyEditMember"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	// No row cache: without the NOTIFY listener a cached group row would keep
	// a stale pts and hide the copy edit from the difference below.
	channels := NewChannelStore(pool)
	var channelIDs []int64
	t.Cleanup(func() {
		if len(channelIDs) > 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = ANY($1::bigint[])", channelIDs)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1::bigint[])", []int64{owner.ID, member.ID})
	})
	broadcast, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID, Title: "Copy Edit Source " + suffix, Broadcast: true, Date: 1700017701,
	})
	if err != nil {
		t.Fatalf("create broadcast: %v", err)
	}
	channelIDs = append(channelIDs, broadcast.Channel.ID)
	group, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID, Title: "Copy Edit Group " + suffix, Megagroup: true, Date: 1700017702,
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	channelIDs = append(channelIDs, group.Channel.ID)
	if _, err := channels.SetDiscussionGroup(ctx, owner.ID, broadcast.Channel.ID, group.Channel.ID); err != nil {
		t.Fatalf("set discussion group: %v", err)
	}
	if _, err := channels.InviteToChannel(ctx, group.Channel.ID, owner.ID, []int64{member.ID}, 1700017703); err != nil {
		t.Fatalf("invite group member: %v", err)
	}

	post, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		UserID: owner.ID, ChannelID: broadcast.Channel.ID, RandomID: 17701,
		Message: "Merry Christmas", Date: 1700017704,
	})
	if err != nil || post.Discussion == nil {
		t.Fatalf("send post = %+v err %v, want a discussion copy", post.Discussion, err)
	}
	copyID := post.Discussion.Message.ID
	groupPtsBefore := post.Discussion.Channel.Pts

	editedText := "Merry Christmas\n\nJoin the chat"
	entities := []domain.MessageEntity{{Type: domain.MessageEntityTextURL, Offset: 17, Length: 13, URL: "https://example.org/chat"}}
	edited, err := channels.EditChannelMessage(ctx, domain.EditChannelMessageRequest{
		UserID: owner.ID, ChannelID: broadcast.Channel.ID, ID: post.Message.ID,
		Message: editedText, Entities: entities, EditDate: 1700017705,
	})
	if err != nil {
		t.Fatalf("edit post: %v", err)
	}
	copyEdit := edited.DiscussionEdit
	if copyEdit == nil {
		t.Fatal("edit result has no discussion copy edit")
	}
	if copyEdit.Channel.ID != group.Channel.ID || copyEdit.Message.ID != copyID ||
		copyEdit.Event.Type != domain.ChannelUpdateEditMessage || copyEdit.Event.Pts != groupPtsBefore+1 {
		t.Fatalf("discussion copy edit = channel %d msg %d event %s pts %d, want group %d copy %d edit pts %d",
			copyEdit.Channel.ID, copyEdit.Message.ID, copyEdit.Event.Type, copyEdit.Event.Pts,
			group.Channel.ID, copyID, groupPtsBefore+1)
	}
	if !int64sContain(copyEdit.Recipients, member.ID) {
		t.Fatalf("discussion copy edit recipients = %v, want group member %d", copyEdit.Recipients, member.ID)
	}
	stored, err := channels.getChannelMessage(ctx, pool, group.Channel.ID, copyID)
	if err != nil {
		t.Fatalf("load copy: %v", err)
	}
	if stored.Body != editedText || len(stored.Entities) != 1 || stored.Entities[0].URL != "https://example.org/chat" || stored.EditDate != 1700017705 {
		t.Fatalf("stored copy = body %q entities %+v edit_date %d, want the edited post", stored.Body, stored.Entities, stored.EditDate)
	}
	diff, err := channels.ListChannelDifference(ctx, domain.ChannelDifferenceRequest{
		UserID: member.ID, ChannelID: group.Channel.ID, Pts: groupPtsBefore, Limit: 10,
	})
	if err != nil {
		t.Fatalf("group difference: %v", err)
	}
	found := false
	for _, event := range append(append([]domain.ChannelUpdateEvent(nil), diff.Events...), diff.OtherUpdates...) {
		if event.Type == domain.ChannelUpdateEditMessage && event.Message.ID == copyID && event.Message.Body == editedText {
			found = true
		}
	}
	if !found {
		t.Fatalf("group difference events = %+v / %+v, want the copy edit", diff.Events, diff.OtherUpdates)
	}

	// Pending link preview: resolving the post resolves the copy too.
	const webPageID = int64(9917701)
	pending := &domain.MessageMedia{Kind: domain.MessageMediaKindWebPage, WebPage: &domain.MessageWebPage{
		State: domain.MessageWebPageStatePending, ID: webPageID, URL: "https://example.org/",
	}}
	linkPost, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		UserID: owner.ID, ChannelID: broadcast.Channel.ID, RandomID: 17702,
		Message: "https://example.org/", Media: pending, Date: 1700017706,
	})
	if err != nil || linkPost.Discussion == nil {
		t.Fatalf("send link post = %+v err %v", linkPost.Discussion, err)
	}
	resolved := &domain.MessageMedia{Kind: domain.MessageMediaKindWebPage, WebPage: &domain.MessageWebPage{
		State: domain.MessageWebPageStateDone, ID: webPageID, URL: "https://example.org/", Title: "Example",
	}}
	resolvedRes, err := channels.EditChannelMessage(ctx, domain.EditChannelMessageRequest{
		UserID: owner.ID, ChannelID: broadcast.Channel.ID, ID: linkPost.Message.ID,
		Media: resolved, WebPageResolve: true, ExpectedWebPageID: webPageID,
	})
	if err != nil {
		t.Fatalf("resolve post web page: %v", err)
	}
	if resolvedRes.DiscussionEdit == nil || resolvedRes.DiscussionEdit.Event.Type != domain.ChannelUpdateWebPage {
		t.Fatalf("web page resolve discussion edit = %+v, want a channel_web_page event for the copy", resolvedRes.DiscussionEdit)
	}
	linkCopy, err := channels.getChannelMessage(ctx, pool, group.Channel.ID, linkPost.Discussion.Message.ID)
	if err != nil {
		t.Fatalf("load link copy: %v", err)
	}
	if linkCopy.Media == nil || linkCopy.Media.WebPage == nil || linkCopy.Media.WebPage.State != domain.MessageWebPageStateDone || linkCopy.Media.WebPage.Title != "Example" {
		t.Fatalf("link copy media = %+v, want the resolved web page", linkCopy.Media)
	}

	// Deleting the post deletes the copy, and the group cascade has recipients
	// even though the store lists them without a viewer.
	deleted, err := channels.DeleteChannelMessages(ctx, domain.DeleteChannelMessagesRequest{
		UserID: owner.ID, ChannelID: broadcast.Channel.ID, IDs: []int{post.Message.ID}, Date: 1700017707,
	})
	if err != nil {
		t.Fatalf("delete post: %v", err)
	}
	if len(deleted.DiscussionDeletes) != 1 || !int64sContain(deleted.DiscussionDeletes[0].Recipients, member.ID) {
		t.Fatalf("delete discussion cascades = %+v, want one with group member %d", deleted.DiscussionDeletes, member.ID)
	}
	if gone, err := channels.getChannelMessage(ctx, pool, group.Channel.ID, copyID); err != nil || !gone.Deleted {
		t.Fatalf("copy after post delete = deleted %v err %v, want deleted", gone.Deleted, err)
	}
}

func int64sContain(ids []int64, want int64) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
