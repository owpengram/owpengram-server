package rpc

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appaccount "telesrv/internal/app/account"
	appcontacts "telesrv/internal/app/contacts"
	appdialogs "telesrv/internal/app/dialogs"
	appmessages "telesrv/internal/app/messages"
	appprivacy "telesrv/internal/app/privacy"
	appstories "telesrv/internal/app/stories"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func wantTGErr(t *testing.T, what string, err error, code int, msg string) {
	t.Helper()
	if err == nil || !tgerr.Is(err, msg) {
		t.Fatalf("%s err = %v, want %d %s", what, err, code, msg)
	}
	var rpcErr *tgerr.Error
	if errors.As(err, &rpcErr) && rpcErr.Code != code {
		t.Fatalf("%s err code = %d, want %d (%v)", what, rpcErr.Code, code, err)
	}
}

// --- Item 1: stories ---------------------------------------------------------

func TestStoriesStealthModeIsPremiumOnlyWithRealTimers(t *testing.T) {
	ctx := context.Background()
	const now = 1700000100
	userStore := memory.NewUserStore()
	owner, _ := userStore.Create(ctx, domain.User{AccessHash: 1, Phone: "15550031001", FirstName: "Owner"})
	viewer, _ := userStore.Create(ctx, domain.User{AccessHash: 2, Phone: "15550031002", FirstName: "Viewer", PremiumUntil: now + 86400})
	plain, _ := userStore.Create(ctx, domain.User{AccessHash: 3, Phone: "15550031003", FirstName: "Plain"})
	ownerPeer := domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}
	storyStore := memory.NewStoryStore()
	for id := 1; id <= 3; id++ {
		if _, err := storyStore.UpsertStory(ctx, domain.UpsertStoryRequest{Story: domain.Story{
			Owner: ownerPeer, ID: id, Date: now - 5000, ExpireDate: now + 80000, Public: true,
		}}); err != nil {
			t.Fatalf("upsert story %d: %v", id, err)
		}
	}
	stories := appstories.NewService(storyStore)
	r := New(Config{}, Deps{Stories: stories, Users: appusers.NewService(userStore)}, zaptest.NewLogger(t), fixedClock{now: time.Unix(now, 0)})

	if _, err := stories.IncrementViews(ctx, viewer.ID, ownerPeer, []int{1}, now-1000); err != nil {
		t.Fatalf("old view: %v", err)
	}
	if _, err := stories.IncrementViews(ctx, viewer.ID, ownerPeer, []int{2}, now-100); err != nil {
		t.Fatalf("recent view: %v", err)
	}

	both := &tg.StoriesActivateStealthModeRequest{}
	both.SetPast(true)
	both.SetFuture(true)
	if _, err := r.onStoriesActivateStealthMode(WithUserID(ctx, plain.ID), both); err == nil || !tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED") {
		t.Fatalf("non-premium activation err = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}
	if mode, _ := storyStore.GetStoryStealthMode(ctx, plain.ID); mode != (domain.StoryStealthMode{}) {
		t.Fatalf("refused activation stored %+v", mode)
	}

	stealthFrom := func(updates tg.UpdatesClass) tg.StoriesStealthMode {
		t.Helper()
		u, ok := updates.(*tg.Updates)
		if !ok || len(u.Updates) != 1 {
			t.Fatalf("activation result = %#v, want one update", updates)
		}
		upd, ok := u.Updates[0].(*tg.UpdateStoriesStealthMode)
		if !ok {
			t.Fatalf("activation update = %T, want updateStoriesStealthMode", u.Updates[0])
		}
		return upd.StealthMode
	}
	got, err := r.onStoriesActivateStealthMode(WithUserID(ctx, viewer.ID), both)
	if err != nil {
		t.Fatalf("premium activation: %v", err)
	}
	mode := stealthFrom(got)
	active, okA := mode.GetActiveUntilDate()
	cooldown, okC := mode.GetCooldownUntilDate()
	if !okA || active != now+1500 || !okC || cooldown != now+10800 {
		t.Fatalf("stealth mode = %+v, want active now+1500 cooldown now+10800", mode)
	}

	// past: the view from the last 300 s is gone, the older one stays.
	list, err := storyStore.GetStoriesByID(ctx, owner.ID, ownerPeer, []int{1, 2}, now)
	if err != nil {
		t.Fatalf("get stories: %v", err)
	}
	for _, story := range list.Stories {
		want := map[int]int{1: 1, 2: 0}[story.ID]
		if story.Views.ViewsCount != want {
			t.Fatalf("story %d views = %d, want %d", story.ID, story.Views.ViewsCount, want)
		}
	}

	// future: no views recorded until active_until.
	if n, err := stories.IncrementViews(ctx, viewer.ID, ownerPeer, []int{3}, now+10); err != nil || n != 0 {
		t.Fatalf("view during stealth = %d, %v; want 0", n, err)
	}
	if n, err := stories.IncrementViews(ctx, viewer.ID, ownerPeer, []int{3}, now+1500); err != nil || n != 1 {
		t.Fatalf("view after stealth = %d, %v; want 1", n, err)
	}

	// cooldown: a repeated call is a no-op returning the current state.
	again, err := r.onStoriesActivateStealthMode(WithUserID(ctx, viewer.ID), both)
	if err != nil {
		t.Fatalf("activation in cooldown: %v", err)
	}
	if m := stealthFrom(again); m.ActiveUntilDate != now+1500 || m.CooldownUntilDate != now+10800 {
		t.Fatalf("activation in cooldown = %+v, want unchanged", m)
	}

	// getAllStories carries the stored state.
	all, err := r.onStoriesGetAllStories(WithUserID(ctx, viewer.ID), &tg.StoriesGetAllStoriesRequest{})
	if err != nil {
		t.Fatalf("getAllStories: %v", err)
	}
	feed, ok := all.(*tg.StoriesAllStories)
	if !ok {
		t.Fatalf("getAllStories = %T, want stories.allStories", all)
	}
	if feed.StealthMode.ActiveUntilDate != now+1500 || feed.StealthMode.CooldownUntilDate != now+10800 {
		t.Fatalf("getAllStories stealth = %+v, want active now+1500 cooldown now+10800", feed.StealthMode)
	}
	// Others see no stealth state.
	plainAll, err := r.onStoriesGetAllStories(WithUserID(ctx, plain.ID), &tg.StoriesGetAllStoriesRequest{})
	if err != nil {
		t.Fatalf("plain getAllStories: %v", err)
	}
	if s := plainAll.(*tg.StoriesAllStories).StealthMode; s.ActiveUntilDate != 0 || s.CooldownUntilDate != 0 {
		t.Fatalf("plain stealth = %+v, want empty", s)
	}

	// Expired timers drop out of the reported state.
	later := New(Config{}, Deps{Stories: stories, Users: appusers.NewService(userStore)}, zaptest.NewLogger(t), fixedClock{now: time.Unix(now+1600, 0)})
	if m := later.storyStealthModeFor(ctx, viewer.ID); m.ActiveUntilDate != 0 || m.CooldownUntilDate != now+10800 {
		t.Fatalf("stealth after future period = %+v, want cooldown only", m)
	}
}

