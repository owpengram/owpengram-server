// Package serverstats keeps the server's statistics history for the admin
// Overview: the peak "online now" of every day, the accounts active on every
// day and the apps they used, per-day sign-ups, messages, media and calls, and
// a once-a-minute online curve. It runs inside the live server (the only
// process that sees calls) and writes to the server_stats_* tables; the admin
// panel only reads them.
//
// Days are UTC, like the rest of the Overview.
package serverstats

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

const (
	// SampleInterval is how often "online now" is sampled.
	SampleInterval = time.Minute
	// rollupInterval is how often today's and yesterday's counts are recomputed.
	rollupInterval = 5 * time.Minute
	// onlineWindow matches the Overview's "Online now": seen in the last 5 minutes
	// (the server's own userOnlineTTL).
	onlineWindow = 5 * time.Minute
)

// clientExpr and osExpr classify an authorization row (alias a) for
// server_stats_active_clients. The platform the app reports in initConnection
// names the app; the web client's device model is the browser's user agent
// and its system version navigator.platform, which tell a phone's browser
// from a computer's. The iOS app is matched first: its app version has the
// "13.2 (10000)" build suffix the Android rule below also looks for.
const (
	clientExpr = `CASE
  WHEN a.platform = 'ios' THEN 'ios'
  WHEN a.platform = 'android' OR a.app_version LIKE '%(%' THEN 'android'
  WHEN a.platform = 'tdesktop' OR a.app_version ~ ' (x64|x86|arm64)$' THEN 'desktop'
  WHEN a.platform IN ('tweb', 'web', 'webk', 'weba') THEN 'web'
  ELSE 'other' END`
	osExpr = `CASE
  WHEN a.platform = 'ios' THEN 'ios'
  WHEN a.platform = 'android' OR a.app_version LIKE '%(%' THEN 'android'
  WHEN a.system_version IN ('iPhone', 'iPad', 'iPod') OR a.system_version ILIKE 'ios%' OR a.device_model ~ '\((iPhone|iPad|iPod)' THEN 'ios'
  WHEN a.device_model ~ 'Android' THEN 'android'
  WHEN a.system_version ILIKE 'windows%' OR a.system_version = 'Win32' OR a.device_model ~ '\(Windows' THEN 'windows'
  WHEN a.system_version ILIKE 'macos%' OR a.system_version = 'MacIntel' OR a.device_model ~ '\(Macintosh' THEN 'macos'
  WHEN a.system_version ILIKE 'linux%' OR a.device_model ~ '\(X11' THEN 'linux'
  ELSE 'other' END`
)

// Call counters, bumped by the RPC layer and flushed by the collector. Phone
// calls are not stored in the database, so this is the only place they are
// counted.
var (
	callsStarted  atomic.Int64
	callsAnswered atomic.Int64
)

// RecordCallStarted counts a phone.requestCall that created a call.
func RecordCallStarted() { callsStarted.Add(1) }

// RecordCallAnswered counts a call the callee accepted.
func RecordCallAnswered() { callsAnswered.Add(1) }

// Collector samples and rolls up the statistics. Run it once per server.
type Collector struct {
	pool      *pgxpool.Pool
	log       *zap.Logger
	systemIDs []int64
	now       func() time.Time
}

func NewCollector(pool *pgxpool.Pool, log *zap.Logger) *Collector {
	if log == nil {
		log = zap.NewNop()
	}
	return &Collector{pool: pool, log: log, systemIDs: domain.SystemUserIDs(), now: time.Now}
}

// Run backfills history once, then samples every SampleInterval and rolls up
// every rollupInterval until ctx ends. Errors are logged, never fatal: the
// statistics must not take the server down.
func (c *Collector) Run(ctx context.Context) {
	if c == nil || c.pool == nil {
		return
	}
	if err := c.backfill(ctx); err != nil && ctx.Err() == nil {
		c.log.Warn("server stats backfill failed", zap.Error(err))
	}
	c.tick(ctx, true)
	ticker := time.NewTicker(SampleInterval)
	defer ticker.Stop()
	lastRollup := c.now()
	for {
		select {
		case <-ctx.Done():
			c.flushCalls(context.Background(), c.now().UTC())
			return
		case <-ticker.C:
			rollup := c.now().Sub(lastRollup) >= rollupInterval
			if rollup {
				lastRollup = c.now()
			}
			c.tick(ctx, rollup)
		}
	}
}

