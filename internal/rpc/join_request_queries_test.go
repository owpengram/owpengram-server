package rpc

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/proto"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// wave5-joinq: join request queries end to end on the in-memory stores.

type joinQueryRecordingSessions struct {
	*captureSessions
	mu     sync.Mutex
	pushes map[int64][]tg.UpdatesClass
}

func (s *joinQueryRecordingSessions) PushToUserExceptAuthKeySession(ctx context.Context, userID int64, excludeAuthKeyID [8]byte, excludeSessionID int64, t proto.MessageType, msg tg.UpdatesClass) (int, error) {
	s.mu.Lock()
	s.pushes[userID] = append(s.pushes[userID], msg)
	s.mu.Unlock()
	return s.captureSessions.PushToUserExceptAuthKeySession(ctx, userID, excludeAuthKeyID, excludeSessionID, t, msg)
}

func (s *joinQueryRecordingSessions) decisions(userID int64) []*tg.UpdateJoinChatWebViewDecision {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*tg.UpdateJoinChatWebViewDecision
	for _, msg := range s.pushes[userID] {
		updates, ok := msg.(*tg.Updates)
		if !ok {
			continue
		}
		for _, u := range updates.Updates {
			if d, ok := u.(*tg.UpdateJoinChatWebViewDecision); ok {
				out = append(out, d)
			}
		}
	}
	return out
}

type joinQueryFixture struct {
	botAPIReceiveFixture
	sessions *joinQueryRecordingSessions
	hash     string
	phone    int
	// createUser makes an applicant (memory or Postgres users).
	create func(phone string) (domain.User, error)
}

func newJoinQueryFixture(t *testing.T) *joinQueryFixture {
	t.Helper()
	f := &joinQueryFixture{botAPIReceiveFixture: newBotAPIReceiveFixture(t, false), phone: 15550009100}
	f.create = func(phone string) (domain.User, error) {
		return f.users.Create(f.ctx, domain.User{AccessHash: 7777, Phone: phone, FirstName: "Applicant"})
	}
	f.setupJoinQueries(t, memory.NewJoinRequestQueryStore())
	return f
}

// setupJoinQueries wires the store and records pushes, promotes the bot and
// exports a request_needed invite link.
func (f *joinQueryFixture) setupJoinQueries(t *testing.T, store JoinRequestQueryService) {
	t.Helper()
	old := joinRequestQueryAnswerTimeout
	oldPoll := joinRequestQueryPollInterval
	joinRequestQueryAnswerTimeout = 2 * time.Second
	joinRequestQueryPollInterval = 20 * time.Millisecond
	t.Cleanup(func() {
		joinRequestQueryAnswerTimeout = old
		joinRequestQueryPollInterval = oldPoll
	})
	base, _ := f.router.deps.Sessions.(*captureSessions)
	f.sessions = &joinQueryRecordingSessions{captureSessions: base, pushes: map[int64][]tg.UpdatesClass{}}
	f.router.deps.Sessions = f.sessions
	f.router.deps.JoinRequestQueries = store
	if _, err := f.channels.EditAdmin(f.ctx, f.owner.ID, domain.EditChannelAdminRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, MemberID: f.bot.ID,
		AdminRights: domain.ChannelAdminRights{InviteUsers: true}, Date: 30,
	}); err != nil {
		t.Fatalf("promote bot: %v", err)
	}
	invite, err := f.router.onMessagesExportChatInvite(WithUserID(f.ctx, f.owner.ID), &tg.MessagesExportChatInviteRequest{
		Peer:          &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		RequestNeeded: true,
	})
	if err != nil {
		t.Fatalf("export invite: %v", err)
	}
	f.hash, err = channelInviteHashFromLink(invite.(*tg.ChatInviteExported).Link)
	if err != nil {
		t.Fatalf("invite hash: %v", err)
	}
}

func (f *joinQueryFixture) newApplicant(t *testing.T) domain.User {
	t.Helper()
	f.phone++
	user, err := f.create(strconv.Itoa(f.phone))
	if err != nil {
		t.Fatalf("create applicant: %v", err)
	}
	return user
}