func TestStoriesViewsListOfExpiredStoryNeedsPremiumAuthor(t *testing.T) {
	ctx := context.Background()
	const date = 1700000000
	const expire = date + 86400
	const now = expire + domain.StoryViewersListGracePeriod + 60
	userStore := memory.NewUserStore()
	plainAuthor, _ := userStore.Create(ctx, domain.User{AccessHash: 1, Phone: "15550032001", FirstName: "Plain"})
	premiumAuthor, _ := userStore.Create(ctx, domain.User{AccessHash: 2, Phone: "15550032002", FirstName: "Premium", PremiumUntil: now + 86400})
	v1, _ := userStore.Create(ctx, domain.User{AccessHash: 3, Phone: "15550032003", FirstName: "V1"})
	v2, _ := userStore.Create(ctx, domain.User{AccessHash: 4, Phone: "15550032004", FirstName: "V2"})
	storyStore := memory.NewStoryStore()
	for _, author := range []domain.User{plainAuthor, premiumAuthor} {
		peer := domain.Peer{Type: domain.PeerTypeUser, ID: author.ID}
		if _, err := storyStore.UpsertStory(ctx, domain.UpsertStoryRequest{Story: domain.Story{
			Owner: peer, ID: 1, Date: date, ExpireDate: expire, Public: true,
		}}); err != nil {
			t.Fatalf("upsert: %v", err)
		}
		for _, v := range []domain.User{v1, v2} {
			if _, err := storyStore.IncrementViews(ctx, v.ID, peer, []int{1}, date+10); err != nil {
				t.Fatalf("view: %v", err)
			}
		}
		if _, err := storyStore.SetReaction(ctx, v2.ID, peer, 1, &domain.MessageReaction{Type: domain.MessageReactionEmoji, Emoticon: "👍"}, date+20); err != nil {
			t.Fatalf("react: %v", err)
		}
	}
	r := New(Config{}, Deps{Stories: appstories.NewService(storyStore), Users: appusers.NewService(userStore)}, zaptest.NewLogger(t), fixedClock{now: time.Unix(now, 0)})
	viewsOf := func(author domain.User) *tg.StoriesStoryViewsList {
		t.Helper()
		out, err := r.onStoriesGetStoryViewsList(WithUserID(ctx, author.ID), &tg.StoriesGetStoryViewsListRequest{
			Peer: &tg.InputPeerSelf{}, ID: 1, Limit: 50,
		})
		if err != nil {
			t.Fatalf("views list of %d: %v", author.ID, err)
		}
		return out
	}
	plain := viewsOf(plainAuthor)
	if len(plain.Views) != 1 || plain.ViewsCount != 2 {
		t.Fatalf("non-premium expired list = %d views (views_count %d), want only the reaction, views_count 2", len(plain.Views), plain.ViewsCount)
	}
	if view, ok := plain.Views[0].(*tg.StoryView); !ok || view.UserID != v2.ID {
		t.Fatalf("non-premium expired list = %#v, want v2's reaction", plain.Views[0])
	}
	if premium := viewsOf(premiumAuthor); len(premium.Views) != 2 || premium.ViewsCount != 2 {
		t.Fatalf("premium expired list = %d views (views_count %d), want full 2", len(premium.Views), premium.ViewsCount)
	}
}

