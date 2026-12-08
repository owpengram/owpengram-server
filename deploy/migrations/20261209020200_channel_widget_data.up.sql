-- messages.editMessageWidgetData on a channel message patches the widget data in
-- place and appends a durable 'channel_widget_data' channel event (same shape as
-- 'channel_web_page'). Adds it to the 0016 allow-list.
ALTER TABLE public.channel_update_events DROP CONSTRAINT IF EXISTS channel_update_events_type_check;
ALTER TABLE public.channel_update_events ADD CONSTRAINT channel_update_events_type_check CHECK (
    (event_type)::text = ANY (ARRAY[
        'new_channel_message', 'edit_channel_message', 'channel_web_page',
        'channel_widget_data', 'delete_channel_messages',
        'channel_participant', 'pinned_channel_messages', 'noop'
    ]::text[])
);