func (f *joinQueryFixture) setGuard(t *testing.T, bot tg.InputUserClass) error {
	t.Helper()
	req := &tg.ChannelsToggleJoinRequestRequest{
		Channel: &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		Enabled: true,
	}
	req.SetGuardBot(bot)
	_, err := f.router.onChannelsToggleJoinRequest(WithUserID(f.ctx, f.owner.ID), req)
	return err
}

func (f *joinQueryFixture) enableGuard(t *testing.T) {
	t.Helper()
	enabled := true
	if _, err := f.router.BotAPISetMySettings(f.ctx, f.bot.ID, domain.BotAPIMySettings{SupportsJoinRequestQueries: &enabled}); err != nil {
		t.Fatalf("setMySettings: %v", err)
	}
	if err := f.setGuard(t, inputUser(f.bot)); err != nil {
		t.Fatalf("set guard bot: %v", err)
	}
}

type joinCallResult struct {
	out tg.MessagesChatInviteJoinResultClass
	err error
}

// startJoin imports the invite as user in the background and returns the
// query id the guard bot got.
func (f *joinQueryFixture) startJoin(t *testing.T, user domain.User) (<-chan joinCallResult, int64) {
	t.Helper()
	done := make(chan joinCallResult, 1)
	go func() {
		out, err := f.router.onMessagesImportChatInvite(WithUserID(f.ctx, user.ID), f.hash)
		done <- joinCallResult{out, err}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, event := range botAPITestEvents(t, f.botAPIReceiveFixture) {
			if event.BotAPIEventKind != domain.BotAPIUpdateChatJoinRequest || event.BotAPIEvent == nil || event.BotAPIEvent.JoinRequest == nil {
				continue
			}
			if r := event.BotAPIEvent.JoinRequest; r.UserID == user.ID && r.QueryID != 0 {
				if !strings.HasSuffix(r.InviteLink, "+"+f.hash) {
					t.Fatalf("invite link = %q", r.InviteLink)
				}
				return done, r.QueryID
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the guard bot got no query for %d", user.ID)
	return nil, 0
}

func waitJoin(t *testing.T, done <-chan joinCallResult) joinCallResult {
	t.Helper()
	select {
	case res := <-done:
		return res
	case <-time.After(5 * time.Second):
		t.Fatal("the join call did not return")
	}
	return joinCallResult{}
}

func (f *joinQueryFixture) memberStatus(t *testing.T, userID int64) domain.ChannelMemberStatus {
	t.Helper()
	view, err := f.channels.GetChannel(f.ctx, userID, f.channel.ID)
	if err != nil {
		return ""
	}
	return view.Self.Status
}

func (f *joinQueryFixture) pendingRequesters(t *testing.T) map[int64]bool {
	t.Helper()
	list, err := f.router.onMessagesGetChatInviteImporters(WithUserID(f.ctx, f.owner.ID), &tg.MessagesGetChatInviteImportersRequest{
		Requested:  true,
		Peer:       &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		OffsetUser: &tg.InputUserEmpty{},
		Limit:      50,
	})
	if err != nil {
		t.Fatalf("importers: %v", err)
	}
	out := map[int64]bool{}
	for _, importer := range list.Importers {
		out[importer.UserID] = true
	}
	return out
}

func TestJoinRequestQueryGuardBotSetup(t *testing.T) {
	f := newJoinQueryFixture(t)
	// The bot must turn join request queries on first.
	if err := f.setGuard(t, inputUser(f.bot)); !tgerr.Is(err, "BOT_INVALID") {
		t.Fatalf("guard without the setting = %v", err)
	}
	f.enableGuard(t)
	if u, ok := f.router.tgUsersForIDs(f.ctx, f.owner.ID, []int64{f.bot.ID})[0].(*tg.User); !ok || !u.BotGuard {
		t.Fatalf("user.bot_guard not set: %+v", u)
	}
	full, err := f.router.onChannelsGetFullChannel(WithUserID(f.ctx, f.owner.ID), &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash})
	if err != nil {
		t.Fatalf("full channel: %v", err)
	}
	if id, ok := full.FullChat.(*tg.ChannelFull).GetGuardBotID(); !ok || id != f.bot.ID {
		t.Fatalf("guard_bot_id = %d %v", id, ok)
	}
	found := false
	for _, u := range full.Users {
		if u.(*tg.User).ID == f.bot.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("the guard bot is not in users")
	}
	info, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, -botAPIChannelChatIDBase-f.channel.ID)
	if err != nil || info.GuardBot == nil || info.GuardBot.ID != f.bot.ID {
		t.Fatalf("getChat guard_bot = %+v %v", info.GuardBot, err)
	}
	// A plain member is not an administrator: no guard bot for them, and they
	// cannot name one.
	member := f.newApplicant(t)
	if err := f.setGuard(t, &tg.InputUserEmpty{}); err != nil {
		t.Fatalf("clear guard: %v", err)
	}
	if full, err := f.router.onChannelsGetFullChannel(WithUserID(f.ctx, f.owner.ID), &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}); err != nil {
		t.Fatalf("full channel: %v", err)
	} else if _, ok := full.FullChat.(*tg.ChannelFull).GetGuardBotID(); ok {
		t.Fatal("guard_bot_id after clearing")
	}
	// Without a guard bot the request goes to the administrators as before.
	if _, err := f.router.onMessagesImportChatInvite(WithUserID(f.ctx, member.ID), f.hash); !tgerr.Is(err, "INVITE_REQUEST_SENT") {
		t.Fatalf("join without guard = %v", err)
	}
}