// --- Item 2: last-seen reciprocity ----------------------------------------

func newReciprocityRouter(t *testing.T, alicePremium bool) (*Router, *appprivacy.Service, domain.User, domain.User) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	userStore := memory.NewUserStore()
	aliceInput := domain.User{AccessHash: 11, Phone: "15550033001", FirstName: "Alice", LastSeenAt: int(now.Add(-time.Minute).Unix())}
	if alicePremium {
		aliceInput.PremiumUntil = int(now.Add(time.Hour).Unix())
	}
	alice, err := userStore.Create(ctx, aliceInput)
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := userStore.Create(ctx, domain.User{AccessHash: 22, Phone: "15550033002", FirstName: "Bob", LastSeenAt: int(now.Add(-time.Minute).Unix())})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	contacts := memory.NewContactStore()
	privacy := appprivacy.NewService(memory.NewPrivacyStore(), contacts)
	users := appusers.NewService(userStore, appusers.WithContactStore(contacts), appusers.WithPrivacyEvaluator(privacy))
	privacy.ConfigureReadModels(users, nil)
	r := New(Config{}, Deps{Privacy: privacy, Users: users}, zaptest.NewLogger(t), clock.System)
	return r, privacy, alice, bob
}

func TestLastSeenReciprocityGivesApproximateStatusByMe(t *testing.T) {
	ctx := context.Background()
	hideFrom := func(privacy *appprivacy.Service, owner int64, rules ...domain.PrivacyRule) {
		t.Helper()
		if _, err := privacy.SetRules(ctx, owner, domain.PrivacyKeyStatusTimestamp, rules); err != nil {
			t.Fatalf("set status privacy: %v", err)
		}
	}
	projectedStatus := func(r *Router, viewer, target int64) domain.UserStatus {
		t.Helper()
		u, found, err := r.deps.Users.ByID(ctx, viewer, target)
		if err != nil || !found {
			t.Fatalf("project %d for %d: %v found=%v", target, viewer, err, found)
		}
		return u.Status
	}

	t.Run("viewer hides own last seen", func(t *testing.T) {
		r, privacy, alice, bob := newReciprocityRouter(t, false)
		hideFrom(privacy, alice.ID, domain.PrivacyRule{Kind: domain.PrivacyRuleDisallowAll})
		// Alice hides hers: she gets only Bob's approximate status, by_me.
		if st := projectedStatus(r, alice.ID, bob.ID); st.Kind != domain.UserStatusRecently || !st.ByMe {
			t.Fatalf("alice sees bob = %+v, want recently by_me", st)
		}
		if r.statusTimestampVisibleToViewer(ctx, []int64{bob.ID}, alice.ID)[bob.ID] {
			t.Fatal("bob's exact status visible to alice despite reciprocity")
		}
		if !r.statusHiddenByMeForViewer(ctx, []int64{bob.ID}, alice.ID)[bob.ID] {
			t.Fatal("statusHiddenByMeForViewer(bob, alice) = false, want true")
		}
		// Bob (owner side hidden by Alice): approximate, but not by_me.
		if st := projectedStatus(r, bob.ID, alice.ID); st.Kind != domain.UserStatusRecently || st.ByMe {
			t.Fatalf("bob sees alice = %+v, want recently without by_me", st)
		}
		if r.statusHiddenByMeForViewer(ctx, []int64{alice.ID}, bob.ID)[alice.ID] {
			t.Fatal("bob's view of alice marked by_me")
		}
		// Wire form carries by_me.
		if s, ok := tgUserStatus(domain.UserStatus{Kind: domain.UserStatusRecently, ByMe: true}).(*tg.UserStatusRecently); !ok || !s.ByMe {
			t.Fatalf("tgUserStatus by_me = %#v", s)
		}
	})

	t.Run("hidden from someone else only", func(t *testing.T) {
		r, privacy, alice, bob := newReciprocityRouter(t, false)
		hideFrom(privacy, alice.ID, domain.PrivacyRule{Kind: domain.PrivacyRuleDisallowUsers, UserIDs: []int64{bob.ID + 1000}}, domain.PrivacyRule{Kind: domain.PrivacyRuleAllowAll})
		if !r.statusTimestampVisibleToViewer(ctx, []int64{bob.ID}, alice.ID)[bob.ID] {
			t.Fatal("bob's status hidden from alice though alice shows hers to bob")
		}
		if st := projectedStatus(r, alice.ID, bob.ID); st.ByMe {
			t.Fatalf("alice sees bob = %+v, want no by_me", st)
		}
	})

	t.Run("both hide", func(t *testing.T) {
		r, privacy, alice, bob := newReciprocityRouter(t, false)
		hideFrom(privacy, alice.ID, domain.PrivacyRule{Kind: domain.PrivacyRuleDisallowAll})
		hideFrom(privacy, bob.ID, domain.PrivacyRule{Kind: domain.PrivacyRuleDisallowAll})
		// Bob's own rule wins: approximate, no by_me (Premium wouldn't help).
		if st := projectedStatus(r, alice.ID, bob.ID); st.ByMe || st.Kind != domain.UserStatusRecently {
			t.Fatalf("alice sees bob = %+v, want recently without by_me", st)
		}
	})

	t.Run("premium is exempt", func(t *testing.T) {
		r, privacy, alice, bob := newReciprocityRouter(t, true)
		hideFrom(privacy, alice.ID, domain.PrivacyRule{Kind: domain.PrivacyRuleDisallowAll})
		if !r.statusTimestampVisibleToViewer(ctx, []int64{bob.ID}, alice.ID)[bob.ID] {
			t.Fatal("premium alice lost bob's exact status")
		}
		u, found, err := r.deps.Users.ByID(ctx, alice.ID, bob.ID)
		if err != nil || !found || u.Status.ByMe || u.LastSeenAt == 0 {
			t.Fatalf("premium alice sees bob = %+v (last seen %d), %v; want exact status", u.Status, u.LastSeenAt, err)
		}
	})
}

