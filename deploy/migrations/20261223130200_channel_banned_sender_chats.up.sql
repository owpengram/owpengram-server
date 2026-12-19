-- wave3-small: channels banned from sending messages (send_as) in a
-- supergroup or channel: channels.editBanned with an InputPeerChannel
-- participant, Bot API banChatSenderChat.
CREATE TABLE IF NOT EXISTS channel_banned_sender_chats (
    channel_id bigint NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    sender_chat_id bigint NOT NULL,
    kicked_by bigint NOT NULL DEFAULT 0,
    date integer NOT NULL DEFAULT 0,
    PRIMARY KEY (channel_id, sender_chat_id)
);