func TestJoinRequestQueryApproveDeclineQueue(t *testing.T) {
	runJoinRequestQueryApproveDeclineQueue(t, newJoinQueryFixture(t))
}

func runJoinRequestQueryApproveDeclineQueue(t *testing.T, f *joinQueryFixture) {
	f.enableGuard(t)

	// approve: the join call answers chatInviteJoinResultOk and the user is in.
	alice := f.newApplicant(t)
	done, queryID := f.startJoin(t, alice)
	if f.pendingRequesters(t)[alice.ID] != true {
		t.Fatal("the request is not recorded while the bot decides")
	}
	if ok, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.bot.ID, strconv.FormatInt(queryID, 10), "approve"); err != nil || !ok {
		t.Fatalf("approve: %v", err)
	}
	res := waitJoin(t, done)
	if _, ok := res.out.(*tg.MessagesChatInviteJoinResultOk); !ok || res.err != nil {
		t.Fatalf("approved join = %#v %v", res.out, res.err)
	}
	if status := f.memberStatus(t, alice.ID); status != domain.ChannelMemberActive {
		t.Fatalf("approved member status = %q", status)
	}
	// The query is answered: a second answer fails like Telegram.
	if _, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.bot.ID, strconv.FormatInt(queryID, 10), "decline"); err == nil || err.Error() != "QUERY_ID_INVALID" {
		t.Fatalf("second answer = %v", err)
	}

	// decline: the join call fails and the request is gone.
	bob := f.newApplicant(t)
	done, queryID = f.startJoin(t, bob)
	if _, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.bot.ID, strconv.FormatInt(queryID, 10), "decline"); err != nil {
		t.Fatalf("decline: %v", err)
	}
	if res := waitJoin(t, done); !tgerr.Is(res.err, "CHANNEL_PRIVATE") {
		t.Fatalf("declined join = %#v %v", res.out, res.err)
	}
	if f.pendingRequesters(t)[bob.ID] || f.memberStatus(t, bob.ID) == domain.ChannelMemberActive {
		t.Fatal("a declined user is pending or a member")
	}

	// queue: INVITE_REQUEST_SENT, the request stays for the administrators,
	// who are told now.
	carol := f.newApplicant(t)
	done, queryID = f.startJoin(t, carol)
	pushedBefore := len(f.sessions.pushes[f.owner.ID])
	if _, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.bot.ID, strconv.FormatInt(queryID, 10), "queue"); err != nil {
		t.Fatalf("queue: %v", err)
	}
	if res := waitJoin(t, done); !tgerr.Is(res.err, "INVITE_REQUEST_SENT") {
		t.Fatalf("queued join = %#v %v", res.out, res.err)
	}
	if !f.pendingRequesters(t)[carol.ID] {
		t.Fatal("a queued request left the pending list")
	}
	f.sessions.mu.Lock()
	pushedAfter := len(f.sessions.pushes[f.owner.ID])
	f.sessions.mu.Unlock()
	if pushedAfter <= pushedBefore {
		t.Fatal("the administrators were not told about the queued request")
	}
	// The administrator decides it later as usual.
	if _, err := f.router.onMessagesHideChatJoinRequest(WithUserID(f.ctx, f.owner.ID), &tg.MessagesHideChatJoinRequestRequest{
		Peer: &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}, UserID: inputUser(carol), Approved: true,
	}); err != nil {
		t.Fatalf("admin approve: %v", err)
	}
	if status := f.memberStatus(t, carol.ID); status != domain.ChannelMemberActive {
		t.Fatalf("queued then approved status = %q", status)
	}

	// Unknown, malformed and foreign query ids.
	for _, id := range []string{"12345", "x", "0"} {
		if _, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.bot.ID, id, "approve"); err == nil || err.Error() != "QUERY_ID_INVALID" {
			t.Fatalf("query %q = %v", id, err)
		}
	}
	dave := f.newApplicant(t)
	done, queryID = f.startJoin(t, dave)
	if _, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.owner.ID, strconv.FormatInt(queryID, 10), "approve"); err == nil || err.Error() != "QUERY_ID_INVALID" {
		t.Fatalf("another account answered: %v", err)
	}
	if _, err := f.router.onBotsSetJoinChatResults(WithUserID(f.ctx, f.bot.ID), &tg.BotsSetJoinChatResultsRequest{QueryID: queryID, Result: &tg.JoinChatBotResultApproved{}}); err != nil {
		t.Fatalf("MTProto approve: %v", err)
	}
	if res := waitJoin(t, done); res.err != nil {
		t.Fatalf("MTProto approved join = %v", res.err)
	}
}

