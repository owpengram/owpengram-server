package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// ListForYouCandidates reads the newest posts of each public broadcast channel
// through the (channel_id, id DESC) history index, stopping at the date window.
func (s *FeedStore) ListForYouCandidates(ctx context.Context, viewerUserID int64, req domain.ForYouCandidatesRequest) (domain.ForYouCandidates, error) {
	out := domain.ForYouCandidates{Channels: map[int64]domain.ForYouChannel{}}
	if viewerUserID == 0 {
		return out, nil
	}
	maxChannels := req.MaxChannels
	if maxChannels <= 0 || maxChannels > domain.MaxForYouCandidateChannels {
		maxChannels = domain.MaxForYouCandidateChannels
	}
	perChannel := req.PerChannel
	if perChannel <= 0 || perChannel > domain.MaxForYouPostsPerChannel {
		perChannel = domain.MaxForYouPostsPerChannel
	}
	query := strings.ToLower(strings.TrimSpace(req.Query))
	createdBefore := req.CreatedBefore
	if createdBefore <= 0 {
		createdBefore = math.MaxInt32
	}
	rows, err := s.db.Query(ctx, `
WITH src AS (
  SELECT c.id, c.title, c.about, COALESCE(c.username, '') AS username, c.participants_count,
         (EXISTS (SELECT 1 FROM channel_members am
                  WHERE am.channel_id = c.id AND am.user_id = $1 AND am.status = 'active')
          OR EXISTS (SELECT 1 FROM channel_news_subscriptions ns
                     WHERE ns.channel_id = c.id AND ns.user_id = $1)) AS following
  FROM channels c
  WHERE NOT c.deleted AND c.broadcast AND NOT c.megagroup AND NOT c.scam AND NOT c.fake
    AND COALESCE(c.username, '') <> ''
    -- Quality gates: a real audience (creator and admins not counted; the
    -- count stops at the threshold), an avatar, some age, an owner in good
    -- standing, and not taken out of For You by an operator.
    AND (c.verified OR (c.participants_count >= $6 AND (
      SELECT count(*) FROM (
        SELECT 1 FROM channel_members mm
        WHERE mm.channel_id = c.id AND mm.status = 'active' AND mm.role = 'member'
        LIMIT $6) enough) >= $6))
    AND COALESCE(c.photo_id, 0) <> 0
    AND c.date <= $7
    AND NOT EXISTS (SELECT 1 FROM feed_excluded_channels fx WHERE fx.channel_id = c.id)
    AND NOT EXISTS (
      SELECT 1 FROM account_restrictions ar
      WHERE ar.user_id = c.creator_user_id AND ar.frozen
        AND (ar.frozen_until IS NULL OR ar.frozen_until > now()))
    AND NOT EXISTS (SELECT 1 FROM feed_hidden_channels h WHERE h.user_id = $1 AND h.channel_id = c.id)
    AND NOT EXISTS (
      SELECT 1 FROM channel_members cm
      WHERE cm.channel_id = c.id AND cm.user_id = $1
        AND (cm.status = 'kicked' OR COALESCE((cm.banned_rights->>'ViewMessages')::boolean, false)))
  ORDER BY c.participants_count DESC, c.id
  LIMIT $3
)
SELECT src.id, src.title, src.about, src.username, src.participants_count, src.following,
       m.id, m.grouped_id, m.message_date, m.views_count, m.has_media, m.text_length, m.reactions,
       m.text_head, m.media_class
FROM src
CROSS JOIN LATERAL (
  SELECT m.id, m.grouped_id, m.message_date, m.views_count,
         (m.media <> '{}'::jsonb AND m.media <> 'null'::jsonb) AS has_media,
         char_length(m.body) AS text_length,
         left(m.body, $8) AS text_head,
         -- Mirrors domain.ForYouMediaClassOf.
         CASE
           WHEN m.media = '{}'::jsonb OR m.media = 'null'::jsonb OR COALESCE(m.media->>'kind', '') = '' THEN ''
           WHEN m.media->>'kind' = 'photo' THEN 'visual'
           WHEN m.media->>'kind' IN ('dice', 'story') THEN 'junk'
           WHEN m.media->>'kind' = 'document'
                AND (m.media->'document'->'attributes' @> '[{"kind":"sticker"}]'
                  OR m.media->'document'->'attributes' @> '[{"kind":"custom_emoji"}]') THEN 'junk'
           WHEN m.media->>'kind' = 'document'
                AND (COALESCE(m.media->'document'->>'mime_type', '') LIKE 'video/%'
                  OR m.media->'document'->'attributes' @> '[{"kind":"video"}]') THEN 'visual'
           ELSE 'other'
         END AS media_class,
         (SELECT count(*) FROM channel_message_reactions r
          WHERE r.channel_id = m.channel_id AND r.message_id = m.id)::int AS reactions
  FROM channel_messages m
  WHERE m.channel_id = src.id
    AND NOT m.deleted
    AND (m.action = '{}'::jsonb OR m.action = 'null'::jsonb)
    AND (m.body <> '' OR (m.media <> '{}'::jsonb AND m.media <> 'null'::jsonb))
    AND ($5 = '' OR strpos(lower(m.body), $5) > 0 OR strpos(lower(src.title), $5) > 0)
    AND NOT EXISTS (
      SELECT 1 FROM feed_post_feedback f
      WHERE f.user_id = $1 AND f.channel_id = m.channel_id AND f.msg_id = m.id AND f.kind < 0)
  ORDER BY m.id DESC
  LIMIT $4
) m
-- Outside the LATERAL: the history scan stops after the newest rows instead
-- of walking a quiet channel's whole past looking for recent posts.
WHERE m.message_date >= $2`, viewerUserID, req.Since, maxChannels, perChannel, query,
		req.MinMembers, createdBefore, domain.ForYouCandidateTextRunes)
	if err != nil {
		return out, fmt.Errorf("list for you candidates: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ch domain.ForYouChannel
		var post domain.ForYouCandidate
		var mediaClass string
		if err := rows.Scan(&ch.ID, &ch.Title, &ch.About, &ch.Username, &ch.Participants, &ch.Following,
			&post.MsgID, &post.GroupedID, &post.Date, &post.Views, &post.HasMedia, &post.TextLength, &post.Reactions,
			&post.Text, &mediaClass); err != nil {
			return out, fmt.Errorf("scan for you candidate: %w", err)
		}
		post.ChannelID = ch.ID
		post.MediaClass = domain.ForYouMediaClass(mediaClass)
		out.Channels[ch.ID] = ch
		out.Posts = append(out.Posts, post)
	}
	return out, rows.Err()
}

// ListFeedPostsByPicks loads picked posts by primary key; album siblings sit
// next to the picked id, so they are looked up in a small id range.
func (s *FeedStore) ListFeedPostsByPicks(ctx context.Context, viewerUserID int64, picks []domain.ForYouPick) (domain.ChannelHistory, error) {
	if viewerUserID == 0 || len(picks) == 0 {
		return domain.ChannelHistory{}, nil
	}
	channelIDs := make([]int64, 0, len(picks))
	msgIDs := make([]int32, 0, len(picks))
	groupedIDs := make([]int64, 0, len(picks))
	for _, p := range picks {
		channelIDs = append(channelIDs, p.ChannelID)
		msgIDs = append(msgIDs, int32(p.MsgID))
		groupedIDs = append(groupedIDs, p.GroupedID)
	}
	rows, err := s.db.Query(ctx, `
SELECT `+channelMessageColumns+`
FROM (
  SELECT DISTINCT ON (m.channel_id, m.id) m.*
  FROM unnest($1::bigint[], $2::integer[], $3::bigint[]) AS k(cid, mid, gid)
  JOIN channel_messages m ON m.channel_id = k.cid
   AND (m.id = k.mid OR (k.gid <> 0 AND m.grouped_id = k.gid AND m.id BETWEEN k.mid - 10 AND k.mid + 10))
  WHERE NOT m.deleted
) channel_messages
ORDER BY channel_id, id`, channelIDs, msgIDs, groupedIDs)
	if err != nil {
		return domain.ChannelHistory{}, fmt.Errorf("list feed posts by picks: %w", err)
	}
	defer rows.Close()
	out := domain.ChannelHistory{}
	channelRefs := make(map[int64]struct{})
	for rows.Next() {
		msg, err := scanChannelMessage(rows)
		if err != nil {
			return domain.ChannelHistory{}, err
		}
		out.Messages = append(out.Messages, msg)
		channelRefs[msg.ChannelID] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return domain.ChannelHistory{}, err
	}
	out.Count = len(out.Messages)
	if len(channelRefs) == 0 {
		return out, nil
	}
	channels, err := listChannelsByIDs(ctx, s.db, mapKeysInt64(channelRefs))
	if err != nil {
		return domain.ChannelHistory{}, err
	}
	out.Channels = channels
	if s.channels != nil {
		if err := s.channels.populateChannelMessagesReactions(ctx, s.db, viewerUserID, out.Channels, out.Messages); err != nil {
			return domain.ChannelHistory{}, err
		}
	}
	return out, nil
}

func (s *FeedStore) GetFeedInterests(ctx context.Context, userID int64) ([]int, bool, error) {
	var ids []int32
	err := s.db.QueryRow(ctx, `SELECT category_ids FROM feed_interests WHERE user_id = $1`, userID).Scan(&ids)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("get feed interests: %w", err)
	}
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		out = append(out, int(id))
	}
	return out, true, nil
}

