package main

import (
	"context"
	"testing"
	"time"
)

// The overview reads its history from server_stats_daily: days in range, an
// even axis with holes filled, the all-time peak, and the online curve.
func TestDashboardActivityRangeReadsStatsHistory(t *testing.T) {
	read, pool := verificationReadStore(t)
	ctx := context.Background()
	for _, table := range []string{"server_stats_daily", "server_stats_active_clients", "server_stats_online_samples"} {
		if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
			t.Fatal(err)
		}
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	day := func(back int) time.Time { return today.AddDate(0, 0, -back) }

	// 100 days ago (only the "all" range reaches it), 3 days ago with the
	// all-time peak, today with fresher numbers; 1 and 2 days ago are holes.
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`INSERT INTO server_stats_daily (day, new_accounts, private_messages) VALUES ($1, 5, 10)`, day(100))
	exec(`INSERT INTO server_stats_daily (day, new_accounts, private_messages, group_messages, channel_posts, peak_online, peak_online_at, active_users, calls)
VALUES ($1, 2, 7, 3, 1, 150, $2, 400, 9)`, day(3), day(3).Add(19*time.Hour))
	exec(`INSERT INTO server_stats_daily (day, new_accounts, private_messages, peak_online, peak_online_at, active_users)
VALUES ($1, 1, 4, 120, $2, 300)`, day(0), day(0).Add(time.Hour))
	exec(`INSERT INTO server_stats_active_clients (day, user_id, client, os) VALUES ($1, 1, 'android', 'android'), ($1, 2, 'android', 'android'), ($1, 2, 'web', 'ios'), ($2, 3, 'desktop', 'windows')`, day(0), day(3))
	exec(`INSERT INTO server_stats_online_samples (sampled_at, online) VALUES (now() - interval '10 minutes', 80), (now() - interval '2 days', 999)`)

	month, err := read.DashboardActivityRange(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if !month.History || len(month.Days) != 30 {
		t.Fatalf("30-day range: history=%v days=%d, want true/30", month.History, len(month.Days))
	}
	last := month.Days[len(month.Days)-1]
	if last.Date != today.Format("2006-01-02") || last.PeakOnline == nil || *last.PeakOnline != 120 || last.ActiveUsers == nil || *last.ActiveUsers != 300 {
		t.Fatalf("today: %+v", last)
	}
	if len(last.Apps) != 2 || last.Apps["android/android"] != 2 || last.Apps["web/ios"] != 1 {
		t.Fatalf("today apps: %v", last.Apps)
	}
	if apps := month.Days[len(month.Days)-4].Apps; len(apps) != 1 || apps["desktop/windows"] != 1 {
		t.Fatalf("3 days ago apps: %v", apps)
	}
	if hole := month.Days[len(month.Days)-2]; hole.PeakOnline != nil || hole.Messages != 0 {
		t.Fatalf("filled hole should be empty: %+v", hole)
	}
	if peak := month.Days[len(month.Days)-4]; peak.Messages != 11 || peak.Calls == nil || *peak.Calls != 9 {
		t.Fatalf("3 days ago: messages=%d calls=%v", peak.Messages, peak.Calls)
	}
	if month.PeakOnline == nil || *month.PeakOnline != 150 || month.PeakOnlineDay != day(3).Format("2006-01-02") {
		t.Fatalf("all-time peak: %v on %q", month.PeakOnline, month.PeakOnlineDay)
	}

	all, err := read.DashboardActivityRange(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Days) != 101 || all.Days[0].NewUsers != 5 || all.FirstDay != day(100).Format("2006-01-02") {
		t.Fatalf("all range: days=%d first=%+v firstDay=%q", len(all.Days), all.Days[0], all.FirstDay)
	}

	curve, err := read.OnlineCurve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(curve.Points) != 1 || curve.Points[0].Online != 80 {
		t.Fatalf("online curve: %+v, want one point of 80 (the 2-day-old sample is out of range)", curve.Points)
	}
}

func TestParseActivityRange(t *testing.T) {
	for in, want := range map[string]int{"": 30, "30": 30, "90": 90, "365": 365, "all": 0} {
		if got, ok := parseActivityRange(in); !ok || got != want {
			t.Errorf("parseActivityRange(%q) = %d, %v", in, got, ok)
		}
	}
	for _, bad := range []string{"7", "abc", "-1"} {
		if _, ok := parseActivityRange(bad); ok {
			t.Errorf("parseActivityRange(%q) accepted", bad)
		}
	}
}
