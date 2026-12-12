package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// Feed order follows Telegram clients: self > unread > premium > date, and
// the returned cursor pages through the ranked order.
func TestStoryStoreFeedRanksPremiumOwnersPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	const now = 1700000400
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	viewer, err := users.Create(ctx, domain.User{AccessHash: 9500, Phone: "+1882" + suffix + "00", FirstName: "FeedViewer"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	mk := func(i int, premium bool) domain.User {
		t.Helper()
		in := domain.User{AccessHash: int64(9501 + i), Phone: "+1882" + suffix + "0" + string(rune('1'+i)), FirstName: "FeedOwner"}
		if premium {
			in.PremiumUntil = now + 3600
		}
		u, err := users.Create(ctx, in)
		if err != nil {
			t.Fatalf("create owner %d: %v", i, err)
		}
		return u
	}
	plainNew := mk(0, false)
	premiumOld := mk(1, true)
	plainRead := mk(2, false)
	premiumRead := mk(3, true)
	ownerIDs := []int64{plainNew.ID, premiumOld.ID, plainRead.ID, premiumRead.ID}
	t.Cleanup(func() {
		cleanupStoryPagingTestRows(t, context.Background(), pool, viewer.ID, ownerIDs)
		_, _ = pool.Exec(context.Background(), `DELETE FROM stories WHERE owner_peer_id = $1`, viewer.ID)
	})
	addStoryFeedContacts(t, ctx, pool, viewer.ID, ownerIDs...)
	store := NewStoryStore(pool)
	upsert := func(owner int64, date int) {
		t.Helper()
		if _, err := store.UpsertStory(ctx, domain.UpsertStoryRequest{Story: domain.Story{
			Owner: domain.Peer{Type: domain.PeerTypeUser, ID: owner}, ID: 1, Date: date, ExpireDate: now + 80000, Public: true,
		}}); err != nil {
			t.Fatalf("upsert story of %d: %v", owner, err)
		}
	}
	upsert(plainNew.ID, now-10)
	upsert(premiumOld.ID, now-500)
	upsert(plainRead.ID, now-5)
	upsert(premiumRead.ID, now-600)
	upsert(viewer.ID, now-1000)
	for _, id := range []int64{plainRead.ID, premiumRead.ID} {
		if _, err := store.MarkRead(ctx, viewer.ID, domain.Peer{Type: domain.PeerTypeUser, ID: id}, 1, now); err != nil {
			t.Fatalf("mark read %d: %v", id, err)
		}
	}
	want := []int64{viewer.ID, premiumOld.ID, plainNew.ID, premiumRead.ID, plainRead.ID}
	full, err := store.ListActiveStoriesPage(ctx, viewer.ID, false, now, domain.StoryListCursor{}, 100)
	if err != nil {
		t.Fatalf("list feed: %v", err)
	}
	if got := storyPeerIDs(full); !sameInt64s(got, want) {
		t.Fatalf("feed order = %v, want %v", got, want)
	}
	var paged []int64
	cursor := domain.StoryListCursor{}
	for i := 0; i < 10; i++ {
		page, err := store.ListActiveStoriesPage(ctx, viewer.ID, false, now, cursor, 2)
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		paged = append(paged, storyPeerIDs(page)...)
		if !page.HasMore {
			break
		}
		cursor = page.Cursor
	}
	if !sameInt64s(paged, want) {
		t.Fatalf("paged feed order = %v, want %v", paged, want)
	}
}

func storyPeerIDs(list domain.StoryList) []int64 {
	out := make([]int64, 0, len(list.Peers))
	for _, p := range list.Peers {
		out = append(out, p.Peer.ID)
	}
	return out
}

func sameInt64s(a, b []int64) bool {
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

func TestStoryStoreStealthModePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	const now = 1700000400
	owner, viewer := createStoryTestUsers(t, ctx, pool)
	ownerPeer := domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}
	t.Cleanup(func() {
		cleanupStoryPagingTestRows(t, context.Background(), pool, viewer.ID, []int64{owner.ID})
		_, _ = pool.Exec(context.Background(), `DELETE FROM story_stealth_modes WHERE user_id = $1`, viewer.ID)
	})
	store := NewStoryStore(pool)
	for id := 1; id <= 3; id++ {
		if _, err := store.UpsertStory(ctx, domain.UpsertStoryRequest{Story: domain.Story{
			Owner: ownerPeer, ID: id, Date: now - 5000, ExpireDate: now + 80000, Public: true,
		}}); err != nil {
			t.Fatalf("upsert %d: %v", id, err)
		}
	}
	if _, err := store.IncrementViews(ctx, viewer.ID, ownerPeer, []int{1}, now-domain.StoryStealthPastPeriod-1); err != nil {
		t.Fatalf("old view: %v", err)
	}
	if _, err := store.IncrementViews(ctx, viewer.ID, ownerPeer, []int{2}, now-100); err != nil {
		t.Fatalf("recent view: %v", err)
	}
	if _, err := store.SetReaction(ctx, viewer.ID, ownerPeer, 3, &domain.MessageReaction{Type: domain.MessageReactionEmoji, Emoticon: "👍"}, now-50); err != nil {
		t.Fatalf("react: %v", err)
	}

	if mode, err := store.GetStoryStealthMode(ctx, viewer.ID); err != nil || mode != (domain.StoryStealthMode{}) {
		t.Fatalf("initial mode = %+v, %v; want zero", mode, err)
	}
	act, err := store.ActivateStoryStealthMode(ctx, viewer.ID, now, true, true)
	if err != nil {
		t.Fatalf("activate: %v", err)
	}
	if !act.Activated || act.Mode.ActiveUntil != now+domain.StoryStealthFuturePeriod || act.Mode.CooldownUntil != now+domain.StoryStealthCooldownPeriod {
		t.Fatalf("activation = %+v", act)
	}
	if len(act.AffectedOwners) != 1 || act.AffectedOwners[0] != ownerPeer {
		t.Fatalf("affected owners = %v, want [%v]", act.AffectedOwners, ownerPeer)
	}
	var remaining []int
	rows, err := pool.Query(ctx, `SELECT story_id FROM story_views WHERE viewer_user_id = $1 AND owner_peer_id = $2 ORDER BY story_id`, viewer.ID, owner.ID)
	if err != nil {
		t.Fatalf("query views: %v", err)
	}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan: %v", err)
		}
		remaining = append(remaining, id)
	}
	rows.Close()
	if len(remaining) != 2 || remaining[0] != 1 || remaining[1] != 3 {
		t.Fatalf("views after past erase = %v, want [1 3] (old view and reaction kept)", remaining)
	}

	again, err := store.ActivateStoryStealthMode(ctx, viewer.ID, now+60, true, true)
	if err != nil {
		t.Fatalf("activate in cooldown: %v", err)
	}
	if again.Activated || again.Mode != act.Mode || len(again.AffectedOwners) != 0 {
		t.Fatalf("activation in cooldown = %+v, want unchanged %+v", again, act.Mode)
	}
	reloaded, err := NewStoryStore(pool).GetStoryStealthMode(ctx, viewer.ID)
	if err != nil || reloaded != act.Mode {
		t.Fatalf("reloaded mode = %+v, %v; want %+v", reloaded, err, act.Mode)
	}

	after := now + domain.StoryStealthCooldownPeriod
	pastOnly, err := store.ActivateStoryStealthMode(ctx, viewer.ID, after, true, false)
	if err != nil {
		t.Fatalf("past-only activation: %v", err)
	}
	if !pastOnly.Activated || pastOnly.Mode.ActiveUntil != act.Mode.ActiveUntil || pastOnly.Mode.CooldownUntil != after+domain.StoryStealthCooldownPeriod {
		t.Fatalf("past-only activation = %+v", pastOnly)
	}
}

