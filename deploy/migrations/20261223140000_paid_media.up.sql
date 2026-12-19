-- Bot API wave 3, phase 3: paid media.
--
-- paid_media_purchases: one row per bought paid media. The Stars themselves
--   move through stars_charges (reason 'paid_media'), whose charge_id is the
--   key here; a purchase counts while its charge is not refunded, so a refund
--   locks the media again. media keeps the bought media for the seller's
--   transaction list (Bot API getStarTransactions paid_media).
-- bot_api_updates: purchased_paid_media joins the self-contained event kinds.

CREATE TABLE public.paid_media_purchases (
    charge_id character varying(64) PRIMARY KEY,
    user_id bigint NOT NULL,
    media_id bigint NOT NULL,
    payee_type character varying(16) NOT NULL,
    payee_id bigint NOT NULL,
    amount bigint NOT NULL,
    peer_type character varying(16) NOT NULL,
    peer_id bigint NOT NULL,
    msg_id integer NOT NULL,
    media jsonb NOT NULL,
    date integer NOT NULL,
    CONSTRAINT paid_media_purchases_shape_check CHECK (
        charge_id <> '' AND user_id > 0 AND media_id <> 0 AND payee_id > 0 AND amount > 0 AND
        payee_type IN ('user', 'channel') AND peer_type IN ('user', 'channel') AND
        peer_id > 0 AND msg_id > 0 AND date > 0)
);
CREATE INDEX paid_media_purchases_user_media_idx ON public.paid_media_purchases(user_id, media_id);

ALTER TABLE public.bot_api_updates
    DROP CONSTRAINT bot_api_updates_kind_check,
    DROP CONSTRAINT bot_api_updates_callback_shape_check;

ALTER TABLE public.bot_api_updates
    ADD CONSTRAINT bot_api_updates_kind_check CHECK (
        update_kind IN ('message', 'edited_message', 'channel_post', 'edited_channel_post',
                        'callback_query', 'pre_checkout_query',
                        'my_chat_member', 'chat_member', 'chat_join_request', 'poll', 'poll_answer',
                        'message_reaction', 'message_reaction_count', 'shipping_query',
                        'inline_query', 'chosen_inline_result', 'purchased_paid_media')
    ),
    ADD CONSTRAINT bot_api_updates_callback_shape_check CHECK (
        (update_kind = 'callback_query'
            AND callback_query_id <> 0
            AND callback_user_id > 0
            AND callback_chat_instance <> 0
            AND COALESCE(octet_length(callback_data), 0) <= 64
            AND source_pts = 0
            AND event_payload IS NULL
            AND (
                (peer_type IN ('user', 'channel') AND peer_id > 0 AND message_id > 0
                    AND callback_inline_dc_id = 0 AND callback_inline_owner_id = 0
                    AND callback_inline_message_id = 0 AND callback_inline_access_hash = 0)
                OR
                (peer_type = '' AND peer_id = 0 AND message_id = 0
                    AND callback_inline_dc_id > 0 AND callback_inline_owner_id > 0
                    AND callback_inline_message_id > 0 AND callback_inline_access_hash <> 0)
            ))
        OR
        (update_kind = 'pre_checkout_query'
            AND pre_checkout_payload IS NOT NULL
            AND event_payload IS NULL
            AND callback_query_id = 0 AND callback_user_id = 0
            AND callback_chat_instance = 0 AND callback_data IS NULL
            AND callback_inline_dc_id = 0 AND callback_inline_owner_id = 0
            AND callback_inline_message_id = 0 AND callback_inline_access_hash = 0
            AND source_pts = 0
            AND peer_type = '' AND peer_id = 0 AND message_id = 0)
        OR
        (update_kind IN ('message', 'edited_message')
            AND peer_type IN ('user', 'channel') AND peer_id > 0 AND message_id > 0
            AND event_payload IS NULL
            AND callback_query_id = 0 AND callback_user_id = 0
            AND callback_chat_instance = 0 AND callback_data IS NULL
            AND callback_inline_dc_id = 0 AND callback_inline_owner_id = 0
            AND callback_inline_message_id = 0 AND callback_inline_access_hash = 0)
        OR
        (update_kind IN ('channel_post', 'edited_channel_post')
            AND peer_type = 'channel' AND peer_id > 0 AND message_id > 0
            AND ephemeral_payload IS NULL
            AND event_payload IS NULL
            AND callback_query_id = 0 AND callback_user_id = 0
            AND callback_chat_instance = 0 AND callback_data IS NULL
            AND callback_inline_dc_id = 0 AND callback_inline_owner_id = 0
            AND callback_inline_message_id = 0 AND callback_inline_access_hash = 0)
        OR
        (update_kind IN ('my_chat_member', 'chat_member', 'chat_join_request', 'poll', 'poll_answer',
                         'message_reaction', 'message_reaction_count', 'shipping_query',
                         'inline_query', 'chosen_inline_result', 'purchased_paid_media')
            AND event_payload IS NOT NULL
            AND jsonb_typeof(event_payload) = 'object'
            AND COALESCE(event_payload ->> 'key', '') <> ''
            AND pre_checkout_payload IS NULL
            AND ephemeral_payload IS NULL
            AND callback_query_id = 0 AND callback_user_id = 0
            AND callback_chat_instance = 0 AND callback_data IS NULL
            AND callback_inline_dc_id = 0 AND callback_inline_owner_id = 0
            AND callback_inline_message_id = 0 AND callback_inline_access_hash = 0
            AND source_pts = 0
            AND peer_type = '' AND peer_id = 0 AND message_id = 0)
    );
