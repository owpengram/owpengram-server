package rpc

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appdialogs "telesrv/internal/app/dialogs"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type feedTestEnv struct {
	t        *testing.T
	ctx      context.Context
	r        *Router
	channels *appchannels.Service
	cstore   *memory.ChannelStore
	dialogs  *appdialogs.Service
	feed     *memory.FeedStore
	owner    domain.User
	viewer   domain.User
	randomID int64
}

func newFeedTestEnv(t *testing.T) *feedTestEnv {
	t.Helper()
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 93001, Phone: "15550093001", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	viewer, err := userStore.Create(ctx, domain.User{AccessHash: 93002, Phone: "15550093002", FirstName: "Viewer"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	channelStore := memory.NewChannelStore()
	channelService := appchannels.NewService(channelStore)
	dialogService := appdialogs.NewService(memory.NewDialogStore(), channelStore)
	feedStore := memory.NewFeedStore(channelStore)
	r := New(Config{}, Deps{
		Users:    appusers.NewService(userStore),
		Channels: channelService,
		Dialogs:  dialogService,
		Feed:     feedStore,
	}, zaptest.NewLogger(t), fixedClock{now: time.Unix(1700020000, 0)})
	return &feedTestEnv{
		t: t, ctx: ctx, r: r, channels: channelService, cstore: channelStore, dialogs: dialogService,
		feed: feedStore, owner: owner, viewer: viewer, randomID: 500,
	}
}

func (e *feedTestEnv) as(userID int64) context.Context { return WithUserID(e.ctx, userID) }

func (e *feedTestEnv) channel(title, username string) domain.Channel {
	e.t.Helper()
	created, err := e.channels.CreateChannel(e.ctx, e.owner.ID, domain.CreateChannelRequest{
		Title: title, Broadcast: true, Date: 1700010000 - domain.ForYouMinChannelAgeSeconds,
	})
	if err != nil {
		e.t.Fatalf("create channel %q: %v", title, err)
	}
	if username != "" {
		ch, err := e.channels.UpdateUsername(e.ctx, e.owner.ID, domain.UpdateChannelUsernameRequest{
			UserID: e.owner.ID, ChannelID: created.Channel.ID, Username: username,
		})
		if err != nil {
			e.t.Fatalf("publish %q: %v", username, err)
		}
		return e.recommendable(ch)
	}
	return created.Channel
}

// recommendable gives a public channel what For You asks of a source: an
// avatar and a few ordinary subscribers.
func (e *feedTestEnv) recommendable(ch domain.Channel) domain.Channel {
	e.t.Helper()
	updated, err := e.cstore.SetChannelPhotoAdmin(e.ctx, ch.ID, domain.Photo{ID: 7700000 + ch.ID, DCID: 2})
	if err != nil {
		e.t.Fatalf("channel photo: %v", err)
	}
	for i := 0; i < domain.ForYouMinChannelMembers; i++ {
		if _, err := e.channels.JoinChannel(e.ctx, 9300100+int64(i), ch.ID, 1700010000); err != nil {
			e.t.Fatalf("subscriber %d: %v", i, err)
		}
	}
	updated, err = e.cstore.GetChannelByID(e.ctx, ch.ID)
	if err != nil {
		e.t.Fatalf("reload channel: %v", err)
	}
	return updated
}

func (e *feedTestEnv) post(ch domain.Channel, text string, date int) int {
	e.t.Helper()
	e.randomID++
	res, err := e.channels.SendMessage(e.ctx, e.owner.ID, domain.SendChannelMessageRequest{
		ChannelID: ch.ID, RandomID: e.randomID, Message: text, Date: date,
	})
	if err != nil {
		e.t.Fatalf("post %q: %v", text, err)
	}
	return res.Message.ID
}

func (e *feedTestEnv) join(userID int64, ch domain.Channel) {
	e.t.Helper()
	if _, err := e.r.onChannelsJoinChannel(e.as(userID), inputChannelOf(ch)); err != nil {
		e.t.Fatalf("join %d: %v", ch.ID, err)
	}
}

func inputChannelOf(ch domain.Channel) *tg.InputChannel {
	return &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}
}

func (e *feedTestEnv) getFeed(req *tg.FeedGetFeedRequest) *tg.FeedFeedMessages {
	e.t.Helper()
	out, err := e.r.onFeedGetFeed(e.as(e.viewer.ID), req)
	if err != nil {
		e.t.Fatalf("getFeed: %v", err)
	}
	msgs, ok := out.(*tg.FeedFeedMessages)
	if !ok {
		e.t.Fatalf("getFeed = %T, want feed.feedMessages", out)
	}
	return msgs
}

func feedPositions(t *testing.T, msgs []tg.MessageClass) []domain.FeedPosition {
	t.Helper()
	out := make([]domain.FeedPosition, 0, len(msgs))
	for _, m := range msgs {
		msg, ok := m.(*tg.Message)
		if !ok {
			t.Fatalf("feed message = %T, want message", m)
		}
		peer, ok := msg.PeerID.(*tg.PeerChannel)
		if !ok {
			t.Fatalf("feed message peer = %T", msg.PeerID)
		}
		out = append(out, domain.FeedPosition{Date: msg.Date, ChannelID: peer.ChannelID, MsgID: msg.ID})
	}
	return out
}

func findTGChannel(chats []tg.ChatClass, id int64) *tg.Channel {
	for _, chat := range chats {
		if ch, ok := chat.(*tg.Channel); ok && ch.ID == id {
			return ch
		}
	}
	return nil
}

func wantTGError(t *testing.T, err error, code string) {
	t.Helper()
	var rpcErr *tgerr.Error
	if !errors.As(err, &rpcErr) || rpcErr.Type != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}

func TestNewsJoinForNewsLeaveAndSelfParticipant(t *testing.T) {
	e := newFeedTestEnv(t)
	news := e.channel("News A", "news_a_feed")
	e.post(news, "a1", 1700011000)
	viewerCtx := e.as(e.viewer.ID)

	res, err := e.r.onChannelsJoinChannelForNews(viewerCtx, inputChannelOf(news))
	if err != nil {
		t.Fatalf("join for_news: %v", err)
	}
	ok, isOK := res.(*tg.MessagesChatInviteJoinResultOk)
	if !isOK {
		t.Fatalf("join for_news = %T", res)
	}
	updates := ok.Updates.(*tg.Updates)
	if ch := findTGChannel(updates.Chats, news.ID); ch == nil || !ch.Left || !ch.InNews {
		t.Fatalf("join for_news channel = %+v, want left + in_news", ch)
	}
	if len(updates.Updates) != 1 {
		t.Fatalf("join for_news updates = %+v, want one updateChannel", updates.Updates)
	}
	if _, ok := updates.Updates[0].(*tg.UpdateChannel); !ok {
		t.Fatalf("join for_news update = %T, want updateChannel", updates.Updates[0])
	}
	// Not a member: membership and counts are untouched.
	if member, err := e.channels.GetParticipant(e.ctx, e.owner.ID, news.ID, e.viewer.ID); err == nil && member.Status == domain.ChannelMemberActive {
		t.Fatalf("news-only subscriber became a member: %+v", member)
	}
	_, err = e.r.onChannelsJoinChannelForNews(viewerCtx, inputChannelOf(news))
	wantTGError(t, err, "USER_ALREADY_PARTICIPANT")

	part, err := e.r.onChannelsGetParticipant(viewerCtx, &tg.ChannelsGetParticipantRequest{
		Channel: inputChannelOf(news), Participant: &tg.InputPeerSelf{},
	})
	if err != nil {
		t.Fatalf("getParticipant self: %v", err)
	}
	if self, ok := part.Participant.(*tg.ChannelParticipantSelf); !ok || self.UserID != e.viewer.ID {
		t.Fatalf("getParticipant self = %T %+v, want channelParticipantSelf", part.Participant, part.Participant)
	}

	chats, err := e.r.onChannelsGetChannels(viewerCtx, []tg.InputChannelClass{inputChannelOf(news)})
	if err != nil {
		t.Fatalf("getChannels: %v", err)
	}
	if ch := findTGChannel(chats.(*tg.MessagesChats).Chats, news.ID); ch == nil || !ch.Left || !ch.InNews {
		t.Fatalf("getChannels channel = %+v, want left + in_news", ch)
	}
	// The owner sees no in_news: the flag is per viewer.
	ownerChats, err := e.r.onChannelsGetChannels(e.as(e.owner.ID), []tg.InputChannelClass{inputChannelOf(news)})
	if err != nil {
		t.Fatalf("owner getChannels: %v", err)
	}
	if ch := findTGChannel(ownerChats.(*tg.MessagesChats).Chats, news.ID); ch == nil || ch.InNews || ch.Left {
		t.Fatalf("owner channel = %+v, want member without in_news", ch)
	}

	feed := e.getFeed(&tg.FeedGetFeedRequest{Limit: 10})
	if len(feed.Messages) != 1 {
		t.Fatalf("feed messages = %d, want the news-only channel post", len(feed.Messages))
	}
	if ch := findTGChannel(feed.Chats, news.ID); ch == nil || ch.Min || !ch.Left || !ch.InNews {
		t.Fatalf("feed channel = %+v, want full left + in_news object", ch)
	}

	left, err := e.r.onChannelsLeaveChannel(viewerCtx, inputChannelOf(news))
	if err != nil {
		t.Fatalf("leave news-only: %v", err)
	}
	if ch := findTGChannel(left.(*tg.Updates).Chats, news.ID); ch == nil || !ch.Left || ch.InNews {
		t.Fatalf("leave channel = %+v, want left without in_news", ch)
	}
	if _, subscribed, _ := e.feed.GetNewsSubscription(e.ctx, e.viewer.ID, news.ID); subscribed {
		t.Fatal("leave kept the news subscription")
	}
	_, err = e.r.onChannelsGetParticipant(viewerCtx, &tg.ChannelsGetParticipantRequest{
		Channel: inputChannelOf(news), Participant: &tg.InputPeerSelf{},
	})
	wantTGError(t, err, "USER_NOT_PARTICIPANT")
	if feed := e.getFeed(&tg.FeedGetFeedRequest{Limit: 10}); len(feed.Messages) != 0 {
		t.Fatalf("feed after leave = %d messages, want none", len(feed.Messages))
	}

	// A private channel cannot be followed news-only: for_news joins it.
	private := e.channel("Private", "")
	if _, err := e.r.onChannelsJoinChannelForNews(e.as(e.owner.ID), inputChannelOf(private)); err == nil {
		t.Fatal("creator for_news join of own private channel succeeded, want already participant")
	}
}

func TestEditChannelNewsMovesMemberToNewsAndBack(t *testing.T) {
	e := newFeedTestEnv(t)
	ch := e.channel("Moves", "moves_feed")
	e.post(ch, "m1", 1700011000)
	e.join(e.viewer.ID, ch)
	viewerCtx := e.as(e.viewer.ID)

	out, err := e.r.onChannelsEditChannelNews(viewerCtx, &tg.ChannelsEditChannelNewsRequest{Channel: inputChannelOf(ch), News: true})
	if err != nil {
		t.Fatalf("editChannelNews(true): %v", err)
	}
	if got := findTGChannel(out.(*tg.Updates).Chats, ch.ID); got == nil || !got.Left || !got.InNews {
		t.Fatalf("moved channel = %+v, want left + in_news", got)
	}
	if member, err := e.channels.GetParticipant(e.ctx, e.owner.ID, ch.ID, e.viewer.ID); err == nil && member.Status == domain.ChannelMemberActive {
		t.Fatalf("viewer still a member after move to news: %+v", member)
	}
	if _, subscribed, _ := e.feed.GetNewsSubscription(e.ctx, e.viewer.ID, ch.ID); !subscribed {
		t.Fatal("move to news did not subscribe")
	}
	// Repeating is idempotent.
	if _, err := e.r.onChannelsEditChannelNews(viewerCtx, &tg.ChannelsEditChannelNewsRequest{Channel: inputChannelOf(ch), News: true}); err != nil {
		t.Fatalf("repeat editChannelNews(true): %v", err)
	}

	back, err := e.r.onChannelsEditChannelNews(viewerCtx, &tg.ChannelsEditChannelNewsRequest{Channel: inputChannelOf(ch), News: false})
	if err != nil {
		t.Fatalf("editChannelNews(false): %v", err)
	}
	if got := findTGChannel(back.(*tg.Updates).Chats, ch.ID); got == nil || got.Left || got.InNews {
		t.Fatalf("channel back in chats = %+v, want member", got)
	}
	member, err := e.channels.GetParticipant(e.ctx, e.owner.ID, ch.ID, e.viewer.ID)
	if err != nil || member.Status != domain.ChannelMemberActive {
		t.Fatalf("viewer after back = %+v %v, want active member", member, err)
	}
	if _, subscribed, _ := e.feed.GetNewsSubscription(e.ctx, e.viewer.ID, ch.ID); subscribed {
		t.Fatal("back to chats kept the news subscription")
	}

	_, err = e.r.onChannelsEditChannelNews(e.as(e.owner.ID), &tg.ChannelsEditChannelNewsRequest{Channel: inputChannelOf(ch), News: true})
	wantTGError(t, err, "USER_CREATOR")

	private := e.channel("Private Moves", "")
	invite, err := e.channels.InviteToChannel(e.ctx, e.owner.ID, private.ID, []int64{e.viewer.ID}, 1700011001)
	if err != nil || invite.Channel.ID == 0 {
		t.Fatalf("invite viewer: %v", err)
	}
	_, err = e.r.onChannelsEditChannelNews(viewerCtx, &tg.ChannelsEditChannelNewsRequest{Channel: inputChannelOf(private), News: true})
	wantTGError(t, err, "CHANNEL_PRIVATE")
}

func TestFeedGetFeedOrderingAndExclusivePagination(t *testing.T) {
	e := newFeedTestEnv(t)
	a := e.channel("Feed A", "feed_a_order")
	b := e.channel("Feed B", "feed_b_order")
	if a.ID >= b.ID {
		t.Fatalf("channel ids %d/%d, want a < b", a.ID, b.ID)
	}
	e.post(a, "a-100", 1700011100)
	e.post(b, "b-150", 1700011150)
	e.post(a, "a-200", 1700011200)
	e.post(b, "b-200", 1700011200)
	e.post(b, "b-200-2", 1700011200)
	e.post(b, "b-300", 1700011300)
	if _, err := e.r.onChannelsJoinChannelForNews(e.as(e.viewer.ID), inputChannelOf(a)); err != nil {
		t.Fatalf("subscribe a: %v", err)
	}
	e.join(e.viewer.ID, b)

	all := feedPositions(t, e.getFeed(&tg.FeedGetFeedRequest{Limit: 100}).Messages)
	if len(all) != 6 {
		t.Fatalf("feed = %d posts, want 6", len(all))
	}
	if !sort.SliceIsSorted(all, func(i, j int) bool { return domain.CompareFeedPositions(all[i], all[j]) > 0 }) {
		t.Fatalf("feed not newest first: %+v", all)
	}
	// Same date: the smaller channel id is newer; same channel: larger id.
	if all[0].ChannelID != b.ID || all[1].ChannelID != a.ID || all[2].ChannelID != b.ID || all[3].ChannelID != b.ID || all[2].MsgID < all[3].MsgID {
		t.Fatalf("feed order = %+v", all)
	}

	var paged []domain.FeedPosition
	req := &tg.FeedGetFeedRequest{Limit: 2}
	for page := 0; page < 10; page++ {
		out := e.getFeed(req)
		if len(out.Messages) == 0 {
			break
		}
		got := feedPositions(t, out.Messages)
		paged = append(paged, got...)
		minPos, ok := out.GetMinPosition()
		if !ok {
			t.Fatalf("page %d has no min_position", page)
		}
		if domainFeedPosition(minPos) != got[len(got)-1] {
			t.Fatalf("page %d min_position = %+v, want oldest item %+v", page, minPos, got[len(got)-1])
		}
		req = &tg.FeedGetFeedRequest{Limit: 2}
		req.SetOffsetPosition(minPos)
	}
	if len(paged) != len(all) {
		t.Fatalf("paged = %+v, want %+v", paged, all)
	}
	for i := range all {
		if paged[i] != all[i] {
			t.Fatalf("paged[%d] = %+v, want %+v", i, paged[i], all[i])
		}
	}
	// The client asks for more than the server page cap: clamped, not rejected.
	if out := e.getFeed(&tg.FeedGetFeedRequest{Limit: 200}); len(out.Messages) != 6 {
		t.Fatalf("limit 200 = %d posts", len(out.Messages))
	}
}

func TestFeedSourcesFollowFoldersAndArchive(t *testing.T) {
	e := newFeedTestEnv(t)
	b := e.channel("Folder B", "folder_b_feed")
	c := e.channel("Folder C", "folder_c_feed")
	group, err := e.channels.CreateChannel(e.ctx, e.owner.ID, domain.CreateChannelRequest{Title: "Group", Megagroup: true, Date: 1700010000})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	e.post(b, "b", 1700011100)
	e.post(c, "c", 1700011200)
	e.join(e.viewer.ID, b)
	e.join(e.viewer.ID, c)
	e.join(e.viewer.ID, group.Channel)
	if _, err := e.channels.SendMessage(e.ctx, e.owner.ID, domain.SendChannelMessageRequest{ChannelID: group.Channel.ID, RandomID: 9, Message: "group chatter", Date: 1700011300}); err != nil {
		t.Fatalf("group post: %v", err)
	}
	if err := e.cstore.EditChannelPeerFolders(e.ctx, e.viewer.ID, []domain.FolderPeerUpdate{{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: c.ID}, FolderID: domain.DialogArchiveFolderID}}); err != nil {
		t.Fatalf("archive c: %v", err)
	}

	channelsOf := func(out *tg.FeedFeedMessages) map[int64]bool {
		got := map[int64]bool{}
		for _, pos := range feedPositions(t, out.Messages) {
			got[pos.ChannelID] = true
		}
		return got
	}
	if got := channelsOf(e.getFeed(&tg.FeedGetFeedRequest{Limit: 50})); !got[b.ID] || !got[c.ID] || got[group.Channel.ID] {
		t.Fatalf("default sources = %v, want b and c, never a group", got)
	}

	req := &tg.FeedGetFeedRequest{Limit: 50}
	req.SetSettings(tg.FeedSourcesSettings{ExcludeArchive: true})
	out := e.getFeed(req)
	if got := channelsOf(out); !got[b.ID] || got[c.ID] {
		t.Fatalf("exclude_archive sources = %v, want only b", got)
	}
	if !out.Settings.ExcludeArchive {
		t.Fatal("getFeed result settings lost exclude_archive")
	}
	settings, err := e.r.onFeedGetSettings(e.as(e.viewer.ID))
	if err != nil || !settings.ExcludeArchive {
		t.Fatalf("stored settings = %+v %v, want exclude_archive", settings, err)
	}

	if err := e.dialogs.SaveDialogFolder(e.ctx, e.viewer.ID, domain.DialogFolder{
		ID: 5, Title: "Only C",
		IncludePeers: []domain.DialogFolderPeer{{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: c.ID}, AccessHash: c.AccessHash}},
	}); err != nil {
		t.Fatalf("save folder: %v", err)
	}
	req = &tg.FeedGetFeedRequest{Limit: 50}
	sources := tg.FeedSourcesSettings{ExcludeArchive: false}
	sources.SetFilterIDs([]int{5})
	req.SetSettings(sources)
	out = e.getFeed(req)
	if got := channelsOf(out); got[b.ID] || !got[c.ID] {
		t.Fatalf("folder 5 sources = %v, want only c", got)
	}
	if len(out.Settings.FilterIDs) != 1 || out.Settings.FilterIDs[0] != 5 {
		t.Fatalf("settings filter_ids = %v, want [5]", out.Settings.FilterIDs)
	}
	// exclude_archive alone keeps the stored folders.
	req = &tg.FeedGetFeedRequest{Limit: 50}
	req.SetSettings(tg.FeedSourcesSettings{ExcludeArchive: false})
	if got := channelsOf(e.getFeed(req)); got[b.ID] || !got[c.ID] {
		t.Fatalf("sources after exclude_archive-only settings = %v, want folder kept", got)
	}
}

