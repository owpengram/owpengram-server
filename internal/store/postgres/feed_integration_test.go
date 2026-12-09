package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// TestFeedStoreIntegration verifies the news feed store against live Postgres:
// news subscriptions, settings, the monotonic read mark, hidden channels,
// member broadcast sources (folder/archive, never groups) and the cross-channel
// feed query (feed order, exclusive offset, deleted and service messages
// skipped, available_min_id respected), plus the per-channel read bounds.
// Requires TELESRV_TEST_POSTGRES_DSN.
func TestFeedStoreIntegration(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)

	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 61, Phone: "+1670" + suffix + "11", FirstName: "FeedOwner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	viewer, err := users.Create(ctx, domain.User{AccessHash: 62, Phone: "+1670" + suffix + "12", FirstName: "FeedViewer"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	channels := NewChannelStore(pool)
	feed := NewFeedStore(pool, channels)
	var channelIDs []int64
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM channel_news_subscriptions WHERE user_id = ANY($1)", []int64{owner.ID, viewer.ID})
		_, _ = pool.Exec(ctx, "DELETE FROM feed_settings WHERE user_id = ANY($1)", []int64{owner.ID, viewer.ID})
		_, _ = pool.Exec(ctx, "DELETE FROM feed_read_state WHERE user_id = ANY($1)", []int64{owner.ID, viewer.ID})
		_, _ = pool.Exec(ctx, "DELETE FROM feed_hidden_channels WHERE user_id = ANY($1)", []int64{owner.ID, viewer.ID})
		if len(channelIDs) > 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = ANY($1)", channelIDs)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1)", []int64{owner.ID, viewer.ID})
	})

	create := func(title string, megagroup bool) domain.Channel {
		t.Helper()
		created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
			CreatorUserID: owner.ID, Title: title + " " + suffix, Broadcast: !megagroup, Megagroup: megagroup, Date: 1700000000,
		})
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		channelIDs = append(channelIDs, created.Channel.ID)
		return created.Channel
	}
	randomID := int64(7000)
	post := func(ch domain.Channel, text string, date int) domain.ChannelMessage {
		t.Helper()
		randomID++
		sent, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
			UserID: owner.ID, ChannelID: ch.ID, RandomID: randomID, Message: text, Date: date,
		})
		if err != nil {
			t.Fatalf("post %s: %v", text, err)
		}
		return sent.Message
	}

	a := create("FeedA", false)
	b := create("FeedB", false)
	c := create("FeedC", false)
	group := create("FeedGroup", true)
	private := create("FeedPrivate", false)
	// a is public: a news-only subscriber reads it through the public preview.
	if _, err := pool.Exec(ctx, "UPDATE channels SET username = $1 WHERE id = $2", "feeda"+suffix, a.ID); err != nil {
		t.Fatalf("publish a: %v", err)
	}

	// --- subscriptions ---
	if added, err := feed.AddNewsSubscription(ctx, viewer.ID, a.ID, 1700000100); err != nil || !added {
		t.Fatalf("AddNewsSubscription = %v, %v", added, err)
	}
	if added, err := feed.AddNewsSubscription(ctx, viewer.ID, a.ID, 1700000200); err != nil || added {
		t.Fatalf("repeat AddNewsSubscription = %v, %v, want not added", added, err)
	}
	sub, ok, err := feed.GetNewsSubscription(ctx, viewer.ID, a.ID)
	if err != nil || !ok || sub.SubscribedAt != 1700000100 {
		t.Fatalf("GetNewsSubscription = %+v %v %v", sub, ok, err)
	}
	set, err := feed.NewsSubscribedChannels(ctx, viewer.ID, []int64{a.ID, b.ID})
	if err != nil || !set[a.ID] || set[b.ID] {
		t.Fatalf("NewsSubscribedChannels = %v %v", set, err)
	}
	subs, err := feed.ListNewsSubscriptions(ctx, viewer.ID)
	if err != nil || len(subs) != 1 || subs[0].ChannelID != a.ID {
		t.Fatalf("ListNewsSubscriptions = %+v %v", subs, err)
	}

	// --- settings ---
	if got, err := feed.GetFeedSettings(ctx, viewer.ID); err != nil || got.ExcludeArchive || len(got.FilterIDs) != 0 {
		t.Fatalf("default settings = %+v %v", got, err)
	}
	wantSettings := domain.FeedSettings{ExcludeArchive: true, OpenAdded: true, ExpandedView: true, FilterIDs: []int{3, 4}, TranslateToLang: "uk", DoNotTranslateLangs: []string{"en"}}
	if err := feed.SaveFeedSettings(ctx, viewer.ID, wantSettings); err != nil {
		t.Fatalf("SaveFeedSettings: %v", err)
	}
	got, err := feed.GetFeedSettings(ctx, viewer.ID)
	if err != nil || !got.ExcludeArchive || !got.OpenAdded || !got.ExpandedView || len(got.FilterIDs) != 2 || got.FilterIDs[1] != 4 ||
		got.TranslateToLang != "uk" || len(got.DoNotTranslateLangs) != 1 {
		t.Fatalf("settings round trip = %+v %v", got, err)
	}
	if err := feed.SaveFeedSettings(ctx, viewer.ID, domain.FeedSettings{}); err != nil {
		t.Fatalf("SaveFeedSettings(empty): %v", err)
	}

	// --- read mark ---
	mid := domain.FeedPosition{Date: 200, ChannelID: b.ID, MsgID: 5}
	if pos, err := feed.AdvanceFeedReadPosition(ctx, viewer.ID, 0, mid); err != nil || pos != mid {
		t.Fatalf("AdvanceFeedReadPosition = %+v %v", pos, err)
	}
	older := domain.FeedPosition{Date: 200, ChannelID: b.ID + 1, MsgID: 9}
	if pos, err := feed.AdvanceFeedReadPosition(ctx, viewer.ID, 0, older); err != nil || pos != mid {
		t.Fatalf("older AdvanceFeedReadPosition = %+v %v, want %+v kept", pos, err, mid)
	}
	newer := domain.FeedPosition{Date: 200, ChannelID: b.ID, MsgID: 6}
	if pos, err := feed.AdvanceFeedReadPosition(ctx, viewer.ID, 0, newer); err != nil || pos != newer {
		t.Fatalf("newer AdvanceFeedReadPosition = %+v %v", pos, err)
	}
	if pos, ok, err := feed.GetFeedReadPosition(ctx, viewer.ID, 0); err != nil || !ok || pos != newer {
		t.Fatalf("GetFeedReadPosition = %+v %v %v", pos, ok, err)
	}

	// --- hidden channels ---
	if err := feed.SetChannelHidden(ctx, viewer.ID, a.ID, true, 10); err != nil {
		t.Fatalf("hide a: %v", err)
	}
	if err := feed.SetChannelHidden(ctx, viewer.ID, b.ID, true, 20); err != nil {
		t.Fatalf("hide b: %v", err)
	}
	hidden, total, err := feed.ListHiddenChannels(ctx, viewer.ID, 0, 1)
	if err != nil || total != 2 || len(hidden) != 1 || hidden[0].ChannelID != b.ID {
		t.Fatalf("ListHiddenChannels = %+v %d %v", hidden, total, err)
	}
	if err := feed.SetChannelHidden(ctx, viewer.ID, a.ID, false, 0); err != nil {
		t.Fatalf("unhide a: %v", err)
	}
	if _, total, _ := feed.ListHiddenChannels(ctx, viewer.ID, 0, 10); total != 1 {
		t.Fatalf("hidden after unhide = %d, want 1", total)
	}

	// --- member sources ---
	for _, ch := range []domain.Channel{b, c, group} {
		if _, err := channels.JoinChannel(ctx, ch.ID, viewer.ID, 1700000300); err != nil {
			t.Fatalf("join %d: %v", ch.ID, err)
		}
	}
	if err := channels.EditChannelPeerFolders(ctx, viewer.ID, []domain.FolderPeerUpdate{{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: c.ID}, FolderID: domain.DialogArchiveFolderID}}); err != nil {
		t.Fatalf("archive c: %v", err)
	}
	members, err := feed.ListMemberBroadcastChannels(ctx, viewer.ID)
	if err != nil {
		t.Fatalf("ListMemberBroadcastChannels: %v", err)
	}
	byID := map[int64]domain.FeedMemberChannel{}
	for _, m := range members {
		byID[m.ChannelID] = m
	}
	if _, ok := byID[b.ID]; !ok || byID[c.ID].FolderID != domain.DialogArchiveFolderID {
		t.Fatalf("member sources = %+v, want b and archived c", members)
	}
	if _, ok := byID[group.ID]; ok {
		t.Fatalf("member sources include a megagroup: %+v", members)
	}
	if ownerMembers, _ := feed.ListMemberBroadcastChannels(ctx, owner.ID); len(ownerMembers) < 3 {
		t.Fatalf("owner sources = %+v, want the owner's broadcast channels", ownerMembers)
	} else {
		for _, m := range ownerMembers {
			if m.ChannelID == a.ID && !m.Creator {
				t.Fatalf("owner source %+v not marked creator", m)
			}
		}
	}

	// --- feed query ---
	a1 := post(a, "a-100", 100)
	b1 := post(b, "b-150", 150)
	a2 := post(a, "a-200", 200)
	b2 := post(b, "b-200", 200)
	b3 := post(b, "b-200-2", 200)
	b4 := post(b, "b-300", 300)
	gone := post(b, "b-deleted", 250)
	post(group, "group chatter", 400)
	post(private, "private post", 500)
	if _, err := feed.AddNewsSubscription(ctx, viewer.ID, private.ID, 1700000100); err != nil {
		t.Fatalf("subscribe private: %v", err)
	}
	if _, err := channels.DeleteChannelMessages(ctx, domain.DeleteChannelMessagesRequest{UserID: owner.ID, ChannelID: b.ID, IDs: []int{gone.ID}, Date: 1700000500}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	pos := func(m domain.ChannelMessage) domain.FeedPosition { return domain.FeedPositionOf(m) }
	want := []domain.FeedPosition{pos(b4), pos(a2), pos(b3), pos(b2), pos(b1), pos(a1)}
	if a.ID > b.ID {
		t.Fatalf("channel ids out of creation order: a=%d b=%d", a.ID, b.ID)
	}
	sources := []int64{a.ID, b.ID, group.ID, private.ID}
	history, err := feed.ListFeedMessages(ctx, viewer.ID, domain.FeedMessagesRequest{ChannelIDs: sources, Limit: 50})
	if err != nil {
		t.Fatalf("ListFeedMessages: %v", err)
	}
	var gotPos []domain.FeedPosition
	for _, m := range history.Messages {
		if m.Action != nil {
			t.Fatalf("feed returned a service message: %+v", m)
		}
		gotPos = append(gotPos, pos(m))
	}
	if len(gotPos) != len(want) {
		t.Fatalf("feed = %+v, want %+v", gotPos, want)
	}
	for i := range want {
		if gotPos[i] != want[i] {
			t.Fatalf("feed[%d] = %+v, want %+v (all %+v)", i, gotPos[i], want[i], gotPos)
		}
	}
	if len(history.Channels) != 2 {
		t.Fatalf("feed channels = %d, want a and b", len(history.Channels))
	}
	// Exclusive offset paging walks the same sequence.
	var paged []domain.FeedPosition
	offset := domain.FeedPosition{}
	for i := 0; i < 10; i++ {
		page, err := feed.ListFeedMessages(ctx, viewer.ID, domain.FeedMessagesRequest{ChannelIDs: sources, Offset: offset, Limit: 2})
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		if len(page.Messages) == 0 {
			break
		}
		for _, m := range page.Messages {
			paged = append(paged, pos(m))
		}
		offset = pos(page.Messages[len(page.Messages)-1])
	}
	if len(paged) != len(want) {
		t.Fatalf("paged = %+v, want %+v", paged, want)
	}
	for i := range want {
		if paged[i] != want[i] {
			t.Fatalf("paged[%d] = %+v, want %+v", i, paged[i], want[i])
		}
	}
	// Bounds: max inclusive, min exclusive.
	bounded, err := feed.ListFeedMessages(ctx, viewer.ID, domain.FeedMessagesRequest{ChannelIDs: sources, MaxPosition: pos(a2), MinPosition: pos(b1), Limit: 50})
	if err != nil || len(bounded.Messages) != 3 || pos(bounded.Messages[0]) != pos(a2) || pos(bounded.Messages[2]) != pos(b2) {
		t.Fatalf("bounded feed = %+v %v", bounded.Messages, err)
	}

	// --- read bounds ---
	bounds, err := feed.FeedChannelReadMaxIDs(ctx, []int64{a.ID, b.ID}, pos(b3))
	if err != nil {
		t.Fatalf("FeedChannelReadMaxIDs: %v", err)
	}
	// a2 (200, a) is newer than b3 at the same date (smaller channel id):
	// only a1 is read in a.
	if bounds[a.ID] != a1.ID || bounds[b.ID] != b3.ID {
		t.Fatalf("read bounds = %v, want a:%d b:%d", bounds, a1.ID, b3.ID)
	}
}
