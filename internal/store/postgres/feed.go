package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store/postgres/sqlcgen"
)

// FeedStore implements store.FeedStore with PostgreSQL. Post queries reuse the
// channel store's message scanning and reaction hydration.
type FeedStore struct {
	db       sqlcgen.DBTX
	channels *ChannelStore
}

// NewFeedStore creates a FeedStore. channels must be the channel store backed
// by the same database.
func NewFeedStore(db sqlcgen.DBTX, channels *ChannelStore) *FeedStore {
	return &FeedStore{db: db, channels: channels}
}

func (s *FeedStore) AddNewsSubscription(ctx context.Context, userID, channelID int64, date int) (bool, error) {
	tag, err := s.db.Exec(ctx, `
INSERT INTO channel_news_subscriptions (user_id, channel_id, subscribed_at)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, channel_id) DO NOTHING`, userID, channelID, date)
	if err != nil {
		return false, fmt.Errorf("add news subscription: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *FeedStore) RemoveNewsSubscription(ctx context.Context, userID, channelID int64) (bool, error) {
	tag, err := s.db.Exec(ctx, `DELETE FROM channel_news_subscriptions WHERE user_id = $1 AND channel_id = $2`, userID, channelID)
	if err != nil {
		return false, fmt.Errorf("remove news subscription: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *FeedStore) GetNewsSubscription(ctx context.Context, userID, channelID int64) (domain.FeedNewsSubscription, bool, error) {
	out := domain.FeedNewsSubscription{ChannelID: channelID}
	err := s.db.QueryRow(ctx, `SELECT subscribed_at FROM channel_news_subscriptions WHERE user_id = $1 AND channel_id = $2`, userID, channelID).Scan(&out.SubscribedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.FeedNewsSubscription{}, false, nil
	}
	if err != nil {
		return domain.FeedNewsSubscription{}, false, fmt.Errorf("get news subscription: %w", err)
	}
	return out, true, nil
}

func (s *FeedStore) ListNewsSubscriptions(ctx context.Context, userID int64) ([]domain.FeedNewsSubscription, error) {
	rows, err := s.db.Query(ctx, `
SELECT channel_id, subscribed_at
FROM channel_news_subscriptions
WHERE user_id = $1
ORDER BY channel_id
LIMIT $2`, userID, domain.MaxFeedSourceChannels)
	if err != nil {
		return nil, fmt.Errorf("list news subscriptions: %w", err)
	}
	defer rows.Close()
	var out []domain.FeedNewsSubscription
	for rows.Next() {
		var item domain.FeedNewsSubscription
		if err := rows.Scan(&item.ChannelID, &item.SubscribedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *FeedStore) NewsSubscribedChannels(ctx context.Context, userID int64, channelIDs []int64) (map[int64]bool, error) {
	if userID == 0 || len(channelIDs) == 0 {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
SELECT channel_id FROM channel_news_subscriptions
WHERE user_id = $1 AND channel_id = ANY($2::bigint[])`, userID, channelIDs)
	if err != nil {
		return nil, fmt.Errorf("news subscribed channels: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (s *FeedStore) GetFeedSettings(ctx context.Context, userID int64) (domain.FeedSettings, error) {
	var out domain.FeedSettings
	var filterIDs []int32
	err := s.db.QueryRow(ctx, `
SELECT exclude_archive, open_added, expanded_view, filter_ids, translate_to_lang, do_not_translate_langs
FROM feed_settings WHERE user_id = $1`, userID).Scan(
		&out.ExcludeArchive, &out.OpenAdded, &out.ExpandedView, &filterIDs, &out.TranslateToLang, &out.DoNotTranslateLangs)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.FeedSettings{}, nil
	}
	if err != nil {
		return domain.FeedSettings{}, fmt.Errorf("get feed settings: %w", err)
	}
	for _, id := range filterIDs {
		out.FilterIDs = append(out.FilterIDs, int(id))
	}
	return out, nil
}

func (s *FeedStore) SaveFeedSettings(ctx context.Context, userID int64, settings domain.FeedSettings) error {
	filterIDs := make([]int32, 0, len(settings.FilterIDs))
	for _, id := range settings.FilterIDs {
		filterIDs = append(filterIDs, int32(id))
	}
	langs := settings.DoNotTranslateLangs
	if langs == nil {
		langs = []string{}
	}
	_, err := s.db.Exec(ctx, `
INSERT INTO feed_settings (user_id, exclude_archive, open_added, expanded_view, filter_ids, translate_to_lang, do_not_translate_langs, updated_at)
VALUES ($1, $2, $3, $4, $5::integer[], $6, $7::text[], now())
ON CONFLICT (user_id) DO UPDATE SET
    exclude_archive = EXCLUDED.exclude_archive,
    open_added = EXCLUDED.open_added,
    expanded_view = EXCLUDED.expanded_view,
    filter_ids = EXCLUDED.filter_ids,
    translate_to_lang = EXCLUDED.translate_to_lang,
    do_not_translate_langs = EXCLUDED.do_not_translate_langs,
    updated_at = now()`,
		userID, settings.ExcludeArchive, settings.OpenAdded, settings.ExpandedView, filterIDs, settings.TranslateToLang, langs)
	if err != nil {
		return fmt.Errorf("save feed settings: %w", err)
	}
	return nil
}

func (s *FeedStore) GetFeedReadPosition(ctx context.Context, userID int64, filterID int) (domain.FeedPosition, bool, error) {
	var out domain.FeedPosition
	err := s.db.QueryRow(ctx, `
SELECT position_date, channel_id, msg_id FROM feed_read_state
WHERE user_id = $1 AND filter_id = $2`, userID, filterID).Scan(&out.Date, &out.ChannelID, &out.MsgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.FeedPosition{}, false, nil
	}
	if err != nil {
		return domain.FeedPosition{}, false, fmt.Errorf("get feed read position: %w", err)
	}
	return out, true, nil
}

// AdvanceFeedReadPosition stores pos when it is newer than the stored mark.
// "Newer" is the feed order: later date, then smaller channel id, then larger
// message id.
func (s *FeedStore) AdvanceFeedReadPosition(ctx context.Context, userID int64, filterID int, pos domain.FeedPosition) (domain.FeedPosition, error) {
	var out domain.FeedPosition
	err := s.db.QueryRow(ctx, `
INSERT INTO feed_read_state AS f (user_id, filter_id, position_date, channel_id, msg_id, updated_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (user_id, filter_id) DO UPDATE SET
    position_date = EXCLUDED.position_date,
    channel_id = EXCLUDED.channel_id,
    msg_id = EXCLUDED.msg_id,
    updated_at = now()
WHERE EXCLUDED.position_date > f.position_date
   OR (EXCLUDED.position_date = f.position_date AND EXCLUDED.channel_id < f.channel_id)
   OR (EXCLUDED.position_date = f.position_date AND EXCLUDED.channel_id = f.channel_id AND EXCLUDED.msg_id > f.msg_id)
RETURNING position_date, channel_id, msg_id`,
		userID, filterID, pos.Date, pos.ChannelID, pos.MsgID).Scan(&out.Date, &out.ChannelID, &out.MsgID)
	if errors.Is(err, pgx.ErrNoRows) {
		// The stored mark is already newer: nothing was written.
		cur, _, err := s.GetFeedReadPosition(ctx, userID, filterID)
		return cur, err
	}
	if err != nil {
		return domain.FeedPosition{}, fmt.Errorf("advance feed read position: %w", err)
	}
	return out, nil
}

func (s *FeedStore) SetChannelHidden(ctx context.Context, userID, channelID int64, hidden bool, date int) error {
	var err error
	if hidden {
		_, err = s.db.Exec(ctx, `
INSERT INTO feed_hidden_channels (user_id, channel_id, hidden_at)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, channel_id) DO UPDATE SET hidden_at = EXCLUDED.hidden_at`, userID, channelID, date)
	} else {
		_, err = s.db.Exec(ctx, `DELETE FROM feed_hidden_channels WHERE user_id = $1 AND channel_id = $2`, userID, channelID)
	}
	if err != nil {
		return fmt.Errorf("set feed channel hidden: %w", err)
	}
	return nil
}

func (s *FeedStore) ListHiddenChannels(ctx context.Context, userID int64, offset, limit int) ([]domain.FeedHiddenChannel, int, error) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > domain.MaxFeedHiddenChannelsLimit {
		limit = domain.MaxFeedHiddenChannelsLimit
	}
	var total int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM feed_hidden_channels WHERE user_id = $1`, userID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count feed hidden channels: %w", err)
	}
	rows, err := s.db.Query(ctx, `
SELECT channel_id, hidden_at FROM feed_hidden_channels
WHERE user_id = $1
ORDER BY hidden_at DESC, channel_id DESC
OFFSET $2 LIMIT $3`, userID, offset, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list feed hidden channels: %w", err)
	}
	defer rows.Close()
	var out []domain.FeedHiddenChannel
	for rows.Next() {
		var item domain.FeedHiddenChannel
		if err := rows.Scan(&item.ChannelID, &item.HiddenAt); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func (s *FeedStore) ListMemberBroadcastChannels(ctx context.Context, userID int64) ([]domain.FeedMemberChannel, error) {
	rows, err := s.db.Query(ctx, `
SELECT cm.channel_id, COALESCE(d.folder_id, 0), cm.read_inbox_max_id, cm.role = 'creator'
FROM channel_members cm
JOIN channels c ON c.id = cm.channel_id
LEFT JOIN channel_dialogs d ON d.channel_id = cm.channel_id AND d.user_id = cm.user_id
WHERE cm.user_id = $1
  AND cm.status = 'active'
  AND NOT COALESCE((cm.banned_rights->>'ViewMessages')::boolean, false)
  AND c.broadcast AND NOT c.megagroup AND NOT c.deleted
ORDER BY cm.channel_id
LIMIT $2`, userID, domain.MaxFeedSourceChannels)
	if err != nil {
		return nil, fmt.Errorf("list member broadcast channels: %w", err)
	}
	defer rows.Close()
	var out []domain.FeedMemberChannel
	for rows.Next() {
		var item domain.FeedMemberChannel
		if err := rows.Scan(&item.ChannelID, &item.FolderID, &item.ReadInboxMaxID, &item.Creator); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListFeedMessages reads every source channel through its (channel_id, id
// DESC) history index (one bounded LATERAL scan per channel) and merges the
// candidates in feed order. Service messages are not feed posts.
func (s *FeedStore) ListFeedMessages(ctx context.Context, viewerUserID int64, req domain.FeedMessagesRequest) (domain.ChannelHistory, error) {
	if viewerUserID == 0 || len(req.ChannelIDs) == 0 {
		return domain.ChannelHistory{}, nil
	}
	limit := req.Limit
	if limit <= 0 || limit > domain.MaxFeedLimit {
		limit = domain.MaxFeedLimit
	}
	channelIDs := req.ChannelIDs
	if len(channelIDs) > domain.MaxFeedSourceChannels {
		channelIDs = channelIDs[:domain.MaxFeedSourceChannels]
	}
	args := []any{viewerUserID, channelIDs, limit}
	where := `m.channel_id = src.cid
  AND NOT m.deleted
  AND (m.action = '{}'::jsonb OR m.action = 'null'::jsonb)
  AND NOT EXISTS (
    SELECT 1 FROM channel_members cm
    WHERE cm.channel_id = m.channel_id AND cm.user_id = $1
      AND (cm.status = 'kicked'
        OR COALESCE((cm.banned_rights->>'ViewMessages')::boolean, false)
        OR (cm.status = 'active' AND cm.available_min_id > 0 AND m.id <= cm.available_min_id))
  )`
	if !req.Offset.IsZero() {
		args = append(args, req.Offset.Date, req.Offset.ChannelID, req.Offset.MsgID)
		n := len(args)
		where += fmt.Sprintf(`
  AND (m.message_date < $%[1]d OR (m.message_date = $%[1]d AND (m.channel_id > $%[2]d OR (m.channel_id = $%[2]d AND m.id < $%[3]d))))`, n-2, n-1, n)
	}
	if !req.MaxPosition.IsZero() {
		args = append(args, req.MaxPosition.Date, req.MaxPosition.ChannelID, req.MaxPosition.MsgID)
		n := len(args)
		where += fmt.Sprintf(`
  AND (m.message_date < $%[1]d OR (m.message_date = $%[1]d AND (m.channel_id > $%[2]d OR (m.channel_id = $%[2]d AND m.id <= $%[3]d))))`, n-2, n-1, n)
	}
	if !req.MinPosition.IsZero() {
		args = append(args, req.MinPosition.Date, req.MinPosition.ChannelID, req.MinPosition.MsgID)
		n := len(args)
		where += fmt.Sprintf(`
  AND (m.message_date > $%[1]d OR (m.message_date = $%[1]d AND (m.channel_id < $%[2]d OR (m.channel_id = $%[2]d AND m.id > $%[3]d))))`, n-2, n-1, n)
	}
	rows, err := s.db.Query(ctx, `
SELECT `+channelMessageColumns+`
FROM (
  SELECT m.*
  FROM unnest($2::bigint[]) AS src(cid)
  JOIN channels c ON c.id = src.cid AND NOT c.deleted AND c.broadcast AND NOT c.megagroup
    -- A news-only subscriber reads through the public preview: once the
    -- channel turns private only members keep seeing its posts.
    AND (COALESCE(c.username, '') <> '' OR EXISTS (
      SELECT 1 FROM channel_members am
      WHERE am.channel_id = c.id AND am.user_id = $1 AND am.status = 'active'))
  CROSS JOIN LATERAL (
    SELECT m.*
    FROM channel_messages m
    WHERE `+where+`
    ORDER BY m.id DESC
    LIMIT $3
  ) m
) channel_messages
ORDER BY message_date DESC, channel_id ASC, id DESC
LIMIT $3`, args...)
	if err != nil {
		return domain.ChannelHistory{}, fmt.Errorf("list feed messages: %w", err)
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

func (s *FeedStore) FeedChannelReadMaxIDs(ctx context.Context, channelIDs []int64, pos domain.FeedPosition) (map[int64]int, error) {
	if len(channelIDs) == 0 || pos.IsZero() {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
SELECT src.cid, m.id
FROM unnest($1::bigint[]) AS src(cid)
CROSS JOIN LATERAL (
  SELECT id FROM channel_messages
  WHERE channel_id = src.cid
    AND NOT deleted
    AND (message_date < $2 OR (message_date = $2 AND (channel_id > $3 OR (channel_id = $3 AND id <= $4))))
  ORDER BY id DESC
  LIMIT 1
) m`, channelIDs, pos.Date, pos.ChannelID, pos.MsgID)
	if err != nil {
		return nil, fmt.Errorf("feed channel read max ids: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]int)
	for rows.Next() {
		var channelID int64
		var id int
		if err := rows.Scan(&channelID, &id); err != nil {
			return nil, err
		}
		out[channelID] = id
	}
	return out, rows.Err()
}