func TestFeedReadFeedStoresMarkAndReadsMemberChannels(t *testing.T) {
	e := newFeedTestEnv(t)
	b := e.channel("Read B", "read_b_feed")
	e.join(e.viewer.ID, b)
	first := e.post(b, "b1", 1700011100)
	second := e.post(b, "b2", 1700011200)
	e.post(b, "b3", 1700011300)
	before, err := e.channels.GetChannel(e.ctx, e.viewer.ID, b.ID)
	if err != nil {
		t.Fatalf("get channel: %v", err)
	}
	if before.Self.ReadInboxMaxID >= second || before.Dialog.ReadInboxMaxID >= second {
		t.Fatalf("read inbox before readFeed = %d/%d, want unread", before.Self.ReadInboxMaxID, before.Dialog.ReadInboxMaxID)
	}

	sent := domain.FeedPosition{Date: 1700011200, ChannelID: b.ID, MsgID: second}
	out, err := e.r.onFeedReadFeed(e.as(e.viewer.ID), &tg.FeedReadFeedRequest{FilterID: 0, MaxPosition: tgFeedPosition(sent)})
	if err != nil {
		t.Fatalf("readFeed: %v", err)
	}
	updates := out.(*tg.Updates)
	if len(updates.Updates) != 1 {
		t.Fatalf("readFeed updates = %+v", updates.Updates)
	}
	read, ok := updates.Updates[0].(*tg.UpdateReadFeed)
	if !ok || read.FilterID != 0 || domain.CompareFeedPositions(domainFeedPosition(read.MaxPosition), sent) < 0 {
		t.Fatalf("readFeed update = %T %+v, want updateReadFeed >= sent", updates.Updates[0], updates.Updates[0])
	}
	feed := e.getFeed(&tg.FeedGetFeedRequest{Limit: 1})
	mark, ok := feed.GetReadMaxPosition()
	if !ok || domainFeedPosition(mark) != sent {
		t.Fatalf("read_max_position = %+v %v, want %+v", mark, ok, sent)
	}
	view, err := e.channels.GetChannel(e.ctx, e.viewer.ID, b.ID)
	if err != nil {
		t.Fatalf("get channel: %v", err)
	}
	if view.Self.ReadInboxMaxID < second && view.Dialog.ReadInboxMaxID < second {
		t.Fatalf("member channel read inbox = %d/%d, want >= %d", view.Self.ReadInboxMaxID, view.Dialog.ReadInboxMaxID, second)
	}

	// An older mark never moves the stored one back.
	older := domain.FeedPosition{Date: 1700011100, ChannelID: b.ID, MsgID: first}
	out, err = e.r.onFeedReadFeed(e.as(e.viewer.ID), &tg.FeedReadFeedRequest{MaxPosition: tgFeedPosition(older)})
	if err != nil {
		t.Fatalf("readFeed older: %v", err)
	}
	if got := domainFeedPosition(out.(*tg.Updates).Updates[0].(*tg.UpdateReadFeed).MaxPosition); got != sent {
		t.Fatalf("older readFeed answered %+v, want stored %+v", got, sent)
	}
}