func TestJoinRequestQueryTimeout(t *testing.T) {
	f := newJoinQueryFixture(t)
	f.enableGuard(t)
	joinRequestQueryAnswerTimeout = 200 * time.Millisecond
	erin := f.newApplicant(t)
	done, queryID := f.startJoin(t, erin)
	if res := waitJoin(t, done); !tgerr.Is(res.err, "INVITE_REQUEST_SENT") {
		t.Fatalf("unanswered join = %v", res.err)
	}
	if !f.pendingRequesters(t)[erin.ID] {
		t.Fatal("an unanswered request left the pending list")
	}
	if _, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.bot.ID, strconv.FormatInt(queryID, 10), "approve"); err == nil || err.Error() != "QUERY_ID_INVALID" {
		t.Fatalf("late answer = %v", err)
	}
	// Asking again does not bother the bot: the request is with the admins.
	if _, err := f.router.onMessagesImportChatInvite(WithUserID(f.ctx, erin.ID), f.hash); !tgerr.Is(err, "INVITE_REQUEST_SENT") {
		t.Fatalf("second join = %v", err)
	}
}

func TestJoinRequestQueryWebApp(t *testing.T) {
	runJoinRequestQueryWebApp(t, newJoinQueryFixture(t))
}

func runJoinRequestQueryWebApp(t *testing.T, f *joinQueryFixture) {
	f.enableGuard(t)
	frank := f.newApplicant(t)
	done, queryID := f.startJoin(t, frank)
	id := strconv.FormatInt(queryID, 10)
	if _, err := f.router.BotAPISendChatJoinRequestWebApp(f.ctx, f.bot.ID, id, "http://example.com/app"); err == nil || err.Error() != "BOTAPI_WEB_APP_URL_INVALID" {
		t.Fatalf("http web app = %v", err)
	}
	if _, err := f.router.BotAPISendChatJoinRequestWebApp(f.ctx, f.bot.ID, id, "https://example.com/app?x=1"); err != nil {
		t.Fatalf("send web app: %v", err)
	}
	res := waitJoin(t, done)
	webView, ok := res.out.(*tg.MessagesChatInviteJoinResultWebView)
	if !ok || res.err != nil || webView.BotID != f.bot.ID || webView.QueryID != queryID || len(webView.Users) != 1 {
		t.Fatalf("web app join = %#v %v", res.out, res.err)
	}
	// Asking again while the request is pending answers like before.
	if _, err := f.router.onMessagesImportChatInvite(WithUserID(f.ctx, frank.ID), f.hash); !tgerr.Is(err, "INVITE_REQUEST_SENT") {
		t.Fatalf("join again: %v", err)
	}
	// Only the applicant opens it.
	request := &tg.MessagesRequestChatJoinWebViewRequest{QueryID: queryID, Platform: "android"}
	if _, err := f.router.onMessagesRequestChatJoinWebView(WithUserID(f.ctx, f.owner.ID), request); !tgerr.Is(err, "QUERY_ID_INVALID") {
		t.Fatalf("someone else opened it: %v", err)
	}
	view, err := f.router.onMessagesRequestChatJoinWebView(WithUserID(f.ctx, frank.ID), request)
	if err != nil {
		t.Fatalf("open mini app: %v", err)
	}
	if got, ok := view.GetQueryID(); !ok || got != queryID {
		t.Fatalf("webViewResultUrl.query_id = %d %v", got, ok)
	}
	parsed, _ := url.Parse(view.URL)
	if parsed.Host != "example.com" || parsed.Query().Get("x") != "1" {
		t.Fatalf("url = %s", view.URL)
	}
	fragment, _ := url.ParseQuery(parsed.EscapedFragment())
	initData, _ := url.ParseQuery(fragment.Get("tgWebAppData"))
	if initData.Get("chat_join_request_query_id") != id || initData.Get("hash") == "" || !strings.Contains(initData.Get("chat"), `"type":"supergroup"`) ||
		!strings.Contains(initData.Get("user"), `"id":`+strconv.FormatInt(frank.ID, 10)) || fragment.Get("tgWebAppPlatform") != "android" {
		t.Fatalf("init data = %v", initData)
	}
	check := url.Values{}
	for k, v := range initData {
		if k != "hash" {
			check[k] = v
		}
	}
	if webViewInitDataHash(check, domain.FormatBotToken(f.bot.ID, "secret")) != initData.Get("hash") {
		t.Fatal("init data hash does not verify with the bot token")
	}
	// Android keeps it open with prolongWebView and the join query id.
	prolong := &tg.MessagesProlongWebViewRequest{Peer: &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}, Bot: inputUser(f.bot), QueryID: queryID}
	if ok, err := f.router.onMessagesProlongWebView(WithUserID(f.ctx, frank.ID), prolong); err != nil || !ok {
		t.Fatalf("prolong: %v %v", ok, err)
	}
	// The bot decides when the user is done; the user hears it.
	if _, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.bot.ID, id, "approve"); err != nil {
		t.Fatalf("approve after web app: %v", err)
	}
	if status := f.memberStatus(t, frank.ID); status != domain.ChannelMemberActive {
		t.Fatalf("status = %q", status)
	}
	decisions := f.sessions.decisions(frank.ID)
	if len(decisions) != 1 || decisions[0].QueryID != queryID {
		t.Fatalf("decisions = %+v", decisions)
	}
	if _, ok := decisions[0].Result.(*tg.JoinChatBotResultApproved); !ok {
		t.Fatalf("decision = %#v", decisions[0].Result)
	}
	if peer, ok := decisions[0].Peer.(*tg.PeerChannel); !ok || peer.ChannelID != f.channel.ID {
		t.Fatalf("decision peer = %#v", decisions[0].Peer)
	}
	// Closed: no more answers, no mini app, no prolong.
	if _, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.bot.ID, id, "queue"); err == nil || err.Error() != "QUERY_ID_INVALID" {
		t.Fatalf("answer after close = %v", err)
	}
	if _, err := f.router.onMessagesRequestChatJoinWebView(WithUserID(f.ctx, frank.ID), request); !tgerr.Is(err, "QUERY_ID_INVALID") {
		t.Fatalf("open after close = %v", err)
	}
	if _, err := f.router.onMessagesProlongWebView(WithUserID(f.ctx, frank.ID), prolong); !tgerr.Is(err, "QUERY_ID_INVALID") {
		t.Fatalf("prolong after close = %v", err)
	}

	// An administrator dismissing the request while the mini app is open
	// closes the query; the user hears "declined".
	gina := f.newApplicant(t)
	done, queryID = f.startJoin(t, gina)
	if _, err := f.router.onBotsSetJoinChatResults(WithUserID(f.ctx, f.bot.ID), &tg.BotsSetJoinChatResultsRequest{QueryID: queryID, Result: &tg.JoinChatBotResultWebView{URL: "https://example.com/app"}}); err != nil {
		t.Fatalf("MTProto web app: %v", err)
	}
	if res := waitJoin(t, done); res.err != nil {
		t.Fatalf("web app join = %v", res.err)
	}
	if _, err := f.router.onMessagesHideChatJoinRequest(WithUserID(f.ctx, f.owner.ID), &tg.MessagesHideChatJoinRequestRequest{
		Peer: &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}, UserID: inputUser(gina),
	}); err != nil {
		t.Fatalf("admin dismiss: %v", err)
	}
	if d := f.sessions.decisions(gina.ID); len(d) != 1 {
		t.Fatalf("decisions = %+v", d)
	} else if _, ok := d[0].Result.(*tg.JoinChatBotResultDeclined); !ok {
		t.Fatalf("decision = %#v", d[0].Result)
	}
	if _, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.bot.ID, strconv.FormatInt(queryID, 10), "approve"); err == nil || err.Error() != "QUERY_ID_INVALID" {
		t.Fatalf("answer after admin = %v", err)
	}
	if f.memberStatus(t, gina.ID) == domain.ChannelMemberActive {
		t.Fatal("dismissed user is a member")
	}
}