// --- Item 3: read time --------------------------------------------------------

type tooOldMessages struct{ *captureMessages }

func (tooOldMessages) GetOutboxReadDate(context.Context, int64, domain.OutboxReadDateRequest) (int, error) {
	return 0, domain.ErrMessageTooOld
}

func TestMessagesGetOutboxReadDatePrivacyMatrix(t *testing.T) {
	ctx := context.Background()
	disallowAll := []domain.PrivacyRule{{Kind: domain.PrivacyRuleDisallowAll}}
	cases := []struct {
		name          string
		callerPremium bool
		callerHides   bool // hide_read_marks + last seen hidden from the peer
		peerHideMarks bool
		peerHidesSeen bool
		wantErr       string
		wantCode      int
		wantPrivate   bool // userFull.read_dates_private for the caller
	}{
		{name: "nobody hides"},
		{name: "peer hides read marks and last seen", peerHideMarks: true, peerHidesSeen: true, wantErr: "USER_PRIVACY_RESTRICTED", wantCode: 403, wantPrivate: true},
		{name: "peer hides read marks only", peerHideMarks: true},
		{name: "peer hides last seen only", peerHidesSeen: true},
		{name: "caller hides", callerHides: true, wantErr: "YOUR_PRIVACY_RESTRICTED", wantCode: 403},
		{name: "premium caller hides", callerHides: true, callerPremium: true},
		{name: "both hide", callerHides: true, peerHideMarks: true, peerHidesSeen: true, wantErr: "USER_PRIVACY_RESTRICTED", wantCode: 403, wantPrivate: true},
		{name: "premium caller, peer hides", callerPremium: true, peerHideMarks: true, peerHidesSeen: true, wantErr: "USER_PRIVACY_RESTRICTED", wantCode: 403, wantPrivate: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, account, privacy, _, alice, bob := newPrivateRequirementRouter(t, tc.callerPremium)
			messages := r.deps.Messages.(*captureMessages)
			messages.outboxReadDate = 1700000300
			if tc.callerHides {
				if _, err := account.SetGlobalPrivacy(ctx, alice.ID, domain.GlobalPrivacy{HideReadMarks: true}); err != nil {
					t.Fatal(err)
				}
				if _, err := privacy.SetRules(ctx, alice.ID, domain.PrivacyKeyStatusTimestamp, disallowAll); err != nil {
					t.Fatal(err)
				}
			}
			if tc.peerHideMarks {
				if _, err := account.SetGlobalPrivacy(ctx, bob.ID, domain.GlobalPrivacy{HideReadMarks: true}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.peerHidesSeen {
				if _, err := privacy.SetRules(ctx, bob.ID, domain.PrivacyKeyStatusTimestamp, disallowAll); err != nil {
					t.Fatal(err)
				}
			}
			before := int(time.Now().Unix())
			out, err := r.onMessagesGetOutboxReadDate(WithUserID(ctx, alice.ID), &tg.MessagesGetOutboxReadDateRequest{
				Peer: &tg.InputPeerUser{UserID: bob.ID, AccessHash: bob.AccessHash}, MsgID: 5,
			})
			if tc.wantErr != "" {
				wantTGErr(t, "getOutboxReadDate", err, tc.wantCode, tc.wantErr)
			} else {
				if err != nil || out.Date != 1700000300 {
					t.Fatalf("getOutboxReadDate = %+v, %v; want date", out, err)
				}
				min := messages.outboxReadDateReq.MinMessageDate
				if min < before-domain.PMReadDateExpirePeriod || min > int(time.Now().Unix())-domain.PMReadDateExpirePeriod {
					t.Fatalf("min message date = %d, want now-%d", min, domain.PMReadDateExpirePeriod)
				}
			}
			full, err := r.onUsersGetFullUser(WithUserID(ctx, alice.ID), &tg.InputUser{UserID: bob.ID, AccessHash: bob.AccessHash})
			if err != nil {
				t.Fatalf("getFullUser: %v", err)
			}
			if full.FullUser.ReadDatesPrivate != tc.wantPrivate {
				t.Fatalf("read_dates_private = %v, want %v", full.FullUser.ReadDatesPrivate, tc.wantPrivate)
			}
		})
	}

	t.Run("self and too old", func(t *testing.T) {
		r, _, _, _, alice, bob := newPrivateRequirementRouter(t, false)
		if _, err := r.onMessagesGetOutboxReadDate(WithUserID(ctx, alice.ID), &tg.MessagesGetOutboxReadDateRequest{
			Peer: &tg.InputPeerSelf{}, MsgID: 5,
		}); err == nil || !tgerr.Is(err, "PEER_ID_INVALID") {
			t.Fatalf("self read date err = %v, want PEER_ID_INVALID", err)
		}
		r.deps.Messages = tooOldMessages{&captureMessages{}}
		if _, err := r.onMessagesGetOutboxReadDate(WithUserID(ctx, alice.ID), &tg.MessagesGetOutboxReadDateRequest{
			Peer: &tg.InputPeerUser{UserID: bob.ID, AccessHash: bob.AccessHash}, MsgID: 5,
		}); err == nil || !tgerr.Is(err, "MESSAGE_TOO_OLD") {
			t.Fatalf("old message read date err = %v, want MESSAGE_TOO_OLD", err)
		}
	})
}

// --- Item 4: advanced chat management --------------------------------------

type archiveFixture struct {
	r        *Router
	account  *appaccount.Service
	dialogs  *appdialogs.Service
	updates  *captureUpdates
	contacts *memory.ContactStore
	bob      domain.User // recipient
	alice    domain.User // non-contact
	carol    domain.User // bob's contact
	eve      domain.User // non-premium
}

func newArchiveFixture(t *testing.T) *archiveFixture {
	t.Helper()
	ctx := context.Background()
	userStore := memory.NewUserStore()
	mk := func(hash int64, phone, name string, premium bool) domain.User {
		in := domain.User{AccessHash: hash, Phone: phone, FirstName: name}
		if premium {
			in.PremiumUntil = int(time.Now().Add(time.Hour).Unix())
		}
		u, err := userStore.Create(ctx, in)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return u
	}
	f := &archiveFixture{}
	f.bob = mk(41, "15550034001", "Bob", true)
	f.alice = mk(42, "15550034002", "Alice", false)
	f.carol = mk(43, "15550034003", "Carol", false)
	f.eve = mk(44, "15550034004", "Eve", false)
	f.contacts = memory.NewContactStore()
	if _, err := f.contacts.Upsert(ctx, f.bob.ID, domain.ContactInput{ContactUserID: f.carol.ID, Phone: f.carol.Phone, FirstName: "Carol"}); err != nil {
		t.Fatalf("add contact: %v", err)
	}
	dialogStore := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogStore)
	settings := memory.NewPasswordStore()
	f.account = appaccount.NewService(settings, appaccount.WithAccountSettings(settings), appaccount.WithNotifySettings(settings))
	f.dialogs = appdialogs.NewService(dialogStore)
	f.updates = &captureUpdates{}
	f.r = New(Config{}, Deps{
		Users:    appusers.NewService(userStore, appusers.WithContactStore(f.contacts)),
		Contacts: appcontacts.NewService(f.contacts, userStore),
		Messages: appmessages.NewService(messageStore, dialogStore),
		Dialogs:  f.dialogs,
		Account:  f.account,
		Updates:  f.updates,
	}, zaptest.NewLogger(t), clock.System)
	return f
}