func (c *Collector) tick(ctx context.Context, rollup bool) {
	now := c.now().UTC()
	if err := c.sample(ctx, now); err != nil && ctx.Err() == nil {
		c.log.Warn("server stats sample failed", zap.Error(err))
	}
	c.flushCalls(ctx, now)
	if !rollup {
		return
	}
	today := dayStart(now)
	if err := c.rollup(ctx, today.AddDate(0, 0, -1), today.AddDate(0, 0, 1)); err != nil && ctx.Err() == nil {
		c.log.Warn("server stats rollup failed", zap.Error(err))
	}
}

// sample records "online now", raises today's peak and marks who was active.
func (c *Collector) sample(ctx context.Context, now time.Time) error {
	var online int
	if err := c.pool.QueryRow(ctx, `
SELECT count(*)
FROM users
WHERE NOT is_bot
  AND id <> ALL($1::bigint[])
  AND last_seen_at > $2`, c.systemIDs, now.Add(-onlineWindow).Unix()).Scan(&online); err != nil {
		return fmt.Errorf("count online: %w", err)
	}
	today := dayStart(now)
	batch := &pgx.Batch{}
	batch.Queue(`
INSERT INTO server_stats_online_samples (sampled_at, online) VALUES ($1, $2)
ON CONFLICT (sampled_at) DO UPDATE SET online = GREATEST(server_stats_online_samples.online, EXCLUDED.online)`,
		now.Truncate(time.Minute), online)
	batch.Queue(`
INSERT INTO server_stats_daily (day, peak_online, peak_online_at) VALUES ($1, $2, $3)
ON CONFLICT (day) DO UPDATE SET peak_online = EXCLUDED.peak_online, peak_online_at = EXCLUDED.peak_online_at, updated_at = now()
WHERE server_stats_daily.peak_online IS NULL OR server_stats_daily.peak_online < EXCLUDED.peak_online`,
		today, online, now)
	// Everyone seen since yesterday began, filed under the day they were last
	// seen. Re-reading that window every minute (a range scan on
	// users_last_seen_idx) means a restart or a slow minute loses nobody.
	batch.Queue(`
INSERT INTO server_stats_active_users (day, user_id)
SELECT (to_timestamp(last_seen_at) AT TIME ZONE 'UTC')::date, id
FROM users
WHERE NOT is_bot
  AND id <> ALL($1::bigint[])
  AND last_seen_at >= $2
ON CONFLICT DO NOTHING`, c.systemIDs, today.AddDate(0, 0, -1).Unix())
	// The same accounts by the app they used: every authorization that
	// connected on the day the account was last seen. A connection that stays
	// open past midnight does not reconnect, so an account with none that day
	// counts under the app it connected from most recently.
	batch.Queue(`
INSERT INTO server_stats_active_clients (day, user_id, client, os)
SELECT DISTINCT u.day, u.id, `+clientExpr+`, `+osExpr+`
FROM (
  SELECT (to_timestamp(last_seen_at) AT TIME ZONE 'UTC')::date AS day, id
  FROM users
  WHERE NOT is_bot
    AND id <> ALL($1::bigint[])
    AND last_seen_at >= $2
) u
JOIN LATERAL (
  SELECT z.platform, z.system_version, z.device_model, z.app_version
  FROM authorizations z
  WHERE z.user_id = u.id AND NOT z.password_pending
    AND z.active_at >= (u.day::timestamp AT TIME ZONE 'UTC')
  UNION ALL
  (SELECT z.platform, z.system_version, z.device_model, z.app_version
   FROM authorizations z
   WHERE z.user_id = u.id AND NOT z.password_pending
   ORDER BY z.active_at DESC
   LIMIT 1)
) a ON true
ON CONFLICT DO NOTHING`, c.systemIDs, today.AddDate(0, 0, -1).Unix())
	batch.Queue(`
UPDATE server_stats_daily d
SET active_users = a.n, updated_at = now()
FROM (SELECT day, count(*)::int AS n FROM server_stats_active_users WHERE day >= $1 GROUP BY day) a
WHERE d.day = a.day AND d.active_users IS DISTINCT FROM a.n`, today.AddDate(0, 0, -1))
	return c.pool.SendBatch(ctx, batch).Close()
}

