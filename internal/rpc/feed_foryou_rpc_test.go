package rpc

import (
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

const forYouTestNow = 1700020000

func (e *feedTestEnv) forYou(req *tg.FeedGetForYouRequest) *tg.FeedForYouFeed {
	e.t.Helper()
	out, err := e.r.onFeedGetForYou(e.as(e.viewer.ID), req)
	if err != nil {
		e.t.Fatalf("getForYou: %v", err)
	}
	return out
}

// forYouKeys flattens the batch into post keys (album parts included) and
// reports whether the interest picker was present.
func forYouKeys(t *testing.T, feed *tg.FeedForYouFeed) ([]domain.FeedPostKey, bool) {
	t.Helper()
	var keys []domain.FeedPostKey
	picker := false
	add := func(m tg.MessageClass) {
		msg, ok := m.(*tg.Message)
		if !ok {
			t.Fatalf("item message = %T", m)
		}
		peer, ok := msg.PeerID.(*tg.PeerChannel)
		if !ok {
			t.Fatalf("item peer = %T", msg.PeerID)
		}
		keys = append(keys, domain.FeedPostKey{ChannelID: peer.ChannelID, MsgID: msg.ID})
	}
	for _, item := range feed.Items {
		switch it := item.(type) {
		case *tg.FeedItemMessage:
			add(it.Message)
		case *tg.FeedItemMessageGroup:
			for _, m := range it.Messages {
				add(m)
			}
		case *tg.FeedItemInterestCategories:
			picker = true
		default:
			t.Fatalf("unexpected item %T", item)
		}
	}
	return keys, picker
}

func TestForYouRecommendsPublicPostsWithoutRepeatsInSession(t *testing.T) {
	e := newFeedTestEnv(t)
	big := e.channel("Daily Tech", "daily_tech")
	small := e.channel("Cooking", "cooking_feed")
	private := e.channel("Private", "")
	var bigPosts []int
	for i := 0; i < 5; i++ {
		bigPosts = append(bigPosts, e.post(big, "tech post with enough words in it", forYouTestNow-3600*(i+1)))
	}
	smallPost := e.post(small, "a recipe with enough words in it", forYouTestNow-1800)
	e.post(private, "private channels are never recommended", forYouTestNow-600)
	e.post(big, "too old for the window", forYouTestNow-domain.ForYouWindowSeconds-3600)

	first := e.forYou(&tg.FeedGetForYouRequest{Limit: 3})
	keys, picker := forYouKeys(t, first)
	if !picker {
		t.Fatalf("first batch of a session without interests has no picker")
	}
	if len(keys) != 3 {
		t.Fatalf("first batch = %v, want 3 posts", keys)
	}
	if _, ok := first.GetRecommendationID(); !ok {
		t.Fatalf("batch without recommendation_id")
	}
	seen := map[domain.FeedPostKey]bool{}
	perChannel := map[int64]int{}
	for _, k := range keys {
		seen[k] = true
		perChannel[k.ChannelID]++
		if k.ChannelID == private.ID {
			t.Fatalf("private channel post recommended")
		}
	}
	if !seen[domain.FeedPostKey{ChannelID: small.ID, MsgID: smallPost}] {
		t.Fatalf("diversification lost the small channel: %v", keys)
	}
	if findTGChannel(first.Chats, big.ID) == nil || findTGChannel(first.Chats, small.ID) == nil {
		t.Fatalf("batch chats miss the source channels")
	}

	// The scroll continues: only posts not served yet, then the end.
	total := len(keys)
	for i := 0; i < 5; i++ {
		next := e.forYou(&tg.FeedGetForYouRequest{Limit: 3})
		nextKeys, picker := forYouKeys(t, next)
		if picker {
			t.Fatalf("picker repeated inside a session")
		}
		if len(nextKeys) == 0 {
			break
		}
		for _, k := range nextKeys {
			if seen[k] {
				t.Fatalf("post %v repeated in the session", k)
			}
			seen[k] = true
		}
		total += len(nextKeys)
	}
	if want := len(bigPosts) + 1; total != want {
		t.Fatalf("session served %d posts, want %d", total, want)
	}

	// A refresh starts a new session: served posts may come back.
	again := e.forYou(&tg.FeedGetForYouRequest{Limit: 3, Refresh: true})
	if keys, _ := forYouKeys(t, again); len(keys) == 0 {
		t.Fatalf("refresh after an exhausted session returned nothing")
	}
}

// forYouOn asks for a batch from one device of the viewer: the business
// (permanent) auth key id names the device.
func (e *feedTestEnv) forYouOn(authKey byte, req *tg.FeedGetForYouRequest) *tg.FeedForYouFeed {
	e.t.Helper()
	ctx := WithAuthKeyID(e.as(e.viewer.ID), [8]byte{authKey, 0xf0})
	out, err := e.r.onFeedGetForYou(ctx, req)
	if err != nil {
		e.t.Fatalf("getForYou on device %d: %v", authKey, err)
	}
	return out
}

func TestForYouSessionIsPerDevice(t *testing.T) {
	e := newFeedTestEnv(t)
	a := e.channel("Daily Tech", "daily_tech")
	b := e.channel("Cooking", "cooking_feed")
	c := e.channel("Sports", "sports_feed")
	for i := 0; i < 2; i++ {
		e.post(a, "tech post with enough words in it", forYouTestNow-3600*(i+1))
		e.post(b, "a recipe with enough words in it", forYouTestNow-1800*(i+1))
		e.post(c, "match report with enough words", forYouTestNow-2400*(i+1))
	}
	const phone, tablet = 1, 2
	limit := 4

	phoneFirst, phonePicker := forYouKeys(t, e.forYouOn(phone, &tg.FeedGetForYouRequest{Limit: limit}))
	if len(phoneFirst) != limit || !phonePicker {
		t.Fatalf("phone first batch = %v picker=%v, want %d posts and the picker", phoneFirst, phonePicker, limit)
	}
	// The second device starts its own session: the full top batch (the
	// phone's posts are not "already served" here) and its own picker. With
	// an account-wide session it would only get the 2 posts the phone has
	// not seen.
	tabletFirst, tabletPicker := forYouKeys(t, e.forYouOn(tablet, &tg.FeedGetForYouRequest{Limit: limit}))
	if len(tabletFirst) != limit || !tabletPicker {
		t.Fatalf("tablet first batch = %v picker=%v, want %d posts and the picker", tabletFirst, tabletPicker, limit)
	}
	// Each device scrolls its own session through every post exactly once.
	total := 6
	for _, device := range []byte{phone, tablet} {
		seen := map[domain.FeedPostKey]bool{}
		first := phoneFirst
		if device == tablet {
			first = tabletFirst
		}
		for _, k := range first {
			seen[k] = true
		}
		for i := 0; i < 5; i++ {
			keys, picker := forYouKeys(t, e.forYouOn(device, &tg.FeedGetForYouRequest{Limit: limit}))
			if picker {
				t.Fatalf("device %d: picker repeated inside its session", device)
			}
			if len(keys) == 0 {
				break
			}
			for _, k := range keys {
				if seen[k] {
					t.Fatalf("device %d: post %v repeated in its session", device, k)
				}
				seen[k] = true
			}
		}
		if len(seen) != total {
			t.Fatalf("device %d session served %d posts, want %d", device, len(seen), total)
		}
	}

	served := func(device byte) int {
		items, err := e.feed.ListForYouServed(e.ctx, e.viewer.ID, businessAuthKeyInt64([8]byte{device, 0xf0}), 0)
		if err != nil {
			t.Fatalf("ListForYouServed(%d): %v", device, err)
		}
		return len(items)
	}
	if served(phone) != total || served(tablet) != total {
		t.Fatalf("served per device = %d/%d, want %d each", served(phone), served(tablet), total)
	}
}

func TestForYouSessionEndsWhenIdle(t *testing.T) {
	e := newFeedTestEnv(t)
	ch := e.channel("News", "news_feed")
	e.post(ch, "only post in the channel", forYouTestNow-60)
	if keys, _ := forYouKeys(t, e.forYou(&tg.FeedGetForYouRequest{Limit: 5})); len(keys) != 1 {
		t.Fatalf("first batch = %v", keys)
	}
	if keys, _ := forYouKeys(t, e.forYou(&tg.FeedGetForYouRequest{Limit: 5})); len(keys) != 0 {
		t.Fatalf("same session repeated: %v", keys)
	}
	e.r.clock = fixedClock{now: time.Unix(forYouTestNow+domain.ForYouSessionIdleSeconds+60, 0)}
	if keys, _ := forYouKeys(t, e.forYou(&tg.FeedGetForYouRequest{Limit: 5})); len(keys) != 1 {
		t.Fatalf("idle session did not restart: %v", keys)
	}
}

func TestForYouFeedbackHiddenAndAlbums(t *testing.T) {
	e := newFeedTestEnv(t)
	a := e.channel("Alpha", "alpha_feed")
	b := e.channel("Beta", "beta_feed")
	hidden := e.channel("Gamma", "gamma_feed")
	disliked := e.post(a, "this one is not interesting", forYouTestNow-60)
	kept := e.post(a, "this one stays in the feed", forYouTestNow-120)
	e.post(hidden, "hidden channel post", forYouTestNow-30)

	// An album: two parts sharing grouped_id arrive as one group item.
	var album []int
	for i := 0; i < 2; i++ {
		e.randomID++
		res, err := e.channels.SendMessage(e.ctx, e.owner.ID, domain.SendChannelMessageRequest{
			ChannelID: b.ID, RandomID: e.randomID, Message: "album part with a caption", Date: forYouTestNow - 90, GroupedID: 777,
		})
		if err != nil {
			t.Fatalf("album part: %v", err)
		}
		album = append(album, res.Message.ID)
	}

	uid := e.viewer.ID
	got, err := dispatchFeedRPC(t, e.r, uid, &tg.FeedSetChannelHiddenRequest{Channel: inputChannelOf(hidden), Hidden: true})
	wantBoolTrue(t, "hide", got, err)
	peerA := &tg.InputPeerChannel{ChannelID: a.ID, AccessHash: a.AccessHash}
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedDislikePostRequest{Peer: peerA, MsgID: disliked})
	wantBoolTrue(t, "dislike", got, err)

	feed := e.forYou(&tg.FeedGetForYouRequest{Limit: 10})
	keys, _ := forYouKeys(t, feed)
	have := map[domain.FeedPostKey]bool{}
	for _, k := range keys {
		have[k] = true
	}
	if have[domain.FeedPostKey{ChannelID: a.ID, MsgID: disliked}] {
		t.Fatalf("disliked post recommended")
	}
	if !have[domain.FeedPostKey{ChannelID: a.ID, MsgID: kept}] {
		t.Fatalf("the channel's other post vanished: %v", keys)
	}
	for _, k := range keys {
		if k.ChannelID == hidden.ID {
			t.Fatalf("hidden channel recommended")
		}
	}
	groups := 0
	for _, item := range feed.Items {
		if g, ok := item.(*tg.FeedItemMessageGroup); ok {
			groups++
			if len(g.Messages) != len(album) {
				t.Fatalf("album group has %d parts, want %d", len(g.Messages), len(album))
			}
		}
	}
	if groups != 1 {
		t.Fatalf("album groups = %d, want 1", groups)
	}

	aff, _ := e.feed.ListFeedChannelAffinity(e.ctx, uid)
	if aff[a.ID].Score != feedDislikeAffinity {
		t.Fatalf("dislike affinity = %v", aff[a.ID].Score)
	}
	// Changing the mind replaces the dislike instead of stacking on it.
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedLikePostRequest{Peer: peerA, MsgID: disliked})
	wantBoolTrue(t, "like", got, err)
	aff, _ = e.feed.ListFeedChannelAffinity(e.ctx, uid)
	if aff[a.ID].Score != feedLikeAffinity {
		t.Fatalf("like after dislike affinity = %v, want %v", aff[a.ID].Score, feedLikeAffinity)
	}

	// Engagement events raise the channel; a bare impression does not.
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.MessagesReportFeedEventsRequest{Events: []tg.InputFeedEvent{
		{Peer: &tg.InputPeerChannel{ChannelID: b.ID, AccessHash: b.AccessHash}, MsgID: album[0], Action: "open_post", Surface: "for_you"},
		{Peer: &tg.InputPeerChannel{ChannelID: b.ID, AccessHash: b.AccessHash}, MsgID: album[0], Action: "list_view", Surface: "for_you"},
	}})
	wantBoolTrue(t, "reportFeedEvents", got, err)
	aff, _ = e.feed.ListFeedChannelAffinity(e.ctx, uid)
	if aff[b.ID].Score != 0.5 {
		t.Fatalf("event affinity = %v, want 0.5", aff[b.ID].Score)
	}
}

