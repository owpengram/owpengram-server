package postgres

import (
	"context"
	"fmt"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/app/evasion"
	"telesrv/internal/store/postgres/sqlcgen"
)

// EvasionStore implements evasion.Store (login history, profile history,
// IP bans, freeze-network lookups).
type EvasionStore struct {
	db sqlcgen.DBTX
}

func NewEvasionStore(db sqlcgen.DBTX) *EvasionStore { return &EvasionStore{db: db} }

var _ evasion.Store = (*EvasionStore)(nil)

// ---------------------------------------------------------------------------
// Login history

func (s *EvasionStore) RecordLogin(ctx context.Context, r evasion.LoginRecord) error {
	_, err := s.db.Exec(ctx, `
INSERT INTO login_history (user_id, auth_key_id, ip, subnet, event, device_model, platform,
  system_version, app_version, api_id, layer, lang_code)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
ON CONFLICT (user_id, auth_key_id, ip) DO UPDATE SET
  last_seen_at = now(),
  device_model = CASE WHEN EXCLUDED.device_model <> '' THEN EXCLUDED.device_model ELSE login_history.device_model END,
  platform = CASE WHEN EXCLUDED.platform <> '' THEN EXCLUDED.platform ELSE login_history.platform END,
  system_version = CASE WHEN EXCLUDED.system_version <> '' THEN EXCLUDED.system_version ELSE login_history.system_version END,
  app_version = CASE WHEN EXCLUDED.app_version <> '' THEN EXCLUDED.app_version ELSE login_history.app_version END,
  api_id = CASE WHEN EXCLUDED.api_id <> 0 THEN EXCLUDED.api_id ELSE login_history.api_id END,
  layer = CASE WHEN EXCLUDED.layer <> 0 THEN EXCLUDED.layer ELSE login_history.layer END,
  lang_code = CASE WHEN EXCLUDED.lang_code <> '' THEN EXCLUDED.lang_code ELSE login_history.lang_code END`,
		r.UserID, r.AuthKeyID, r.IP, r.Subnet, r.Event, r.DeviceModel, r.Platform,
		r.SystemVersion, r.AppVersion, int32(r.APIID), int32(r.Layer), r.LangCode)
	if err != nil {
		return fmt.Errorf("record login history: %w", err)
	}
	return nil
}

// TouchLogin records the address of an already logged-in session; unknown or
// password-pending keys are ignored.
func (s *EvasionStore) TouchLogin(ctx context.Context, authKeyID int64, ip, subnet string, m evasion.ClientMeta) error {
	_, err := s.db.Exec(ctx, `
INSERT INTO login_history (user_id, auth_key_id, ip, subnet, event, device_model, platform,
  system_version, app_version, api_id, layer, lang_code)
SELECT a.user_id, a.auth_key_id, $2, $3, 'ip_change',
  COALESCE(NULLIF($4, ''), a.device_model), COALESCE(NULLIF($5, ''), a.platform),
  COALESCE(NULLIF($6, ''), a.system_version), COALESCE(NULLIF($7, ''), a.app_version),
  CASE WHEN $8::int <> 0 THEN $8::int ELSE a.api_id END,
  CASE WHEN $9::int <> 0 THEN $9::int ELSE a.layer END, $10
FROM authorizations a
WHERE a.auth_key_id = $1 AND a.user_id > 0 AND NOT a.password_pending
ON CONFLICT (user_id, auth_key_id, ip) DO UPDATE SET
  last_seen_at = now(),
  lang_code = CASE WHEN EXCLUDED.lang_code <> '' THEN EXCLUDED.lang_code ELSE login_history.lang_code END`,
		authKeyID, ip, subnet, m.DeviceModel, m.Platform, m.SystemVersion, m.AppVersion,
		int32(m.APIID), int32(m.Layer), m.LangCode)
	if err != nil {
		return fmt.Errorf("touch login history: %w", err)
	}
	return nil
}