// flushCalls adds the calls counted since the last flush to today's row. On
// failure the counts go back, to be retried on the next tick.
func (c *Collector) flushCalls(ctx context.Context, now time.Time) {
	started := callsStarted.Swap(0)
	answered := callsAnswered.Swap(0)
	_, err := c.pool.Exec(ctx, `
INSERT INTO server_stats_daily (day, calls, calls_answered) VALUES ($1, $2, $3)
ON CONFLICT (day) DO UPDATE SET
  calls = COALESCE(server_stats_daily.calls, 0) + EXCLUDED.calls,
  calls_answered = COALESCE(server_stats_daily.calls_answered, 0) + EXCLUDED.calls_answered,
  updated_at = now()`, dayStart(now), started, answered)
	if err != nil {
		callsStarted.Add(started)
		callsAnswered.Add(answered)
		if ctx.Err() == nil {
			c.log.Warn("server stats call flush failed", zap.Error(err))
		}
	}
}

// backfill rolls up every day from the first account to today once, when the
// table has no history yet (the first start after the migration).
func (c *Collector) backfill(ctx context.Context) error {
	today := dayStart(c.now().UTC())
	var hasHistory bool
	if err := c.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM server_stats_daily WHERE day < $1)`, today).Scan(&hasHistory); err != nil {
		return fmt.Errorf("check history: %w", err)
	}
	if hasHistory {
		return nil
	}
	var first *time.Time
	if err := c.pool.QueryRow(ctx, `SELECT min(created_at) FROM users`).Scan(&first); err != nil {
		return fmt.Errorf("first account: %w", err)
	}
	if first == nil {
		return nil
	}
	from := dayStart(first.UTC())
	started := time.Now()
	if err := c.rollup(ctx, from, today.AddDate(0, 0, 1)); err != nil {
		return err
	}
	c.log.Info("server stats history backfilled",
		zap.String("from", from.Format(time.DateOnly)),
		zap.Duration("took", time.Since(started)),
	)
	return nil
}

// dayCounts is what rollup recomputes from the raw tables.
type dayCounts struct {
	newAccounts, newBots, newGroups, newChannels int64
	private, group, channel                      int64
	photos, documents, mediaBytes, groupCalls    int64
}

// rollup recomputes the raw-table counts for the days in [from, to) and
// writes one row per day, days with no activity included. It never touches
// the sampled columns (peak online, active users, calls).
func (c *Collector) rollup(ctx context.Context, from, to time.Time) error {
	days := map[time.Time]*dayCounts{}
	for d := from; d.Before(to); d = d.AddDate(0, 0, 1) {
		days[d] = &dayCounts{}
	}
	queries := []struct {
		name  string
		sql   string
		args  []any
		apply func(d *dayCounts, a, b int64)
	}{
		{"accounts", `
SELECT (created_at AT TIME ZONE 'UTC')::date, count(*) FILTER (WHERE NOT is_bot), count(*) FILTER (WHERE is_bot)
FROM users WHERE id <> ALL($1::bigint[]) AND created_at >= $2 AND created_at < $3 GROUP BY 1`,
			[]any{c.systemIDs, from, to}, func(d *dayCounts, a, b int64) { d.newAccounts, d.newBots = a, b }},
		{"channels", `
SELECT (created_at AT TIME ZONE 'UTC')::date, count(*) FILTER (WHERE megagroup), count(*) FILTER (WHERE broadcast)
FROM channels WHERE created_at >= $1 AND created_at < $2 GROUP BY 1`,
			[]any{from, to}, func(d *dayCounts, a, b int64) { d.newGroups, d.newChannels = a, b }},
		{"private messages", `