func (f *archiveFixture) send(t *testing.T, from domain.User, randomID int64) {
	t.Helper()
	if _, err := f.r.onMessagesSendMessage(WithUserID(context.Background(), from.ID), &tg.MessagesSendMessageRequest{
		Peer:     &tg.InputPeerUser{UserID: f.bob.ID, AccessHash: f.bob.AccessHash},
		Message:  "hi",
		RandomID: randomID,
	}); err != nil {
		t.Fatalf("send from %s: %v", from.FirstName, err)
	}
}

func (f *archiveFixture) folderOf(t *testing.T, peer domain.User) int {
	t.Helper()
	list, err := f.dialogs.GetPeerDialogs(context.Background(), f.bob.ID, []domain.Peer{{Type: domain.PeerTypeUser, ID: peer.ID}})
	if err != nil || len(list.Dialogs) != 1 {
		t.Fatalf("bob's dialog with %s: %+v, %v", peer.FirstName, list.Dialogs, err)
	}
	return list.Dialogs[0].FolderID
}

func (f *archiveFixture) archive(t *testing.T, peer domain.User) {
	t.Helper()
	if err := f.dialogs.EditPeerFolders(context.Background(), f.bob.ID, []domain.FolderPeerUpdate{{
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: peer.ID}, FolderID: domain.DialogArchiveFolderID,
	}}); err != nil {
		t.Fatalf("archive %s: %v", peer.FirstName, err)
	}
}

