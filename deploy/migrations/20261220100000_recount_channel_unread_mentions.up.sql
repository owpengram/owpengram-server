-- channel_dialogs.unread_mentions_count drifted above the real number of unread
-- mentions when two mention reads of the same user ran concurrently (fixed in
-- lockChannelDialogsForMentionCountTx). Recount every dialog once from
-- channel_unread_mentions, so the stuck @ badges go away.
UPDATE public.channel_dialogs d
SET unread_mentions_count = s.real_count,
    updated_at = now()
FROM (
    SELECT d2.user_id, d2.channel_id, COALESCE(c.cnt, 0) AS real_count
    FROM public.channel_dialogs d2
    LEFT JOIN (
        SELECT user_id, channel_id, COUNT(*)::int AS cnt
        FROM public.channel_unread_mentions
        WHERE unread
        GROUP BY user_id, channel_id
    ) c ON c.user_id = d2.user_id AND c.channel_id = d2.channel_id
) s
WHERE d.user_id = s.user_id
  AND d.channel_id = s.channel_id
  AND d.unread_mentions_count <> s.real_count;