SELECT (to_timestamp(message_date) AT TIME ZONE 'UTC')::date, count(*), 0
FROM private_messages WHERE message_date >= $1 AND message_date < $2 GROUP BY 1`,
			[]any{from.Unix(), to.Unix()}, func(d *dayCounts, a, _ int64) { d.private = a }},
		{"channel messages", `
SELECT (to_timestamp(m.message_date) AT TIME ZONE 'UTC')::date, count(*) FILTER (WHERE NOT ch.broadcast), count(*) FILTER (WHERE ch.broadcast)
FROM channel_messages m JOIN channels ch ON ch.id = m.channel_id
WHERE NOT m.deleted AND m.message_date >= $1 AND m.message_date < $2 GROUP BY 1`,
			[]any{from.Unix(), to.Unix()}, func(d *dayCounts, a, b int64) { d.group, d.channel = a, b }},
		{"photos", `
SELECT (created_at AT TIME ZONE 'UTC')::date, count(*), 0
FROM photos WHERE created_at >= $1 AND created_at < $2 GROUP BY 1`,
			[]any{from, to}, func(d *dayCounts, a, _ int64) { d.photos = a }},
		{"documents", `
SELECT (created_at AT TIME ZONE 'UTC')::date, count(*), 0
FROM documents WHERE created_at >= $1 AND created_at < $2 GROUP BY 1`,
			[]any{from, to}, func(d *dayCounts, a, _ int64) { d.documents = a }},
		{"media bytes", `
SELECT (created_at AT TIME ZONE 'UTC')::date, COALESCE(sum(size), 0)::bigint, 0
FROM file_blobs WHERE created_at >= $1 AND created_at < $2 GROUP BY 1`,
			[]any{from, to}, func(d *dayCounts, a, _ int64) { d.mediaBytes = a }},
		{"group calls", `
SELECT (to_timestamp(created_at) AT TIME ZONE 'UTC')::date, count(*), 0
FROM group_calls WHERE created_at >= $1 AND created_at < $2 GROUP BY 1`,
			[]any{from.Unix(), to.Unix()}, func(d *dayCounts, a, _ int64) { d.groupCalls = a }},
	}
	for _, q := range queries {
		rows, err := c.pool.Query(ctx, q.sql, q.args...)
		if err != nil {
			return fmt.Errorf("%s by day: %w", q.name, err)
		}
		for rows.Next() {
			var day time.Time
			var a, b int64
			if err := rows.Scan(&day, &a, &b); err != nil {
				rows.Close()
				return fmt.Errorf("%s by day: %w", q.name, err)
			}
			d := days[time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)]
			if d == nil {
				continue
			}
			q.apply(d, a, b)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("%s by day: %w", q.name, err)
		}
	}

	batch := &pgx.Batch{}
	for day, d := range days {
		batch.Queue(`
INSERT INTO server_stats_daily (day, new_accounts, new_bots, new_groups, new_channels,
  private_messages, group_messages, channel_posts, photos, documents, media_bytes, group_calls)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (day) DO UPDATE SET
  new_accounts = EXCLUDED.new_accounts, new_bots = EXCLUDED.new_bots,
  new_groups = EXCLUDED.new_groups, new_channels = EXCLUDED.new_channels,
  private_messages = EXCLUDED.private_messages, group_messages = EXCLUDED.group_messages,
  channel_posts = EXCLUDED.channel_posts, photos = EXCLUDED.photos, documents = EXCLUDED.documents,
  media_bytes = EXCLUDED.media_bytes, group_calls = EXCLUDED.group_calls, updated_at = now()`,
			day, d.newAccounts, d.newBots, d.newGroups, d.newChannels,
			d.private, d.group, d.channel, d.photos, d.documents, d.mediaBytes, d.groupCalls)
	}
	if err := c.pool.SendBatch(ctx, batch).Close(); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("write daily rows: %w", err)
	}
	return nil
}

func dayStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
