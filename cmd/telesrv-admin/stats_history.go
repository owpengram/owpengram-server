package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

// The overview's history comes from the server_stats_* tables that the live
// server's collector (internal/app/serverstats) keeps: one row per UTC day,
// kept for good, plus a once-a-minute "online now" curve.

// parseActivityRange maps the overview's range picker to a day count; 0 is
// the whole history.
func parseActivityRange(v string) (int, bool) {
	switch v {
	case "", "30":
		return activityDays, true
	case "all":
		return 0, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || (n != 90 && n != 365) {
		return 0, false
	}
	return n, true
}

// DashboardActivityRange is the history for the last `days` UTC days (0 = all
// of it). Until the collector has written its first rows it falls back to the
// raw-table count of the last activityDays.
func (s *readStore) DashboardActivityRange(ctx context.Context, days int) (DashboardActivity, error) {
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var from time.Time
	if days > 0 {
		from = today.AddDate(0, 0, -(days - 1))
	}

	var out DashboardActivity
	var list []DayActivity
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		rows, err := s.pool.Query(gctx, `
SELECT to_char(day, 'YYYY-MM-DD'), new_accounts, new_bots, new_groups, new_channels,
       private_messages, group_messages, channel_posts, photos, documents, media_bytes, group_calls,
       peak_online, peak_online_at, active_users, calls, calls_answered
FROM server_stats_daily
WHERE day >= $1 AND day <= $2
ORDER BY day`, from, today)
		if err != nil {
			return fmt.Errorf("daily stats: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d DayActivity
			var peakAt *time.Time
			var peak, active, calls, answered *int32
			if err := rows.Scan(&d.Date, &d.NewUsers, &d.NewBots, &d.NewGroups, &d.NewChannels,
				&d.PrivateMessages, &d.GroupMessages, &d.ChannelPosts, &d.Photos, &d.Documents, &d.MediaBytes, &d.GroupCalls,
				&peak, &peakAt, &active, &calls, &answered); err != nil {
				return fmt.Errorf("daily stats: %w", err)
			}
			d.Messages = d.PrivateMessages + d.GroupMessages + d.ChannelPosts
			d.PeakOnline, d.ActiveUsers, d.Calls, d.CallsAnswered = widen(peak), widen(active), widen(calls), widen(answered)
			if peakAt != nil {
				d.PeakOnlineAt = peakAt.UTC().Format(time.RFC3339)
			}
			list = append(list, d)
		}
		return rows.Err()
	})
	apps := map[string]map[string]int64{}
	g.Go(func() error {
		rows, err := s.pool.Query(gctx, `
SELECT to_char(day, 'YYYY-MM-DD'), client || '/' || os, count(*)
FROM server_stats_active_clients
WHERE day >= $1 AND day <= $2
GROUP BY 1, 2`, from, today)
		if err != nil {
			return fmt.Errorf("active apps: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var day, app string
			var n int64
			if err := rows.Scan(&day, &app, &n); err != nil {
				return fmt.Errorf("active apps: %w", err)
			}
			if apps[day] == nil {
				apps[day] = map[string]int64{}
			}
			apps[day][app] = n
		}
		return rows.Err()
	})
	g.Go(func() error {
		var peak *int32
		var day *string
		var at *time.Time
		err := s.pool.QueryRow(gctx, `
SELECT peak_online, to_char(day, 'YYYY-MM-DD'), peak_online_at
FROM server_stats_daily
WHERE peak_online IS NOT NULL
ORDER BY peak_online DESC, day DESC
LIMIT 1`).Scan(&peak, &day, &at)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("all-time peak: %w", err)
		}
		out.PeakOnline = widen(peak)
		if day != nil {
			out.PeakOnlineDay = *day
		}
		if at != nil {
			out.PeakOnlineAt = at.UTC().Format(time.RFC3339)
		}
		return nil
	})
	g.Go(func() error {
		var first *string
		if err := s.pool.QueryRow(gctx, `SELECT to_char(min(day), 'YYYY-MM-DD') FROM server_stats_daily`).Scan(&first); err != nil {
			return fmt.Errorf("first stats day: %w", err)
		}
		if first != nil {
			out.FirstDay = *first
		}
		return nil
	})
	g.Go(func() error {
		return s.pool.QueryRow(gctx, `
SELECT
  count(*) FILTER (WHERE last_seen_at > extract(epoch FROM now() - interval '1 day')::bigint),
  count(*) FILTER (WHERE last_seen_at > extract(epoch FROM now() - interval '7 days')::bigint),
  count(*) FILTER (WHERE last_seen_at > extract(epoch FROM now() - interval '30 days')::bigint)
FROM users
WHERE NOT is_bot AND id <> ALL($1::bigint[])`, systemAccountIDs).Scan(&out.ActiveDay, &out.ActiveWeek, &out.ActiveMonth)
	})
	if err := g.Wait(); err != nil {
		return DashboardActivity{}, err
	}
	if len(list) == 0 {
		return s.legacyDashboardActivity(ctx)
	}

	// The collector writes a row for every day, but fill any hole (a day the
	// server was down across) so the charts keep an even time axis.
	start := from
	if days == 0 {
		start, _ = time.Parse("2006-01-02", list[0].Date)
	}
	byDate := make(map[string]DayActivity, len(list))
	for _, d := range list {
		d.Apps = apps[d.Date]
		byDate[d.Date] = d
	}
	for d := start; !d.After(today); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		if day, ok := byDate[key]; ok {
			out.Days = append(out.Days, day)
		} else {
			out.Days = append(out.Days, DayActivity{Date: key})
		}
	}
	out.History = true
	return out, nil
}

func widen(v *int32) *int64 {
	if v == nil {
		return nil
	}
	n := int64(*v)
	return &n
}

// OnlinePoint is one point of the intraday online curve: the highest
// per-minute sample within a 5-minute bucket.
type OnlinePoint struct {
	At     int64 `json:"t"`
	Online int64 `json:"online"`
}

// OnlineCurve is "online now" over the last 24 hours.
type OnlineCurve struct {
	Points []OnlinePoint `json:"points"`
}

func (s *readStore) OnlineCurve(ctx context.Context) (OnlineCurve, error) {
	rows, err := s.pool.Query(ctx, `
SELECT (floor(extract(epoch FROM sampled_at) / 300) * 300)::bigint AS bucket, max(online)
FROM server_stats_online_samples
WHERE sampled_at > now() - interval '24 hours'
GROUP BY 1
ORDER BY 1`)
	if err != nil {
		return OnlineCurve{}, fmt.Errorf("online curve: %w", err)
	}
	defer rows.Close()
	out := OnlineCurve{Points: []OnlinePoint{}}
	for rows.Next() {
		var p OnlinePoint
		if err := rows.Scan(&p.At, &p.Online); err != nil {
			return OnlineCurve{}, fmt.Errorf("online curve: %w", err)
		}
		out.Points = append(out.Points, p)
	}
	return out, rows.Err()
}

func (s *server) handleDashboardOnlineAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	curve, err := s.stats.online.Get(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, curve)
}
