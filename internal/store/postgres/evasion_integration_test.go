package postgres

import (
	"context"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"telesrv/internal/app/evasion"
)

// TestEvasionStorePostgres covers the ban-evasion migration and store: login
// history, signal candidates, name-history triggers, links, restricted mode,
// IP bans, retention, and one full linking run through the engine.
func TestEvasionStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	nonce := time.Now().UnixNano() % 1_000_000_000
	users := NewUserStore(pool)
	frozen := createTestUser(t, ctx, users, fmt.Sprintf("15591%09d", nonce), "Snail", "Cap")
	evader := createTestUser(t, ctx, users, fmt.Sprintf("15592%09d", nonce), "Snail", "Two")
	other := createTestUser(t, ctx, users, fmt.Sprintf("15593%09d", nonce), "Someone", "Else")
	ids := []int64{frozen.ID, evader.ID, other.ID}
	t.Cleanup(func() {
		for _, q := range []string{
			`DELETE FROM login_history WHERE user_id = ANY($1)`,
			`DELETE FROM profile_history WHERE peer_type = 'user' AND peer_id = ANY($1)`,
			`DELETE FROM account_links WHERE user_id = ANY($1) OR linked_user_id = ANY($1)`,
			`DELETE FROM evasion_restrictions WHERE user_id = ANY($1)`,
			`DELETE FROM member_add_events WHERE actor_user_id = ANY($1)`,
			`DELETE FROM account_restrictions WHERE user_id = ANY($1)`,
			`DELETE FROM users WHERE id = ANY($1)`,
		} {
			_, _ = pool.Exec(ctx, q, ids)
		}
	})
	st := NewEvasionStore(pool)

	// The profile_history trigger recorded the names on insert and records a
	// username change.
	if _, err := pool.Exec(ctx, `UPDATE users SET username = $2 WHERE id = $1`, evader.ID, fmt.Sprintf("snailcap%d", nonce%1000)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET first_name = first_name WHERE id = $1`, evader.ID); err != nil {
		t.Fatal(err)
	}
	changes, err := st.ProfileHistory(ctx, "user", evader.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	var sawUsername, sawFirst int
	for _, c := range changes {
		switch c.Field {
		case "username":
			sawUsername++
		case "first_name":
			sawFirst++
		}
	}
	if sawUsername != 1 || sawFirst != 1 {
		t.Fatalf("profile history = %+v (an unchanged name must not be recorded twice)", changes)
	}
	if got := evasion.SubnetOf("203.0.113.5"); got != "203.0.113.0/24" {
		t.Fatal(got)
	}
	var subnet string
	if err := pool.QueryRow(ctx, `SELECT public.ban_evasion_subnet('2001:db8:aa:bb::1')`).Scan(&subnet); err != nil || subnet != "2001:db8:aa::/48" {
		t.Fatalf("ban_evasion_subnet = %q %v", subnet, err)
	}
	if err := pool.QueryRow(ctx, `SELECT public.ban_evasion_subnet('garbage')`).Scan(&subnet); err != nil || subnet != "" {
		t.Fatalf("ban_evasion_subnet(garbage) = %q %v", subnet, err)
	}

	ip := fmt.Sprintf("203.0.%d.%d", nonce%200+1, nonce%250+1)
	rec := func(user, key int64, ip, event string) {
		t.Helper()
		if err := st.RecordLogin(ctx, evasion.LoginRecord{
			UserID: user, AuthKeyID: key, IP: ip, Subnet: evasion.SubnetOf(ip), Event: event,
			DeviceModel: "SM-A515F", SystemVersion: "Android 13", AppVersion: "11.5", APIID: 4, Layer: 225, LangCode: "uk",
		}); err != nil {
			t.Fatal(err)
		}
	}
	rec(frozen.ID, nonce+1, ip, evasion.EventSignup)
	rec(evader.ID, nonce+2, ip, evasion.EventSignup)
	rec(evader.ID, nonce+2, ip, evasion.EventLogin) // upsert, not a second row
	rec(other.ID, nonce+3, "198.51.100.77", evasion.EventLogin)

	hist, err := st.LoginHistory(ctx, evader.ID, 10)
	if err != nil || len(hist) != 1 || hist[0].IP != ip || hist[0].LangCode != "uk" || hist[0].Layer != 225 {
		t.Fatalf("login history = %+v %v", hist, err)
	}
	byIP, bySubnet, err := st.CountSignups(ctx, ip, evasion.SubnetOf(ip), time.Now().Add(-time.Hour))
	if err != nil || byIP != 2 || bySubnet < 2 {
		t.Fatalf("signups = %d/%d %v", byIP, bySubnet, err)
	}
	per, err := st.AccountsPerIP(ctx, []string{ip}, time.Now().Add(-time.Hour))
	if err != nil || per[ip] != 2 {
		t.Fatalf("accounts per ip = %v %v", per, err)
	}

	// Freeze the first account.
	until := time.Now().Add(240 * time.Hour).UTC().Truncate(time.Second)
	if _, err := pool.Exec(ctx, `INSERT INTO account_restrictions
(user_id, frozen, reason, actor, command_id, frozen_since, frozen_until, appeal_url)
VALUES ($1, true, 'threats', 'test', $2, now(), $3, 'https://example.test/appeal')`, frozen.ID, fmt.Sprintf("ev-freeze-%d", nonce), until); err != nil {
		t.Fatal(err)
	}
	freezes, err := st.ActiveFreezes(ctx, ids)
	if err != nil || len(freezes) != 1 || !freezes[frozen.ID].Until.Equal(until) {
		t.Fatalf("active freezes = %+v %v", freezes, err)
	}
	profiles, err := st.LoadProfiles(ctx, []int64{evader.ID}, time.Time{})
	if err != nil || profiles[evader.ID] == nil || len(profiles[evader.ID].Sessions) == 0 {
		t.Fatalf("profiles = %+v %v", profiles, err)
	}
	cands, err := st.SignalCandidates(ctx, profiles[evader.ID], time.Time{}, true, 50)
	if err != nil {
		t.Fatal(err)
	}
	if !containsID(cands, frozen.ID) || containsID(cands, other.ID) || containsID(cands, evader.ID) {
		t.Fatalf("signal candidates = %v", cands)
	}
	nameCands, err := st.NameCandidates(ctx, []string{"snailcap"}, false, 50)
	if err != nil || !containsID(nameCands, evader.ID) {
		t.Fatalf("name candidates = %v %v", nameCands, err)
	}

	// The engine end to end: the evader is linked and restricted.
	svc := evasion.New(st, evasion.Config{HistoryEnabled: true, LinkingEnabled: true, FlagScore: 30, RestrictScore: 50}, nil)
	if err := svc.Evaluate(ctx, evader.ID); err != nil {
		t.Fatal(err)
	}
	links, err := st.LinksOfUser(ctx, evader.ID)
	if err != nil || len(links) != 1 || links[0].LinkedUserID != frozen.ID || links[0].Action != evasion.ActionRestrict || links[0].Score < 50 {
		t.Fatalf("links = %+v %v", links, err)
	}
	r, found, err := st.Restriction(ctx, evader.ID)
	if err != nil || !found || !r.Active() || r.LinkedUserID != frozen.ID {
		t.Fatalf("restriction = %+v %v %v", r, found, err)
	}
	open, err := st.ListLinks(ctx, evasion.LinkFilter{Status: "open", Limit: 100})
	if err != nil || !hasLink(open, evader.ID, frozen.ID) {
		t.Fatalf("open links = %v", err)
	}
	if ok, err := st.ReviewLink(ctx, evader.ID, frozen.ID, evasion.ReviewDismissed, "mod"); err != nil || !ok {
		t.Fatalf("review = %v %v", ok, err)
	}
	dismissed, _ := st.ListLinks(ctx, evasion.LinkFilter{Status: "dismissed", Limit: 100})
	if !hasLink(dismissed, evader.ID, frozen.ID) {
		t.Fatal("dismissed link not listed")
	}
	// A repeated upsert keeps the review and action.
	again, err := st.UpsertLink(ctx, evasion.Link{UserID: evader.ID, LinkedUserID: frozen.ID, Score: 90, Action: evasion.ActionFlag})
	if err != nil || again.Review != evasion.ReviewDismissed || again.Action != evasion.ActionRestrict || again.Score != 90 {
		t.Fatalf("upsert = %+v %v", again, err)
	}
	if ok, err := st.ClearRestriction(ctx, evader.ID, "mod"); err != nil || !ok {
		t.Fatalf("clear = %v %v", ok, err)
	}
	if created, err := st.Restrict(ctx, evasion.Restriction{UserID: evader.ID, LinkedUserID: frozen.ID, Score: 90, Reason: "x", CreatedBy: "ban-evasion"}); err != nil || created {
		t.Fatalf("a cleared restriction must not be re-applied automatically: %v %v", created, err)
	}

	// IP bans.
	ban, err := st.AddIPBan(ctx, evasion.IPBan{Network: netip.MustParsePrefix("198.51.100.0/24"), Reason: "test", Actor: "mod", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil || ban.ID == 0 || ban.Text != "198.51.100.0/24" || !ban.Active {
		t.Fatalf("ban = %+v %v", ban, err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM ip_bans WHERE id = $1`, ban.ID) })
	if ok, err := st.LiftIPBan(ctx, ban.ID, "mod"); err != nil || !ok {
		t.Fatalf("lift = %v %v", ok, err)
	}
	active, _ := st.ListIPBans(ctx, false, 100)
	for _, b := range active {
		if b.ID == ban.ID {
			t.Fatal("a lifted ban is still active")
		}
	}

	// Member adds.
	if err := st.RecordMemberAdds(ctx, evader.ID, 1, 3); err != nil {
		t.Fatal(err)
	}
	if n, err := st.CountMemberAdds(ctx, evader.ID, time.Now().Add(-time.Hour)); err != nil || n != 3 {
		t.Fatalf("member adds = %d %v", n, err)
	}
	if n, err := st.NonContactInvitees(ctx, evader.ID, []int64{other.ID, frozen.ID}); err != nil || n != 2 {
		t.Fatalf("non-contact invitees = %d %v", n, err)
	}

	// Retention: old history of a normal account goes, of a frozen one stays.
	if _, err := pool.Exec(ctx, `UPDATE login_history SET first_seen_at = now() - interval '200 days', last_seen_at = now() - interval '200 days' WHERE user_id = ANY($1)`, ids); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PruneHistory(ctx, time.Now().Add(-90*24*time.Hour), 10000); err != nil {
		t.Fatal(err)
	}
	if h, _ := st.LoginHistory(ctx, other.ID, 10); len(h) != 0 {
		t.Fatalf("normal account history must be pruned: %+v", h)
	}
	if h, _ := st.LoginHistory(ctx, frozen.ID, 10); len(h) != 1 {
		t.Fatalf("frozen account history must be kept: %+v", h)
	}
}

func containsID(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

func hasLink(links []evasion.Link, a, b int64) bool {
	for _, l := range links {
		if l.UserID == a && l.LinkedUserID == b {
			return true
		}
	}
	return false
}
