package memory

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

func storyPrivacyUpsert(t *testing.T, s *StoryStore, owner domain.Peer, id, date, expire int) {
	t.Helper()
	if _, err := s.UpsertStory(context.Background(), domain.UpsertStoryRequest{Story: domain.Story{
		Owner: owner, ID: id, Date: date, ExpireDate: expire, Public: true,
	}}); err != nil {
		t.Fatalf("upsert story %v/%d: %v", owner, id, err)
	}
}

func storyFeedPeerIDs(list domain.StoryList) []int64 {
	out := make([]int64, 0, len(list.Peers))
	for _, p := range list.Peers {
		out = append(out, p.Peer.ID)
	}
	return out
}

// Telegram (tdesktop data_stories.cpp source sort): self > unread > premium
// (and 777000) > last story date.
func TestStoryFeedOrdersPremiumOwnersInsideUnreadGroups(t *testing.T) {
	ctx := context.Background()
	const now = 1700000000
	const viewer = int64(7001)
	user := func(id int64) domain.Peer { return domain.Peer{Type: domain.PeerTypeUser, ID: id} }
	const (
		plainNew    = int64(7101) // unread, newest
		premiumOld  = int64(7102) // unread, premium, older
		plainRead   = int64(7103) // read, newest
		premiumRead = int64(7104) // read, premium, older
	)
	s := NewStoryStore()
	s.SetStoryViewerProfiles(
		domain.User{ID: plainNew},
		domain.User{ID: premiumOld, PremiumUntil: now + 3600},
		domain.User{ID: plainRead},
		domain.User{ID: premiumRead, PremiumUntil: now + 3600},
		domain.User{ID: viewer},
	)
	s.SetStoryViewerContacts(viewer,
		domain.Contact{User: domain.User{ID: plainNew}},
		domain.Contact{User: domain.User{ID: premiumOld}},
		domain.Contact{User: domain.User{ID: plainRead}},
		domain.Contact{User: domain.User{ID: premiumRead}},
	)
	storyPrivacyUpsert(t, s, user(plainNew), 1, now-10, now+80000)
	storyPrivacyUpsert(t, s, user(premiumOld), 1, now-500, now+80000)
	storyPrivacyUpsert(t, s, user(plainRead), 1, now-5, now+80000)
	storyPrivacyUpsert(t, s, user(premiumRead), 1, now-600, now+80000)
	storyPrivacyUpsert(t, s, user(viewer), 1, now-1000, now+80000)
	for _, id := range []int64{plainRead, premiumRead} {
		if _, err := s.MarkRead(ctx, viewer, user(id), 1, now); err != nil {
			t.Fatalf("mark read %d: %v", id, err)
		}
	}
	want := []int64{viewer, premiumOld, plainNew, premiumRead, plainRead}

	full, err := s.ListActiveStoriesPage(ctx, viewer, false, now, domain.StoryListCursor{}, 100)
	if err != nil {
		t.Fatalf("list feed: %v", err)
	}
	if got := storyFeedPeerIDs(full); !equalInt64s(got, want) {
		t.Fatalf("feed order = %v, want %v", got, want)
	}

	// Paging with the returned cursor keeps the same order.
	var paged []int64
	cursor := domain.StoryListCursor{}
	for i := 0; i < 10; i++ {
		page, err := s.ListActiveStoriesPage(ctx, viewer, false, now, cursor, 2)
		if err != nil {
			t.Fatalf("list page %d: %v", i, err)
		}
		paged = append(paged, storyFeedPeerIDs(page)...)
		if !page.HasMore {
			break
		}
		if !page.Cursor.Set {
			t.Fatalf("page %d has more but no cursor", i)
		}
		cursor = page.Cursor
	}
	if !equalInt64s(paged, want) {
		t.Fatalf("paged feed order = %v, want %v", paged, want)
	}

	// Premium that ran out no longer lifts the owner.
	s.SetStoryViewerProfiles(domain.User{ID: premiumOld, PremiumUntil: now - 1})
	full, err = s.ListActiveStoriesPage(ctx, viewer, false, now, domain.StoryListCursor{}, 100)
	if err != nil {
		t.Fatalf("list feed after premium expiry: %v", err)
	}
	if got, want := storyFeedPeerIDs(full), []int64{viewer, plainNew, premiumOld, premiumRead, plainRead}; !equalInt64s(got, want) {
		t.Fatalf("feed order after premium expiry = %v, want %v", got, want)
	}
}