func TestFeedSettingsRoundTrip(t *testing.T) {
	e := newFeedTestEnv(t)
	ctx := e.as(e.viewer.ID)
	got, err := e.r.onFeedGetSettings(ctx)
	if err != nil || got.OpenAdded || got.ExpandedView || got.FilterIDs == nil {
		t.Fatalf("default settings = %+v %v", got, err)
	}
	if got, err = e.r.updateFeedSettings(ctx, func(s *domain.FeedSettings) { s.OpenAdded = true }); err != nil || !got.OpenAdded {
		t.Fatalf("setSelectedTab = %+v %v", got, err)
	}
	if got, err = e.r.updateFeedSettings(ctx, func(s *domain.FeedSettings) { s.ExpandedView = true }); err != nil || !got.ExpandedView || !got.OpenAdded {
		t.Fatalf("setExpandedView = %+v %v", got, err)
	}
	req := &tg.FeedSetForYouSettingsRequest{}
	req.SetTranslateToLang("uk")
	req.SetDoNotTranslateLangs([]string{"en", "en", "pl"})
	got, err = e.r.onFeedSetForYouSettings(ctx, req)
	if err != nil {
		t.Fatalf("setForYouSettings: %v", err)
	}
	if lang, _ := got.GetForYouTranslateToLang(); lang != "uk" {
		t.Fatalf("translate_to_lang = %q", lang)
	}
	if langs, _ := got.GetForYouDoNotTranslateLangs(); len(langs) != 2 {
		t.Fatalf("do_not_translate_langs = %v, want deduped [en pl]", langs)
	}
	// Without the langs flag the exceptions are kept; without the lang flag
	// translation is off.
	got, err = e.r.onFeedSetForYouSettings(ctx, &tg.FeedSetForYouSettingsRequest{})
	if err != nil {
		t.Fatalf("setForYouSettings(empty): %v", err)
	}
	if _, ok := got.GetForYouTranslateToLang(); ok {
		t.Fatalf("translate_to_lang kept after absent flag: %+v", got)
	}
	if langs, _ := got.GetForYouDoNotTranslateLangs(); len(langs) != 2 {
		t.Fatalf("do_not_translate_langs = %v, want kept", langs)
	}
	stored, err := e.r.onFeedGetSettings(ctx)
	if err != nil || !stored.OpenAdded || !stored.ExpandedView {
		t.Fatalf("stored settings = %+v %v", stored, err)
	}
}