func TestForYouSearchDoesNotTouchTheSession(t *testing.T) {
	e := newFeedTestEnv(t)
	ch := e.channel("Mixed", "mixed_feed")
	match := e.post(ch, "Kyiv weather forecast for today", forYouTestNow-60)
	e.post(ch, "something else entirely here", forYouTestNow-120)

	req := &tg.FeedGetForYouRequest{Limit: 10}
	req.SetQuery("WEATHER")
	keys, picker := forYouKeys(t, e.forYou(req))
	if picker || len(keys) != 1 || keys[0].MsgID != match {
		t.Fatalf("search = %v picker=%v", keys, picker)
	}
	if served, _ := e.feed.ListForYouServed(e.ctx, e.viewer.ID, 0, 0); len(served) != 0 {
		t.Fatalf("search recorded served posts: %v", served)
	}
}

func TestFeedInterestCategoriesRoundTrip(t *testing.T) {
	e := newFeedTestEnv(t)
	uid := e.viewer.ID
	got, err := dispatchFeedRPC(t, e.r, uid, &tg.FeedSetInterestCategoriesRequest{CategoryIDs: []int{6, 2, 2, 9999}})
	wantBoolTrue(t, "setInterestCategories", got, err)
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedGetInterestCategoriesRequest{})
	if err != nil {
		t.Fatalf("getInterestCategories: %v", err)
	}
	cats := got.(*tg.FeedInterestCategories)
	if len(cats.Selected) != 2 || cats.Selected[0] != 2 || cats.Selected[1] != 6 {
		t.Fatalf("selected = %v, want [2 6]", cats.Selected)
	}
	hash := feedInterestsHash("en", cats.Selected)
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedGetInterestCategoriesRequest{Hash: hash})
	if err != nil {
		t.Fatalf("getInterestCategories(hash): %v", err)
	}
	if _, ok := got.(*tg.FeedInterestCategoriesNotModified); !ok {
		t.Fatalf("same hash = %T, want notModified", got)
	}

	// Once answered, the picker is not offered again.
	ch := e.channel("Sports Daily", "sports_daily")
	e.post(ch, "match report with enough words", forYouTestNow-60)
	if _, picker := forYouKeys(t, e.forYou(&tg.FeedGetForYouRequest{Limit: 5})); picker {
		t.Fatalf("picker offered after interests were saved")
	}
}

