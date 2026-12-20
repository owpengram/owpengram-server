package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// TestFeedForYouStoreIntegration verifies the For You store against live
// Postgres: candidate selection (public broadcast channels only, hidden
// channels, disliked, deleted, service and out-of-window posts skipped,
// search filter, follow flag, reactions), album loading, interests,
// feedback, decaying affinity and the served log with pruning.
// Requires TELESRV_TEST_POSTGRES_DSN.
func TestFeedForYouStoreIntegration(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)

	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 71, Phone: "+1671" + suffix + "11", FirstName: "FYOwner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	viewer, err := users.Create(ctx, domain.User{AccessHash: 72, Phone: "+1671" + suffix + "12", FirstName: "FYViewer"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	channels := NewChannelStore(pool)
	feed := NewFeedStore(pool, channels)
	ids := []int64{owner.ID, viewer.ID}
	var channelIDs []int64
	t.Cleanup(func() {
		for _, table := range []string{"feed_interests", "feed_post_feedback", "feed_channel_affinity", "feed_foryou_served", "feed_hidden_channels", "channel_news_subscriptions"} {
			_, _ = pool.Exec(ctx, "DELETE FROM "+table+" WHERE user_id = ANY($1)", ids)
		}
		if len(channelIDs) > 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = ANY($1)", channelIDs)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1)", ids)
	})

	const now = 1700100000
	create := func(title, username string, megagroup bool) domain.Channel {
		t.Helper()
		created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
			CreatorUserID: owner.ID, Title: title + " " + suffix, Broadcast: !megagroup, Megagroup: megagroup, Date: now - 100000,
		})
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		channelIDs = append(channelIDs, created.Channel.ID)
		// For You only takes channels with an avatar (quality gates,
		// 2a204f92d); give every channel one so each exclusion below is
		// down to the rule it tests.
		if _, err := pool.Exec(ctx, "UPDATE channels SET photo_id = $1 WHERE id = $2", created.Channel.ID, created.Channel.ID); err != nil {
			t.Fatalf("avatar %s: %v", title, err)
		}
		if username != "" {
			if _, err := pool.Exec(ctx, "UPDATE channels SET username = $1 WHERE id = $2", username+suffix, created.Channel.ID); err != nil {
				t.Fatalf("publish %s: %v", title, err)
			}
		}
		return created.Channel
	}
	randomID := int64(9000)
	post := func(ch domain.Channel, text string, date int, grouped int64) domain.ChannelMessage {
		t.Helper()
		randomID++
		sent, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
			UserID: owner.ID, ChannelID: ch.ID, RandomID: randomID, Message: text, Date: date, GroupedID: grouped,
		})
		if err != nil {
			t.Fatalf("post %s: %v", text, err)
		}
		return sent.Message
	}

	pub := create("FYPublic", "fypub", false)
	hidden := create("FYHidden", "fyhid", false)
	private := create("FYPrivate", "", false)
	group := create("FYGroup", "fygrp", true)

	fresh := post(pub, "fresh weather news", now-60, 0)
	disliked := post(pub, "not interesting post", now-120, 0)
	deleted := post(pub, "deleted post", now-130, 0)
	old := post(pub, "too old post", now-domain.ForYouWindowSeconds-10, 0)
	album1 := post(pub, "album", now-200, 4242)
	album2 := post(pub, "album part two", now-200, 4242)
	post(hidden, "hidden channel post", now-60, 0)
	post(private, "private channel post", now-60, 0)
	post(group, "group post", now-60, 0)
	if _, err := pool.Exec(ctx, "UPDATE channel_messages SET deleted = true WHERE channel_id = $1 AND id = $2", pub.ID, deleted.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE channel_messages SET views_count = 42 WHERE channel_id = $1 AND id = $2", pub.ID, fresh.ID); err != nil {
		t.Fatalf("views: %v", err)
	}
	if err := feed.SetChannelHidden(ctx, viewer.ID, hidden.ID, true, now); err != nil {
		t.Fatalf("hide: %v", err)
	}
	prev, err := feed.SetFeedPostFeedback(ctx, viewer.ID, domain.FeedPostKey{ChannelID: pub.ID, MsgID: disliked.ID}, domain.FeedFeedbackDislike, now)
	if err != nil || prev != 0 {
		t.Fatalf("SetFeedPostFeedback = %v, %v", prev, err)
	}
	prev, err = feed.SetFeedPostFeedback(ctx, viewer.ID, domain.FeedPostKey{ChannelID: pub.ID, MsgID: disliked.ID}, domain.FeedFeedbackDislike, now)
	if err != nil || prev != domain.FeedFeedbackDislike {
		t.Fatalf("repeat SetFeedPostFeedback = %v, %v", prev, err)
	}
	if _, err := feed.AddNewsSubscription(ctx, viewer.ID, pub.ID, now); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// --- candidates ---
	got, err := feed.ListForYouCandidates(ctx, viewer.ID, domain.ForYouCandidatesRequest{Since: now - domain.ForYouWindowSeconds})
	if err != nil {
		t.Fatalf("ListForYouCandidates: %v", err)
	}
	byID := map[int]domain.ForYouCandidate{}
	for _, p := range got.Posts {
		switch p.ChannelID {
		case pub.ID:
			byID[p.MsgID] = p
		case hidden.ID, private.ID, group.ID:
			t.Fatalf("candidate from excluded channel %d", p.ChannelID)
		}
	}
	for _, want := range []int{fresh.ID, album1.ID, album2.ID} {
		if _, ok := byID[want]; !ok {
			t.Fatalf("candidate %d missing: %+v", want, byID)
		}
	}
	for _, skip := range []int{disliked.ID, deleted.ID, old.ID} {
		if _, ok := byID[skip]; ok {
			t.Fatalf("candidate %d should be skipped", skip)
		}
	}
	if byID[fresh.ID].Views != 42 || byID[album1.ID].GroupedID != 4242 {
		t.Fatalf("candidate signals = %+v", byID)
	}
	if ch := got.Channels[pub.ID]; !ch.Following || ch.Username != "fypub"+suffix {
		t.Fatalf("candidate channel = %+v", ch)
	}

	search, err := feed.ListForYouCandidates(ctx, viewer.ID, domain.ForYouCandidatesRequest{Since: 0, Query: "WEATHER"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	found := 0
	for _, p := range search.Posts {
		if p.ChannelID == pub.ID {
			found++
			if p.MsgID != fresh.ID {
				t.Fatalf("search hit %d, want %d", p.MsgID, fresh.ID)
			}
		}
	}
	if found != 1 {
		t.Fatalf("search hits = %d", found)
	}

	// --- picks: an album comes whole ---
	history, err := feed.ListFeedPostsByPicks(ctx, viewer.ID, []domain.ForYouPick{
		{ChannelID: pub.ID, MsgID: fresh.ID},
		{ChannelID: pub.ID, MsgID: album1.ID, GroupedID: 4242},
	})
	if err != nil {
		t.Fatalf("ListFeedPostsByPicks: %v", err)
	}
	if len(history.Messages) != 3 || len(history.Channels) != 1 {
		t.Fatalf("picks = %d messages, %d channels", len(history.Messages), len(history.Channels))
	}

	// --- interests ---
	if _, ok, err := feed.GetFeedInterests(ctx, viewer.ID); err != nil || ok {
		t.Fatalf("GetFeedInterests before = %v %v", ok, err)
	}
	if err := feed.SetFeedInterests(ctx, viewer.ID, []int{2, 6}, now); err != nil {
		t.Fatalf("SetFeedInterests: %v", err)
	}
	if err := feed.SetFeedInterests(ctx, viewer.ID, []int{}, now); err != nil {
		t.Fatalf("SetFeedInterests empty: %v", err)
	}
	if cats, ok, err := feed.GetFeedInterests(ctx, viewer.ID); err != nil || !ok || len(cats) != 0 {
		t.Fatalf("GetFeedInterests = %v %v %v", cats, ok, err)
	}

	// --- affinity decays by its half-life ---
	if err := feed.AddFeedChannelAffinity(ctx, viewer.ID, map[int64]float64{pub.ID: 2}, now); err != nil {
		t.Fatalf("AddFeedChannelAffinity: %v", err)
	}
	if err := feed.AddFeedChannelAffinity(ctx, viewer.ID, map[int64]float64{pub.ID: 1}, now+domain.FeedAffinityHalfLifeSeconds); err != nil {
		t.Fatalf("AddFeedChannelAffinity 2: %v", err)
	}
	aff, err := feed.ListFeedChannelAffinity(ctx, viewer.ID)
	if err != nil || aff[pub.ID].Score < 1.999 || aff[pub.ID].Score > 2.001 || aff[pub.ID].UpdatedAt != now+domain.FeedAffinityHalfLifeSeconds {
		t.Fatalf("affinity = %+v %v, want 2 (2 halved + 1)", aff[pub.ID], err)
	}

	// --- served log (per device) ---
	const phone, tablet = int64(-7001), int64(7002)
	k1 := domain.FeedPostKey{ChannelID: pub.ID, MsgID: fresh.ID}
	k2 := domain.FeedPostKey{ChannelID: pub.ID, MsgID: album1.ID}
	if err := feed.RecordForYouServed(ctx, viewer.ID, tablet, 11, []domain.FeedPostKey{k1}, now-domain.ForYouServedRetentionSeconds-5); err != nil {
		t.Fatalf("RecordForYouServed old: %v", err)
	}
	if err := feed.RecordForYouServed(ctx, viewer.ID, phone, 12, []domain.FeedPostKey{k2}, now); err != nil {
		t.Fatalf("RecordForYouServed: %v", err)
	}
	served, err := feed.ListForYouServed(ctx, viewer.ID, phone, 0)
	if err != nil || len(served) != 1 || served[0].Key != k2 || served[0].SessionID != 12 {
		t.Fatalf("phone served = %+v %v, want only its own entry", served, err)
	}
	// The phone's write pruned the account's expired rows on every device.
	if served, err := feed.ListForYouServed(ctx, viewer.ID, tablet, 0); err != nil || len(served) != 0 {
		t.Fatalf("tablet served = %+v %v, want the expired entry pruned", served, err)
	}
	// The same post served to the second device is its own row: the phone's
	// session is untouched.
	if err := feed.RecordForYouServed(ctx, viewer.ID, tablet, 21, []domain.FeedPostKey{k2, k1}, now+10); err != nil {
		t.Fatalf("RecordForYouServed tablet: %v", err)
	}
	served, err = feed.ListForYouServed(ctx, viewer.ID, tablet, 0)
	if err != nil || len(served) != 2 || served[0].SessionID != 21 || served[1].SessionID != 21 {
		t.Fatalf("tablet served = %+v %v, want both posts in session 21", served, err)
	}
	served, err = feed.ListForYouServed(ctx, viewer.ID, phone, 0)
	if err != nil || len(served) != 1 || served[0].Key != k2 || served[0].SessionID != 12 || served[0].ServedAt != now {
		t.Fatalf("phone served after tablet batch = %+v %v, want unchanged", served, err)
	}
	// Re-serving a post on one device moves it into that device's session.
	if err := feed.RecordForYouServed(ctx, viewer.ID, phone, 13, []domain.FeedPostKey{k2}, now+20); err != nil {
		t.Fatalf("RecordForYouServed phone again: %v", err)
	}
	served, err = feed.ListForYouServed(ctx, viewer.ID, phone, 0)
	if err != nil || len(served) != 1 || served[0].SessionID != 13 || served[0].ServedAt != now+20 {
		t.Fatalf("phone re-served = %+v %v, want session 13", served, err)
	}
	if served, err := feed.ListForYouServed(ctx, viewer.ID, 0, 0); err != nil || len(served) != 0 {
		t.Fatalf("keyless served = %+v %v, want none", served, err)
	}
}