func TestStoryStoreExpiredViewsListReactionsOnlyPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	const date = 1700000400
	const expire = date + 86400
	owner, viewer := createStoryTestUsers(t, ctx, pool)
	ownerPeer := domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}
	t.Cleanup(func() {
		cleanupStoryPagingTestRows(t, context.Background(), pool, viewer.ID, []int64{owner.ID})
	})
	store := NewStoryStore(pool)
	if _, err := store.UpsertStory(ctx, domain.UpsertStoryRequest{Story: domain.Story{
		Owner: ownerPeer, ID: 1, Date: date, ExpireDate: expire, Public: true,
	}}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if _, err := store.IncrementViews(ctx, viewer.ID, ownerPeer, []int{1}, date+10); err != nil {
		t.Fatalf("view: %v", err)
	}
	list := func(restrict bool, now int) domain.StoryViewList {
		t.Helper()
		out, err := store.ListStoryViews(ctx, domain.StoryViewListRequest{
			ViewerUserID: owner.ID, Owner: ownerPeer, StoryID: 1, Limit: 50, RestrictExpired: restrict, Now: now,
		})
		if err != nil {
			t.Fatalf("list views: %v", err)
		}
		return out
	}
	late := expire + domain.StoryViewersListGracePeriod + 1
	if got := list(true, expire+domain.StoryViewersListGracePeriod); got.ReactionsOnly || len(got.Views) != 1 {
		t.Fatalf("grace list = %+v, want full", got)
	}
	if got := list(true, late); !got.ReactionsOnly || len(got.Views) != 0 || got.Count != 0 || got.ViewsCount != 1 {
		t.Fatalf("restricted list without reactions = %+v, want empty list, views_count 1", got)
	}
	if got := list(false, late); got.ReactionsOnly || len(got.Views) != 1 {
		t.Fatalf("unrestricted list = %+v, want full", got)
	}
}