func dispatchFeedRPC(t *testing.T, r *Router, userID int64, req bin.Encoder) (bin.Encoder, error) {
	t.Helper()
	var buf bin.Buffer
	if err := req.Encode(&buf); err != nil {
		t.Fatalf("encode %T: %v", req, err)
	}
	return r.Dispatch(WithUserID(context.Background(), userID), [8]byte{}, 0, &buf)
}

func wantBoolTrue(t *testing.T, name string, got bin.Encoder, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var buf bin.Buffer
	if err := got.Encode(&buf); err != nil {
		t.Fatalf("%s encode: %v", name, err)
	}
	value, err := tg.DecodeBool(&buf)
	if err != nil {
		t.Fatalf("%s = %T, want Bool: %v", name, got, err)
	}
	if _, ok := value.(*tg.BoolTrue); !ok {
		t.Fatalf("%s = %T, want boolTrue", name, value)
	}
}

func TestFeedMethodsNeverDenied(t *testing.T) {
	e := newFeedTestEnv(t)
	ch := e.channel("Hidden", "hidden_feed")
	uid := e.viewer.ID

	got, err := dispatchFeedRPC(t, e.r, uid, &tg.FeedGetForYouRequest{Limit: 20})
	if err != nil {
		t.Fatalf("getForYou: %v", err)
	}
	if fy, ok := got.(*tg.FeedForYouFeed); !ok || len(fy.Items) != 0 {
		t.Fatalf("getForYou = %T %+v", got, got)
	}
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedGetInterestCategoriesRequest{})
	if err != nil {
		t.Fatalf("getInterestCategories: %v", err)
	}
	if cats, ok := got.(*tg.FeedInterestCategories); !ok || len(cats.Categories) != len(feedInterestCatalog) || len(cats.Selected) != 0 {
		t.Fatalf("getInterestCategories = %T %+v", got, got)
	}
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedSetInterestCategoriesRequest{CategoryIDs: []int{1}})
	wantBoolTrue(t, "setInterestCategories", got, err)
	peer := &tg.InputPeerChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedLikePostRequest{Peer: peer, MsgID: 1})
	wantBoolTrue(t, "likePost", got, err)
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedDislikePostRequest{Peer: peer, MsgID: 1})
	wantBoolTrue(t, "dislikePost", got, err)
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.MessagesReportFeedEventsRequest{Events: []tg.InputFeedEvent{{Peer: peer, MsgID: 1, Action: "view", Surface: "added"}}})
	wantBoolTrue(t, "reportFeedEvents", got, err)

	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedSetChannelHiddenRequest{Channel: inputChannelOf(ch), Hidden: true})
	wantBoolTrue(t, "setChannelHidden", got, err)
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedGetHiddenChannelsRequest{Limit: 10})
	if err != nil {
		t.Fatalf("getHiddenChannels: %v", err)
	}
	hidden, ok := got.(*tg.FeedHiddenChannels)
	if !ok || hidden.Count != 1 || len(hidden.Items) != 1 || findTGChannel(hidden.Chats, ch.ID) == nil {
		t.Fatalf("getHiddenChannels = %T %+v", got, got)
	}
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedSetChannelHiddenRequest{Channel: inputChannelOf(ch), Hidden: false})
	wantBoolTrue(t, "unhide", got, err)
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedGetHiddenChannelsRequest{Limit: 10})
	if err != nil || got.(*tg.FeedHiddenChannels).Count != 0 {
		t.Fatalf("getHiddenChannels after unhide = %+v %v", got, err)
	}

	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedGetSponsoredMessagesRequest{})
	if err != nil {
		t.Fatalf("getSponsoredMessages: %v", err)
	}
	if _, ok := got.(*tg.MessagesSponsoredMessagesEmpty); !ok {
		t.Fatalf("getSponsoredMessages = %T", got)
	}
	_, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedTranslatePostsRequest{ToLang: "en"})
	var rpcErr *tgerr.Error
	if !errors.As(err, &rpcErr) || rpcErr.Type == "ACCESS_DENIED" || rpcErr.Type == "PREMIUM_ACCOUNT_REQUIRED" {
		t.Fatalf("translatePosts error = %v, want a plain error", err)
	}

	// Through the real dispatcher getFeed and getSettings work too.
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedGetFeedRequest{Limit: 10})
	if err != nil {
		t.Fatalf("dispatch getFeed: %v", err)
	}
	if _, ok := got.(*tg.FeedFeedMessages); !ok {
		t.Fatalf("dispatch getFeed = %T", got)
	}
	got, err = dispatchFeedRPC(t, e.r, uid, &tg.FeedGetSettingsRequest{})
	if err != nil {
		t.Fatalf("dispatch getSettings: %v", err)
	}
	if _, ok := got.(*tg.FeedSettings); !ok {
		t.Fatalf("dispatch getSettings = %T", got)
	}
}