func equalInt64s(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestStoryStealthModeTimersCooldownAndPastErase(t *testing.T) {
	ctx := context.Background()
	const now = 1700000000
	const viewer = int64(7201)
	owner := domain.Peer{Type: domain.PeerTypeUser, ID: 7202}
	s := NewStoryStore()
	for id := 1; id <= 3; id++ {
		storyPrivacyUpsert(t, s, owner, id, now-5000, now+80000)
	}
	if _, err := s.IncrementViews(ctx, viewer, owner, []int{1}, now-domain.StoryStealthPastPeriod-1); err != nil {
		t.Fatalf("old view: %v", err)
	}
	if _, err := s.IncrementViews(ctx, viewer, owner, []int{2}, now-100); err != nil {
		t.Fatalf("recent view: %v", err)
	}
	// A reacted view is an interaction, not a plain view: it stays.
	if _, err := s.SetReaction(ctx, viewer, owner, 3, &domain.MessageReaction{Type: domain.MessageReactionEmoji, Emoticon: "👍"}, now-50); err != nil {
		t.Fatalf("react: %v", err)
	}

	act, err := s.ActivateStoryStealthMode(ctx, viewer, now, true, true)
	if err != nil {
		t.Fatalf("activate: %v", err)
	}
	if !act.Activated || act.Mode.ActiveUntil != now+domain.StoryStealthFuturePeriod || act.Mode.CooldownUntil != now+domain.StoryStealthCooldownPeriod {
		t.Fatalf("activation = %+v, want active now+1500 cooldown now+10800", act)
	}
	if len(act.AffectedOwners) != 1 || act.AffectedOwners[0] != owner {
		t.Fatalf("affected owners = %v, want [%v]", act.AffectedOwners, owner)
	}
	list, err := s.GetStoriesByID(ctx, owner.ID, owner, []int{1, 2, 3}, now)
	if err != nil {
		t.Fatalf("get stories: %v", err)
	}
	counts := map[int]int{}
	for _, story := range list.Stories {
		counts[story.ID] = story.Views.ViewsCount
	}
	if counts[1] != 1 || counts[2] != 0 || counts[3] != 1 {
		t.Fatalf("views after past erase = %v, want 1:1 2:0 3:1", counts)
	}

	// Cooldown: a second activation changes nothing.
	again, err := s.ActivateStoryStealthMode(ctx, viewer, now+60, true, true)
	if err != nil {
		t.Fatalf("activate in cooldown: %v", err)
	}
	if again.Activated || again.Mode != act.Mode || len(again.AffectedOwners) != 0 {
		t.Fatalf("activation in cooldown = %+v, want unchanged %+v", again, act.Mode)
	}
	mode, err := s.GetStoryStealthMode(ctx, viewer)
	if err != nil || mode != act.Mode {
		t.Fatalf("stored mode = %+v, %v; want %+v", mode, err, act.Mode)
	}
	if !mode.Active(now+domain.StoryStealthFuturePeriod-1) || mode.Active(now+domain.StoryStealthFuturePeriod) {
		t.Fatalf("mode active window wrong: %+v", mode)
	}
	if got := mode.At(now + domain.StoryStealthFuturePeriod); got.ActiveUntil != 0 || got.CooldownUntil != act.Mode.CooldownUntil {
		t.Fatalf("mode after future period = %+v, want only cooldown", got)
	}

	// After the cooldown a past-only activation is allowed and keeps no
	// future timer of its own.
	after := now + domain.StoryStealthCooldownPeriod
	pastOnly, err := s.ActivateStoryStealthMode(ctx, viewer, after, true, false)
	if err != nil {
		t.Fatalf("activate past only: %v", err)
	}
	if !pastOnly.Activated || pastOnly.Mode.At(after).ActiveUntil != 0 || pastOnly.Mode.CooldownUntil != after+domain.StoryStealthCooldownPeriod {
		t.Fatalf("past-only activation = %+v", pastOnly)
	}
}

func TestStoryViewsListOfExpiredStoryIsReactionsOnlyForRestrictedAuthor(t *testing.T) {
	ctx := context.Background()
	const date = 1700000000
	const expire = date + 86400
	owner := domain.Peer{Type: domain.PeerTypeUser, ID: 7301}
	s := NewStoryStore()
	storyPrivacyUpsert(t, s, owner, 1, date, expire)
	for _, viewer := range []int64{7302, 7303, 7304} {
		if _, err := s.IncrementViews(ctx, viewer, owner, []int{1}, date+10); err != nil {
			t.Fatalf("view %d: %v", viewer, err)
		}
	}
	if _, err := s.SetReaction(ctx, 7303, owner, 1, &domain.MessageReaction{Type: domain.MessageReactionEmoji, Emoticon: "❤"}, date+20); err != nil {
		t.Fatalf("react: %v", err)
	}
	list := func(restrict bool, now int) domain.StoryViewList {
		t.Helper()
		out, err := s.ListStoryViews(ctx, domain.StoryViewListRequest{
			ViewerUserID: owner.ID, Owner: owner, StoryID: 1, Limit: 50,
			RestrictExpired: restrict, Now: now,
		})
		if err != nil {
			t.Fatalf("list views: %v", err)
		}
		return out
	}
	// Inside the 24h grace after expiry: full list.
	if got := list(true, expire+domain.StoryViewersListGracePeriod); got.ReactionsOnly || len(got.Views) != 3 {
		t.Fatalf("grace list = reactionsOnly %v views %d, want full 3", got.ReactionsOnly, len(got.Views))
	}
	// After the grace: only viewers who reacted; views_count kept.
	got := list(true, expire+domain.StoryViewersListGracePeriod+1)
	if !got.ReactionsOnly || len(got.Views) != 1 || got.Views[0].ViewerID != 7303 {
		t.Fatalf("restricted list = %+v, want reactions-only [7303]", got)
	}
	if got.ViewsCount != 3 {
		t.Fatalf("restricted views_count = %d, want 3", got.ViewsCount)
	}
	// Premium author (no restriction): full list forever.
	if full := list(false, expire+30*86400); full.ReactionsOnly || len(full.Views) != 3 {
		t.Fatalf("premium list = reactionsOnly %v views %d, want full 3", full.ReactionsOnly, len(full.Views))
	}
}