func TestForYouInterestsRankMatchingChannelsFirst(t *testing.T) {
	in := forYouRankInput{
		now:       forYouTestNow,
		userID:    1,
		sessionID: 1,
		limit:     1,
		interests: []int{6}, // Sports
		candidates: domain.ForYouCandidates{
			Posts: []domain.ForYouCandidate{
				{ChannelID: 10, MsgID: 1, Date: forYouTestNow - 60, Views: 100, TextLength: 100, Text: "today we bake a lemon pie"},
				{ChannelID: 20, MsgID: 1, Date: forYouTestNow - 3600, Views: 100, TextLength: 100, Text: "the derby ended two to one"},
			},
			Channels: map[int64]domain.ForYouChannel{
				10: {ID: 10, Title: "Recipes every day", Username: "recipes"},
				20: {ID: 20, Title: "Football results", Username: "football_results"},
			},
		},
	}
	picks := rankForYou(in)
	if len(picks) != 1 || picks[0].ChannelID != 20 {
		t.Fatalf("picks = %+v, want the sports channel first", picks)
	}
}

func TestClassifyFeedChannelUsesWholeWordsForShortStems(t *testing.T) {
	cases := []struct {
		ch   domain.ForYouChannel
		cat  int
		want bool
	}{
		{domain.ForYouChannel{Title: "Котики щодня"}, 20, true},
		{domain.ForYouChannel{About: "Канал, который пишет о политике"}, 20, false},
		{domain.ForYouChannel{About: "Канал, который пишет о политике"}, 17, true},
		{domain.ForYouChannel{Title: "Автор и его книги"}, 18, false},
		{domain.ForYouChannel{Title: "Startup news", Username: "art_of_startup"}, 10, true},
		{domain.ForYouChannel{Title: "Article digest"}, 10, false},
		{domain.ForYouChannel{Title: "IT вакансії"}, 2, true},
		{domain.ForYouChannel{Title: "Italy travel"}, 2, false},
	}
	for _, c := range cases {
		if got := classifyFeedChannel(c.ch)[c.cat]; got != c.want {
			t.Errorf("classify(%+v)[%d] = %v, want %v", c.ch, c.cat, got, c.want)
		}
	}
}