func (s *EvasionStore) LoginHistory(ctx context.Context, userID int64, limit int) ([]evasion.LoginRecord, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(ctx, `
SELECT id, user_id, auth_key_id, ip, subnet, event, device_model, platform, system_version,
  app_version, api_id, layer, lang_code, first_seen_at, last_seen_at
FROM login_history WHERE user_id = $1
ORDER BY last_seen_at DESC, id DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("list login history: %w", err)
	}
	defer rows.Close()
	out := []evasion.LoginRecord{}
	for rows.Next() {
		var r evasion.LoginRecord
		var apiID, layer int32
		if err := rows.Scan(&r.ID, &r.UserID, &r.AuthKeyID, &r.IP, &r.Subnet, &r.Event, &r.DeviceModel,
			&r.Platform, &r.SystemVersion, &r.AppVersion, &apiID, &layer, &r.LangCode,
			&r.FirstSeenAt, &r.LastSeenAt); err != nil {
			return nil, err
		}
		r.APIID, r.Layer = int(apiID), int(layer)
		r.SessionHash = evasion.SessionHash(r.AuthKeyID)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *EvasionStore) ProfileHistory(ctx context.Context, peerType string, peerID int64, limit int) ([]evasion.ProfileChange, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(ctx, `
SELECT id, peer_type, peer_id, field, old_value, new_value, changed_at
FROM profile_history WHERE peer_type = $1 AND peer_id = $2
ORDER BY changed_at DESC, id DESC LIMIT $3`, peerType, peerID, limit)
	if err != nil {
		return nil, fmt.Errorf("list profile history: %w", err)
	}
	defer rows.Close()
	out := []evasion.ProfileChange{}
	for rows.Next() {
		var c evasion.ProfileChange
		if err := rows.Scan(&c.ID, &c.PeerType, &c.PeerID, &c.Field, &c.OldValue, &c.NewValue, &c.ChangedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// PruneHistory deletes history older than before, except for accounts that
// are frozen (the freeze row still says frozen, whether or not the account
// was deleted afterwards), and except the newest
// name/username/title row of each field (the current value).
func (s *EvasionStore) PruneHistory(ctx context.Context, before time.Time, limit int) (int64, error) {
	if limit <= 0 {
		limit = 5000
	}
	tag, err := s.db.Exec(ctx, `
DELETE FROM login_history WHERE id IN (
  SELECT lh.id FROM login_history lh
  WHERE lh.last_seen_at < $1
    AND NOT EXISTS (SELECT 1 FROM account_restrictions ar WHERE ar.user_id = lh.user_id AND ar.frozen)
  LIMIT $2)`, before, limit)
	if err != nil {
		return 0, fmt.Errorf("prune login history: %w", err)
	}
	n := tag.RowsAffected()
	tag, err = s.db.Exec(ctx, `
DELETE FROM profile_history WHERE id IN (
  SELECT ph.id FROM profile_history ph
  WHERE ph.changed_at < $1
    AND NOT (ph.peer_type = 'user' AND EXISTS (
      SELECT 1 FROM account_restrictions ar WHERE ar.user_id = ph.peer_id AND ar.frozen))
    AND EXISTS (SELECT 1 FROM profile_history newer
      WHERE newer.peer_type = ph.peer_type AND newer.peer_id = ph.peer_id AND newer.field = ph.field
        AND (newer.changed_at, newer.id) > (ph.changed_at, ph.id))
  LIMIT $2)`, before, limit)
	if err != nil {
		return n, fmt.Errorf("prune profile history: %w", err)
	}
	return n + tag.RowsAffected(), nil
}

// ---------------------------------------------------------------------------
// Signals

func (s *EvasionStore) LoadProfiles(ctx context.Context, userIDs []int64, since time.Time) (map[int64]*evasion.Profile, error) {
	out := make(map[int64]*evasion.Profile, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `
SELECT u.id, COALESCE(u.signup_email, ''), COALESCE(ap.login_email, ''), COALESCE(u.username, '')
FROM users u LEFT JOIN account_passwords ap ON ap.user_id = u.id
WHERE u.id = ANY($1)`, userIDs)
	if err != nil {
		return nil, fmt.Errorf("load evasion profiles: %w", err)
	}
	for rows.Next() {
		var id int64
		var signup, login, username string
		if err := rows.Scan(&id, &signup, &login, &username); err != nil {
			rows.Close()
			return nil, err
		}
		p := &evasion.Profile{UserID: id}
		for _, e := range []string{signup, login} {
			if e != "" && !evasionHasString(p.Emails, e) {
				p.Emails = append(p.Emails, e)
			}
		}
		if username != "" {
			p.Usernames = append(p.Usernames, username)
		}
		out[id] = p
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.db.Query(ctx, `
SELECT DISTINCT peer_id, new_value FROM profile_history
WHERE peer_type = 'user' AND field = 'username' AND new_value <> '' AND peer_id = ANY($1)`, userIDs)
	if err != nil {
		return nil, fmt.Errorf("load username history: %w", err)
	}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return nil, err
		}
		if p := out[id]; p != nil && !evasionHasString(p.Usernames, name) {
			p.Usernames = append(p.Usernames, name)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.db.Query(ctx, `
SELECT user_id, auth_key_id, ip, subnet, device_model, system_version, app_version, NULL::timestamptz
FROM login_history WHERE user_id = ANY($1) AND last_seen_at >= $2
UNION ALL
SELECT user_id, auth_key_id, ip, '', device_model, system_version, app_version, active_at
FROM authorizations WHERE user_id = ANY($1) AND NOT password_pending`, userIDs, since)
	if err != nil {
		return nil, fmt.Errorf("load evasion sessions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var sess evasion.Session
		var active *time.Time
		if err := rows.Scan(&id, &sess.AuthKeyID, &sess.IP, &sess.Subnet, &sess.DeviceModel,
			&sess.SystemVersion, &sess.AppVersion, &active); err != nil {
			return nil, err
		}
		sess.IP = evasion.NormalizeIP(sess.IP)
		if sess.Subnet == "" {
			sess.Subnet = evasion.SubnetOf(sess.IP)
		}
		if active != nil {
			sess.ActiveAt = *active
		}
		if p := out[id]; p != nil {
			p.Sessions = append(p.Sessions, sess)
		}
	}
	return out, rows.Err()
}

func (s *EvasionStore) SignalCandidates(ctx context.Context, p *evasion.Profile, since time.Time, limit int) ([]int64, error) {
	if p == nil {
		return nil, nil
	}
	var keys []int64
	var ips, subnets, models, versions, apps []string
	var actives []time.Time
	for _, sess := range p.Sessions {
		if sess.AuthKeyID != 0 {
			keys = append(keys, sess.AuthKeyID)
		}
		if sess.IP != "" {
			ips = append(ips, sess.IP)
		}
		if sess.Subnet != "" {
			subnets = append(subnets, sess.Subnet)
		}
		if sess.DeviceModel != "" {
			models = append(models, sess.DeviceModel)
			versions = append(versions, sess.SystemVersion)
			if !sess.ActiveAt.IsZero() {
				apps = append(apps, sess.AppVersion)
				actives = append(actives, sess.ActiveAt)
			}
		}
	}
	if len(keys)+len(ips)+len(subnets)+len(models) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 300
	}
	// Device-only matches are the weakest and the most common, so stronger
	// matches are ranked first and the limit cuts the device tail.
	rows, err := s.db.Query(ctx, `
WITH c AS (
  SELECT lh.user_id,
    max(CASE WHEN lh.auth_key_id <> 0 AND lh.auth_key_id = ANY($2) THEN 4
             WHEN lh.ip <> '' AND lh.ip = ANY($3) THEN 3
             WHEN lh.subnet <> '' AND lh.subnet = ANY($4) THEN 2
             ELSE 1 END) AS strength
  FROM login_history lh
  WHERE lh.user_id <> $1 AND lh.last_seen_at >= $7
    AND ((lh.auth_key_id <> 0 AND lh.auth_key_id = ANY($2))
      OR (lh.ip <> '' AND lh.ip = ANY($3))
      OR (lh.subnet <> '' AND lh.subnet = ANY($4))
      OR (lh.device_model <> '' AND (lh.device_model, lh.system_version) IN
            (SELECT m, v FROM unnest($5::text[], $6::text[]) AS d(m, v))))
  GROUP BY lh.user_id
  UNION ALL
  SELECT b.user_id, 3 AS strength
  FROM authorizations b
  JOIN unnest($5::text[], $6::text[], $8::text[], $9::timestamptz[]) AS a(m, v, app, at)
    ON b.device_model = a.m AND b.system_version = a.v AND b.app_version = a.app
   AND b.active_at BETWEEN a.at - interval '2 seconds' AND a.at + interval '2 seconds'
  WHERE b.user_id <> $1 AND b.user_id > 0 AND a.at IS NOT NULL
)
SELECT c.user_id FROM c
GROUP BY c.user_id
ORDER BY max(c.strength) DESC, c.user_id
LIMIT $10`,
		p.UserID, keys, ips, subnets, models, versions, since, padStrings(apps, len(models)),
		padTimes(actives, len(models)), limit)
	if err != nil {
		return nil, fmt.Errorf("evasion signal candidates: %w", err)
	}
	return scanIDs(rows)
}

// padStrings/padTimes align the co-activity arrays with the device arrays
// for the unnest join (missing entries become NULL and never match).
func padStrings(v []string, n int) []*string {
	out := make([]*string, n)
	for i := range v {
		if i < n {
			s := v[i]
			out[i] = &s
		}
	}
	return out
}

func padTimes(v []time.Time, n int) []*time.Time {
	out := make([]*time.Time, n)
	for i := range v {
		if i < n {
			t := v[i]
			out[i] = &t
		}
	}
	return out
}

func (s *EvasionStore) NameCandidates(ctx context.Context, stems []string, limit int) ([]int64, error) {
	if len(stems) == 0 {
		return nil, nil
	}
	patterns := make([]string, 0, len(stems))
	for _, st := range stems {
		patterns = append(patterns, "%"+st+"%")
	}
	if limit <= 0 {
		limit = 300
	}
	rows, err := s.db.Query(ctx, `
SELECT u.id FROM users u LEFT JOIN account_passwords ap ON ap.user_id = u.id
WHERE NOT u.is_bot AND (
     regexp_replace(lower(split_part(u.signup_email, '@', 1)), '[^[:alpha:]]', '', 'g') LIKE ANY ($1)
  OR regexp_replace(lower(split_part(COALESCE(ap.login_email, ''), '@', 1)), '[^[:alpha:]]', '', 'g') LIKE ANY ($1)
  OR regexp_replace(lower(u.username), '[^[:alpha:]]', '', 'g') LIKE ANY ($1)
  OR EXISTS (SELECT 1 FROM profile_history ph
      WHERE ph.peer_type = 'user' AND ph.peer_id = u.id AND ph.field = 'username' AND ph.new_value <> ''
        AND regexp_replace(lower(ph.new_value), '[^[:alpha:]]', '', 'g') LIKE ANY ($1)))
LIMIT $2`, patterns, limit)
	if err != nil {
		return nil, fmt.Errorf("evasion name candidates: %w", err)
	}
	return scanIDs(rows)
}

func (s *EvasionStore) AccountsPerIP(ctx context.Context, ips []string, since time.Time) (map[string]int, error) {
	return s.accountsPer(ctx, "ip", ips, since)
}

func (s *EvasionStore) AccountsPerSubnet(ctx context.Context, subnets []string, since time.Time) (map[string]int, error) {
	return s.accountsPer(ctx, "subnet", subnets, since)
}

func (s *EvasionStore) accountsPer(ctx context.Context, col string, values []string, since time.Time) (map[string]int, error) {
	out := make(map[string]int, len(values))
	if len(values) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `
SELECT `+col+`, count(DISTINCT user_id) FROM login_history
WHERE `+col+` = ANY($1) AND last_seen_at >= $2
GROUP BY `+col, values, since)
	if err != nil {
		return nil, fmt.Errorf("count accounts per %s: %w", col, err)
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		var n int
		if err := rows.Scan(&v, &n); err != nil {
			return nil, err
		}
		out[v] = n
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// IP bans

const ipBanColumns = `id, network::text, reason, actor, created_at, expires_at, lifted_by, lifted_at`

func scanIPBan(row pgx.Row) (evasion.IPBan, error) {
	var b evasion.IPBan
	var network string
	if err := row.Scan(&b.ID, &network, &b.Reason, &b.Actor, &b.CreatedAt, &b.ExpiresAt, &b.LiftedBy, &b.LiftedAt); err != nil {
		return evasion.IPBan{}, err
	}
	p, err := netip.ParsePrefix(network)
	if err != nil {
		return evasion.IPBan{}, fmt.Errorf("ip ban %d: %w", b.ID, err)
	}
	b.Network = p
	b.Text = p.String()
	b.Active = b.LiftedAt == nil && time.Now().Before(b.ExpiresAt)
	return b, nil
}

func (s *EvasionStore) AddIPBan(ctx context.Context, b evasion.IPBan) (evasion.IPBan, error) {
	out, err := scanIPBan(s.db.QueryRow(ctx, `
INSERT INTO ip_bans (network, reason, actor, expires_at) VALUES ($1::cidr, $2, $3, $4)
RETURNING `+ipBanColumns, b.Network.String(), b.Reason, b.Actor, b.ExpiresAt))
	if err != nil {
		return evasion.IPBan{}, fmt.Errorf("add ip ban: %w", err)
	}
	return out, nil
}

func (s *EvasionStore) LiftIPBan(ctx context.Context, id int64, actor string) (bool, error) {
	tag, err := s.db.Exec(ctx, `
UPDATE ip_bans SET lifted_at = now(), lifted_by = $2 WHERE id = $1 AND lifted_at IS NULL`, id, actor)
	if err != nil {
		return false, fmt.Errorf("lift ip ban: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *EvasionStore) ListIPBans(ctx context.Context, includeInactive bool, limit int) ([]evasion.IPBan, error) {
	where := "lifted_at IS NULL AND expires_at > now()"
	if includeInactive {
		where = "TRUE"
	}
	if limit <= 0 {
		limit = 1000
	}
	rows, err := s.db.Query(ctx, `SELECT `+ipBanColumns+` FROM ip_bans WHERE `+where+`
ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list ip bans: %w", err)
	}
	defer rows.Close()
	out := []evasion.IPBan{}
	for rows.Next() {
		b, err := scanIPBan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Freeze network helpers

func (s *EvasionStore) OwnedChannels(ctx context.Context, userIDs []int64) (map[int64][]int64, error) {
	return s.ownedBy(ctx, `SELECT creator_user_id, id FROM channels
WHERE creator_user_id = ANY($1) AND NOT deleted ORDER BY id`, userIDs)
}

func (s *EvasionStore) OwnedBots(ctx context.Context, userIDs []int64) (map[int64][]int64, error) {
	return s.ownedBy(ctx, `SELECT b.owner_user_id, b.bot_user_id FROM bots b
JOIN users u ON u.id = b.bot_user_id
WHERE b.owner_user_id = ANY($1) AND u.deleted_at IS NULL ORDER BY b.bot_user_id`, userIDs)
}

func (s *EvasionStore) ownedBy(ctx context.Context, query string, userIDs []int64) (map[int64][]int64, error) {
	out := map[int64][]int64{}
	if len(userIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, query, userIDs)
	if err != nil {
		return nil, fmt.Errorf("list owned peers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var owner, id int64
		if err := rows.Scan(&owner, &id); err != nil {
			return nil, err
		}
		out[owner] = append(out[owner], id)
	}
	return out, rows.Err()
}

func scanIDs(rows pgx.Rows) ([]int64, error) {
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func evasionHasString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