// folderEvents returns bob's recorded updateFolderPeers moves of peer.
func (f *archiveFixture) folderEvents(peer domain.User) []int {
	var out []int
	for _, e := range f.updates.events {
		if e.Type != domain.UpdateEventFolderPeers || e.UserID != f.bob.ID {
			continue
		}
		for _, fp := range e.FolderPeers {
			if fp.Peer.ID == peer.ID {
				out = append(out, fp.FolderID)
			}
		}
	}
	return out
}

func (f *archiveFixture) setGlobal(t *testing.T, user domain.User, s tg.GlobalPrivacySettings) (*tg.GlobalPrivacySettings, error) {
	t.Helper()
	return f.r.onAccountSetGlobalPrivacySettings(WithUserID(context.Background(), user.ID), s)
}

func TestArchiveAndMuteNewNoncontactChatsIsPremiumGated(t *testing.T) {
	ctx := context.Background()
	f := newArchiveFixture(t)
	if _, err := f.setGlobal(t, f.eve, tg.GlobalPrivacySettings{ArchiveAndMuteNewNoncontactPeers: true}); err == nil || !tgerr.Is(err, "AUTOARCHIVE_NOT_AVAILABLE") {
		t.Fatalf("non-premium archive_and_mute err = %v, want AUTOARCHIVE_NOT_AVAILABLE", err)
	}
	// Other switches stay available to everyone.
	if _, err := f.setGlobal(t, f.eve, tg.GlobalPrivacySettings{KeepArchivedUnmuted: true, KeepArchivedFolders: true}); err != nil {
		t.Fatalf("non-premium keep_archived_*: %v", err)
	}
	saved, err := f.setGlobal(t, f.bob, tg.GlobalPrivacySettings{ArchiveAndMuteNewNoncontactPeers: true, KeepArchivedFolders: true, HideReadMarks: true})
	if err != nil || !saved.ArchiveAndMuteNewNoncontactPeers {
		t.Fatalf("premium archive_and_mute = %+v, %v", saved, err)
	}
	got, err := f.r.onAccountGetGlobalPrivacySettings(WithUserID(ctx, f.bob.ID))
	if err != nil || !got.ArchiveAndMuteNewNoncontactPeers || !got.KeepArchivedFolders || !got.HideReadMarks || got.KeepArchivedUnmuted {
		t.Fatalf("getGlobalPrivacySettings = %+v, %v; want stored values", got, err)
	}
	if f.r.autoarchiveSettingAvailable(ctx, f.eve.ID) {
		t.Fatal("autoarchive_setting_available without help config = true")
	}

	// New chat from a non-contact: archived and muted, with live updates.
	f.send(t, f.alice, 1)
	if folder := f.folderOf(t, f.alice); folder != domain.DialogArchiveFolderID {
		t.Fatalf("new non-contact chat folder = %d, want archive", folder)
	}
	if moves := f.folderEvents(f.alice); len(moves) != 1 || moves[0] != domain.DialogArchiveFolderID {
		t.Fatalf("folder updates for alice = %v, want [1]", moves)
	}
	notify, err := f.account.GetNotifySettings(ctx, f.bob.ID, domain.NotifyScope{Kind: domain.NotifyScopePeer, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: f.alice.ID}})
	if err != nil || notify.MuteUntil == nil || *notify.MuteUntil != math.MaxInt32 {
		t.Fatalf("new chat notify settings = %+v, %v; want muted forever", notify, err)
	}
	var notifyEvents int
	for _, e := range f.updates.events {
		if e.Type == domain.UpdateEventNotifySettings && e.UserID == f.bob.ID && e.Peer.ID == f.alice.ID {
			notifyEvents++
		}
	}
	if notifyEvents != 1 {
		t.Fatalf("notify updates for alice = %d, want 1", notifyEvents)
	}

	// The muted archived chat stays archived on later messages.
	f.send(t, f.alice, 2)
	if folder := f.folderOf(t, f.alice); folder != domain.DialogArchiveFolderID {
		t.Fatalf("muted archived chat folder = %d, want archive", folder)
	}
	if moves := f.folderEvents(f.alice); len(moves) != 1 {
		t.Fatalf("folder updates for alice after 2nd message = %v, want one", moves)
	}

	// A contact's new chat isn't touched.
	f.send(t, f.carol, 3)
	if folder := f.folderOf(t, f.carol); folder != domain.DialogMainFolderID {
		t.Fatalf("contact chat folder = %d, want main", folder)
	}

	// Without the setting a new non-contact chat stays in the main list.
	f2 := newArchiveFixture(t)
	f2.send(t, f2.alice, 1)
	if folder := f2.folderOf(t, f2.alice); folder != domain.DialogMainFolderID {
		t.Fatalf("chat without archive_and_mute folder = %d, want main", folder)
	}
}