func TestFeedWithoutStoreIsHarmless(t *testing.T) {
	r := New(Config{}, Deps{}, zaptest.NewLogger(t), fixedClock{now: time.Unix(1700020000, 0)})
	ctx := WithUserID(context.Background(), 42)
	out, err := r.onFeedGetFeed(ctx, &tg.FeedGetFeedRequest{Limit: 10})
	if err != nil {
		t.Fatalf("getFeed: %v", err)
	}
	if msgs, ok := out.(*tg.FeedFeedMessages); !ok || len(msgs.Messages) != 0 {
		t.Fatalf("getFeed = %T %+v", out, out)
	}
	pos := domain.FeedPosition{Date: 10, ChannelID: 3, MsgID: 4}
	upd, err := r.onFeedReadFeed(ctx, &tg.FeedReadFeedRequest{MaxPosition: tgFeedPosition(pos)})
	if err != nil {
		t.Fatalf("readFeed: %v", err)
	}
	if got := domainFeedPosition(upd.(*tg.Updates).Updates[0].(*tg.UpdateReadFeed).MaxPosition); got != pos {
		t.Fatalf("readFeed echo = %+v", got)
	}
	if _, err := r.onFeedGetSettings(ctx); err != nil {
		t.Fatalf("getSettings: %v", err)
	}
}