func (s *FeedStore) SetFeedInterests(ctx context.Context, userID int64, categoryIDs []int, date int) error {
	ids := make([]int32, 0, len(categoryIDs))
	for _, id := range categoryIDs {
		ids = append(ids, int32(id))
	}
	_, err := s.db.Exec(ctx, `
INSERT INTO feed_interests (user_id, category_ids, updated_at)
VALUES ($1, $2::integer[], $3)
ON CONFLICT (user_id) DO UPDATE SET category_ids = EXCLUDED.category_ids, updated_at = EXCLUDED.updated_at`,
		userID, ids, date)
	if err != nil {
		return fmt.Errorf("set feed interests: %w", err)
	}
	return nil
}

func (s *FeedStore) SetFeedPostFeedback(ctx context.Context, userID int64, key domain.FeedPostKey, kind domain.FeedFeedbackKind, date int) (domain.FeedFeedbackKind, error) {
	var prev int16
	err := s.db.QueryRow(ctx, `
WITH old AS (
  SELECT kind FROM feed_post_feedback WHERE user_id = $1 AND channel_id = $2 AND msg_id = $3
), up AS (
  INSERT INTO feed_post_feedback (user_id, channel_id, msg_id, kind, created_at)
  VALUES ($1, $2, $3, $4, $5)
  ON CONFLICT (user_id, channel_id, msg_id) DO UPDATE SET kind = EXCLUDED.kind, created_at = EXCLUDED.created_at
)
SELECT COALESCE((SELECT kind FROM old), 0)`, userID, key.ChannelID, key.MsgID, int16(kind), date).Scan(&prev)
	if err != nil {
		return 0, fmt.Errorf("set feed post feedback: %w", err)
	}
	return domain.FeedFeedbackKind(prev), nil
}