func TestArchivedChatUnarchiveOnNewMessageRules(t *testing.T) {
	ctx := context.Background()
	carolPeer := func(f *archiveFixture) domain.Peer { return domain.Peer{Type: domain.PeerTypeUser, ID: f.carol.ID} }

	t.Run("unmuted archived chat returns to main list", func(t *testing.T) {
		f := newArchiveFixture(t)
		f.send(t, f.carol, 1)
		f.archive(t, f.carol)
		f.send(t, f.carol, 2)
		if folder := f.folderOf(t, f.carol); folder != domain.DialogMainFolderID {
			t.Fatalf("folder = %d, want main", folder)
		}
		if moves := f.folderEvents(f.carol); len(moves) != 1 || moves[0] != domain.DialogMainFolderID {
			t.Fatalf("folder updates = %v, want [0]", moves)
		}
	})

	t.Run("muted archived chat stays", func(t *testing.T) {
		f := newArchiveFixture(t)
		f.send(t, f.carol, 1)
		f.archive(t, f.carol)
		mute := int(time.Now().Add(time.Hour).Unix())
		if err := f.account.SaveNotifySettings(ctx, f.bob.ID, domain.NotifyScope{Kind: domain.NotifyScopePeer, Peer: carolPeer(f)}, domain.PeerNotifySettings{MuteUntil: &mute}); err != nil {
			t.Fatal(err)
		}
		f.send(t, f.carol, 2)
		if folder := f.folderOf(t, f.carol); folder != domain.DialogArchiveFolderID {
			t.Fatalf("folder = %d, want archive", folder)
		}
	})

	t.Run("expired mute counts as unmuted", func(t *testing.T) {
		f := newArchiveFixture(t)
		f.send(t, f.carol, 1)
		f.archive(t, f.carol)
		past := int(time.Now().Add(-time.Hour).Unix())
		if err := f.account.SaveNotifySettings(ctx, f.bob.ID, domain.NotifyScope{Kind: domain.NotifyScopePeer, Peer: carolPeer(f)}, domain.PeerNotifySettings{MuteUntil: &past}); err != nil {
			t.Fatal(err)
		}
		f.send(t, f.carol, 2)
		if folder := f.folderOf(t, f.carol); folder != domain.DialogMainFolderID {
			t.Fatalf("folder = %d, want main", folder)
		}
	})

	t.Run("keep_archived_unmuted keeps it", func(t *testing.T) {
		f := newArchiveFixture(t)
		if _, err := f.setGlobal(t, f.bob, tg.GlobalPrivacySettings{KeepArchivedUnmuted: true}); err != nil {
			t.Fatal(err)
		}
		f.send(t, f.carol, 1)
		f.archive(t, f.carol)
		f.send(t, f.carol, 2)
		if folder := f.folderOf(t, f.carol); folder != domain.DialogArchiveFolderID {
			t.Fatalf("folder = %d, want archive", folder)
		}
		if moves := f.folderEvents(f.carol); len(moves) != 0 {
			t.Fatalf("folder updates = %v, want none", moves)
		}
	})

	folderWithCarol := func(t *testing.T, f *archiveFixture, pinned bool) {
		t.Helper()
		folder := domain.DialogFolder{ID: 2, Title: "Work"}
		ref := domain.DialogFolderPeer{Peer: carolPeer(f), AccessHash: f.carol.AccessHash}
		if pinned {
			folder.PinnedPeers = []domain.DialogFolderPeer{ref}
		} else {
			folder.IncludePeers = []domain.DialogFolderPeer{ref}
		}
		if err := f.dialogs.SaveDialogFolder(ctx, f.bob.ID, folder); err != nil {
			t.Fatalf("save folder: %v", err)
		}
	}

	for _, pinned := range []bool{false, true} {
		name := "keep_archived_folders keeps an included chat"
		if pinned {
			name = "keep_archived_folders keeps a pinned chat"
		}
		t.Run(name, func(t *testing.T) {
			f := newArchiveFixture(t)
			if _, err := f.setGlobal(t, f.bob, tg.GlobalPrivacySettings{KeepArchivedFolders: true}); err != nil {
				t.Fatal(err)
			}
			folderWithCarol(t, f, pinned)
			f.send(t, f.carol, 1)
			f.archive(t, f.carol)
			f.send(t, f.carol, 2)
			if folder := f.folderOf(t, f.carol); folder != domain.DialogArchiveFolderID {
				t.Fatalf("folder = %d, want archive", folder)
			}
		})
	}

	t.Run("keep_archived_folders without a folder unarchives", func(t *testing.T) {
		f := newArchiveFixture(t)
		if _, err := f.setGlobal(t, f.bob, tg.GlobalPrivacySettings{KeepArchivedFolders: true}); err != nil {
			t.Fatal(err)
		}
		f.send(t, f.carol, 1)
		f.archive(t, f.carol)
		f.send(t, f.carol, 2)
		if folder := f.folderOf(t, f.carol); folder != domain.DialogMainFolderID {
			t.Fatalf("folder = %d, want main", folder)
		}
	})

	t.Run("folder membership ignored without keep_archived_folders", func(t *testing.T) {
		f := newArchiveFixture(t)
		folderWithCarol(t, f, false)
		f.send(t, f.carol, 1)
		f.archive(t, f.carol)
		f.send(t, f.carol, 2)
		if folder := f.folderOf(t, f.carol); folder != domain.DialogMainFolderID {
			t.Fatalf("folder = %d, want main", folder)
		}
	})
}