func TestForYouSkipsChannelsWithoutAudienceOrAvatar(t *testing.T) {
	e := newFeedTestEnv(t)
	good := e.channel("Daily Tech", "daily_tech")
	goodPost := e.post(good, "tech post with enough words in it", forYouTestNow-3600)

	// Public, but only its creator reads it and it has no avatar.
	created, err := e.channels.CreateChannel(e.ctx, e.owner.ID, domain.CreateChannelRequest{
		Title: "Lonely", Broadcast: true, Date: 1700010000 - domain.ForYouMinChannelAgeSeconds,
	})
	if err != nil {
		t.Fatalf("create lonely: %v", err)
	}
	lonely, err := e.channels.UpdateUsername(e.ctx, e.owner.ID, domain.UpdateChannelUsernameRequest{
		UserID: e.owner.ID, ChannelID: created.Channel.ID, Username: "lonely_feed",
	})
	if err != nil {
		t.Fatalf("publish lonely: %v", err)
	}
	e.post(lonely, "nobody reads this channel at all", forYouTestNow-60)
	// A real audience, but a title that is no name.
	dot := e.channel(".", "dot_feed")
	e.post(dot, "a channel called just a dot", forYouTestNow-60)
	// Taken out of For You by an operator.
	banned := e.channel("Spam Central", "spam_central")
	e.post(banned, "buy followers cheap right now", forYouTestNow-60)
	if changed, err := e.feed.SetChannelFeedExcluded(e.ctx, banned.ID, true); err != nil || !changed {
		t.Fatalf("exclude = %v, %v", changed, err)
	}

	keys, _ := forYouKeys(t, e.forYou(&tg.FeedGetForYouRequest{Limit: 10}))
	if len(keys) != 1 || keys[0] != (domain.FeedPostKey{ChannelID: good.ID, MsgID: goodPost}) {
		t.Fatalf("For You = %v, want only the good channel's post", keys)
	}

	// Brought back, the excluded channel is recommended again.
	if changed, err := e.feed.SetChannelFeedExcluded(e.ctx, banned.ID, false); err != nil || !changed {
		t.Fatalf("include = %v, %v", changed, err)
	}
	keys, _ = forYouKeys(t, e.forYou(&tg.FeedGetForYouRequest{Limit: 10, Refresh: true}))
	found := false
	for _, k := range keys {
		found = found || k.ChannelID == banned.ID
	}
	if !found {
		t.Fatalf("For You after inclusion = %v, want the channel back", keys)
	}
}

func TestForYouSkipsLowContentPostsAndCapsChannels(t *testing.T) {
	e := newFeedTestEnv(t)
	ch := e.channel("Daily Tech", "daily_tech")
	e.post(ch, "Пля", forYouTestNow-60)
	e.post(ch, "@respect owner", forYouTestNow-70)
	e.post(ch, "https://example.com/some/long/link", forYouTestNow-80)
	var good []int
	for i := 0; i < 4; i++ {
		good = append(good, e.post(ch, "Скоро перенесу канал из телеги", forYouTestNow-3600*(i+1)))
	}
	keys, _ := forYouKeys(t, e.forYou(&tg.FeedGetForYouRequest{Limit: 10}))
	if len(keys) != forYouMaxPerChannel {
		t.Fatalf("one batch = %v, want %d posts of the channel", keys, forYouMaxPerChannel)
	}
	for _, k := range keys {
		if k.MsgID != good[0] && k.MsgID != good[1] && k.MsgID != good[2] && k.MsgID != good[3] {
			t.Fatalf("low-content post %d recommended", k.MsgID)
		}
	}
}