func (s *FeedStore) ListFeedChannelAffinity(ctx context.Context, userID int64) (map[int64]domain.FeedChannelAffinity, error) {
	rows, err := s.db.Query(ctx, `SELECT channel_id, score, updated_at FROM feed_channel_affinity WHERE user_id = $1`, userID)
	if err != nil {
		return nil, fmt.Errorf("list feed channel affinity: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]domain.FeedChannelAffinity)
	for rows.Next() {
		var channelID int64
		var a domain.FeedChannelAffinity
		if err := rows.Scan(&channelID, &a.Score, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out[channelID] = a
	}
	return out, rows.Err()
}

func (s *FeedStore) AddFeedChannelAffinity(ctx context.Context, userID int64, deltas map[int64]float64, now int) error {
	if len(deltas) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(deltas))
	values := make([]float64, 0, len(deltas))
	for id, delta := range deltas {
		ids = append(ids, id)
		values = append(values, delta)
	}
	_, err := s.db.Exec(ctx, `
INSERT INTO feed_channel_affinity AS a (user_id, channel_id, score, updated_at)
SELECT $1, d.cid, d.delta, $4
FROM unnest($2::bigint[], $3::double precision[]) AS d(cid, delta)
ON CONFLICT (user_id, channel_id) DO UPDATE SET
    score = a.score * power(0.5, GREATEST($4 - a.updated_at, 0)::double precision / $5) + EXCLUDED.score,
    updated_at = GREATEST(a.updated_at, $4)`,
		userID, ids, values, now, float64(domain.FeedAffinityHalfLifeSeconds))
	if err != nil {
		return fmt.Errorf("add feed channel affinity: %w", err)
	}
	return nil
}

func (s *FeedStore) ListForYouServed(ctx context.Context, userID, authKeyID int64, since int) ([]domain.ForYouServed, error) {
	rows, err := s.db.Query(ctx, `
SELECT channel_id, msg_id, session_id, served_at FROM feed_foryou_served
WHERE user_id = $1 AND auth_key_id = $2 AND served_at >= $3
ORDER BY served_at DESC, session_id DESC`, userID, authKeyID, since)
	if err != nil {
		return nil, fmt.Errorf("list for you served: %w", err)
	}
	defer rows.Close()
	var out []domain.ForYouServed
	for rows.Next() {
		var item domain.ForYouServed
		if err := rows.Scan(&item.Key.ChannelID, &item.Key.MsgID, &item.SessionID, &item.ServedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *FeedStore) RecordForYouServed(ctx context.Context, userID, authKeyID, sessionID int64, keys []domain.FeedPostKey, now int) error {
	// Pruned per account, not per device: the rows of a logged-out device go
	// away with the next batch any other device of the account asks for.
	if _, err := s.db.Exec(ctx, `DELETE FROM feed_foryou_served WHERE user_id = $1 AND served_at < $2`,
		userID, now-domain.ForYouServedRetentionSeconds); err != nil {
		return fmt.Errorf("prune for you served: %w", err)
	}
	if len(keys) == 0 {
		return nil
	}
	channelIDs := make([]int64, 0, len(keys))
	msgIDs := make([]int32, 0, len(keys))
	for _, k := range keys {
		channelIDs = append(channelIDs, k.ChannelID)
		msgIDs = append(msgIDs, int32(k.MsgID))
	}
	_, err := s.db.Exec(ctx, `
INSERT INTO feed_foryou_served (user_id, auth_key_id, channel_id, msg_id, session_id, served_at)
SELECT $1, $2, k.cid, k.mid, $5, $6
FROM unnest($3::bigint[], $4::integer[]) AS k(cid, mid)
ON CONFLICT (user_id, auth_key_id, channel_id, msg_id) DO UPDATE SET
    session_id = EXCLUDED.session_id, served_at = EXCLUDED.served_at`,
		userID, authKeyID, channelIDs, msgIDs, sessionID, now)
	if err != nil {
		return fmt.Errorf("record for you served: %w", err)
	}
	return nil
}

// SetChannelFeedExcluded takes a channel out of For You or puts it back; it
// reports whether anything changed.
func (s *FeedStore) SetChannelFeedExcluded(ctx context.Context, channelID int64, excluded bool) (bool, error) {
	var tag interface{ RowsAffected() int64 }
	var err error
	if excluded {
		tag, err = s.db.Exec(ctx, `INSERT INTO feed_excluded_channels (channel_id) VALUES ($1) ON CONFLICT DO NOTHING`, channelID)
	} else {
		tag, err = s.db.Exec(ctx, `DELETE FROM feed_excluded_channels WHERE channel_id = $1`, channelID)
	}
	if err != nil {
		return false, fmt.Errorf("set channel feed excluded: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// ChannelFeedExcluded reports whether an operator took the channel out of For You.
func (s *FeedStore) ChannelFeedExcluded(ctx context.Context, channelID int64) (bool, error) {
	var excluded bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM feed_excluded_channels WHERE channel_id = $1)`, channelID).Scan(&excluded); err != nil {
		return false, fmt.Errorf("channel feed excluded: %w", err)
	}
	return excluded, nil
}