// A public group: naming the guard bot also turns join requests on, and
// channels.joinChannel goes through the bot.
func TestJoinRequestQueryPublicGroup(t *testing.T) {
	f := newJoinQueryFixture(t)
	if _, err := f.channels.UpdateUsername(f.ctx, f.owner.ID, domain.UpdateChannelUsernameRequest{UserID: f.owner.ID, ChannelID: f.channel.ID, Username: "guardedgroup"}); err != nil {
		t.Fatalf("username: %v", err)
	}
	f.enableGuard(t)
	view, err := f.channels.GetChannel(f.ctx, f.owner.ID, f.channel.ID)
	if err != nil || !view.Channel.JoinRequest {
		t.Fatalf("join_request after naming a guard bot = %v %v", view.Channel.JoinRequest, err)
	}
	hank := f.newApplicant(t)
	done := make(chan joinCallResult, 1)
	go func() {
		out, err := f.router.onChannelsJoinChannel(WithUserID(f.ctx, hank.ID), &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash})
		done <- joinCallResult{out, err}
	}()
	var queryID int64
	for deadline := time.Now().Add(2 * time.Second); queryID == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for _, event := range botAPITestEvents(t, f.botAPIReceiveFixture) {
			if r := event.BotAPIEvent; r != nil && r.JoinRequest != nil && r.JoinRequest.UserID == hank.ID && r.JoinRequest.QueryID != 0 {
				if r.JoinRequest.InviteLink != "" {
					t.Fatalf("public join has an invite link: %q", r.JoinRequest.InviteLink)
				}
				queryID = r.JoinRequest.QueryID
			}
		}
	}
	if queryID == 0 {
		t.Fatal("no query for the public join")
	}
	if _, err := f.router.BotAPIAnswerChatJoinRequestQuery(f.ctx, f.bot.ID, strconv.FormatInt(queryID, 10), "approve"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if res := waitJoin(t, done); res.err != nil {
		t.Fatalf("public join = %v", res.err)
	}
	if status := f.memberStatus(t, hank.ID); status != domain.ChannelMemberActive {
		t.Fatalf("status = %q", status)
	}
}
