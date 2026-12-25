package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// liveDiscussionCopyTx loads the automatic copy of a broadcast post in its
// linked discussion group. ok=false (no error) when the post has no copy or
// the copy/group is gone; such posts are simply not mirrored. Lock order is
// post channel -> discussion channel, the same as the delete cascade.
func (s *ChannelStore) liveDiscussionCopyTx(ctx context.Context, tx pgx.Tx, channel domain.Channel, post domain.ChannelMessage) (domain.Channel, domain.ChannelMessage, bool, error) {
	if !channel.Broadcast || channel.Megagroup || post.Discussion == nil || post.Discussion.ChannelID == 0 || post.Discussion.MessageID <= 0 {
		return domain.Channel{}, domain.ChannelMessage{}, false, nil
	}
	group, err := getChannelByID(ctx, tx, post.Discussion.ChannelID)
	if err != nil {
		if errors.Is(err, domain.ErrChannelInvalid) {
			return domain.Channel{}, domain.ChannelMessage{}, false, nil
		}
		return domain.Channel{}, domain.ChannelMessage{}, false, err
	}
	if group.Deleted || !group.Megagroup {
		return domain.Channel{}, domain.ChannelMessage{}, false, nil
	}
	copyMsg, err := s.getChannelMessage(ctx, tx, group.ID, post.Discussion.MessageID)
	if err != nil {
		if errors.Is(err, domain.ErrMessageIDInvalid) {
			return domain.Channel{}, domain.ChannelMessage{}, false, nil
		}
		return domain.Channel{}, domain.ChannelMessage{}, false, err
	}
	if !domain.IsLiveDiscussionCopyOf(copyMsg, post) {
		return domain.Channel{}, domain.ChannelMessage{}, false, nil
	}
	return group, copyMsg, true, nil
}

// cascadeEditDiscussionCopyTx mirrors an edit of a broadcast post onto the
// post's automatic copy in the linked discussion group, as Telegram does: the
// copy takes the post's new text, entities and edit date, plus the media,
// reply markup and rich message when the edit replaced them. The copy gets
// its own channel pts and durable edit event in the discussion group, so
// members converge online (fan-out) and offline (getChannelDifference).
// post is the post as it is after the edit. Returns nil when there is no
// live copy. Recipients are filled by the caller after commit.
func (s *ChannelStore) cascadeEditDiscussionCopyTx(ctx context.Context, tx pgx.Tx, channel domain.Channel, post domain.ChannelMessage, req domain.EditChannelMessageRequest, entities, replyMarkupJSON, richMessageJSON []byte) (*domain.EditChannelMessageResult, error) {
	group, copyMsg, ok, err := s.liveDiscussionCopyTx(ctx, tx, channel, post)
	if err != nil || !ok {
		return nil, err
	}
	// Always valid JSON: Postgres casts the parameter even when the CASE
	// keeps the old media.
	mediaJSON := []byte("{}")
	if req.Media != nil {
		mediaJSON, err = encodeMessageMedia(post.Media)
		if err != nil {
			return nil, fmt.Errorf("encode discussion copy edit media: %w", err)
		}
	}
	pts, err := s.reserveChannelPts(ctx, tx, group.ID)
	if err != nil {
		return nil, fmt.Errorf("allocate discussion copy edit pts: %w", err)
	}
	if _, err := tx.Exec(ctx, `
UPDATE channel_messages
SET body = $3,
    entities = $4,
    edit_date = $5,
    pts = $6,
    media = CASE WHEN $7 THEN $8::jsonb ELSE media END,
    reply_markup = CASE WHEN $9 THEN $10::jsonb ELSE reply_markup END,
    rich_message = CASE WHEN $11 THEN $12::jsonb ELSE rich_message END,
    updated_at = now()
WHERE channel_id = $1 AND id = $2 AND NOT deleted`,
		group.ID, copyMsg.ID, post.Body, entities, post.EditDate, pts,
		req.Media != nil, string(mediaJSON),
		req.SetReplyMarkup, string(replyMarkupJSON),
		req.SetRichMessage, string(richMessageJSON)); err != nil {
		return nil, fmt.Errorf("update discussion copy edit: %w", err)
	}
	prevCopy := copyMsg
	copyMsg.Body = post.Body
	copyMsg.Entities = append([]domain.MessageEntity(nil), post.Entities...)
	if req.Media != nil {
		copyMsg.Media = post.Media
	}
	if req.SetReplyMarkup {
		copyMsg.ReplyMarkup = post.ReplyMarkup
	}
	if req.SetRichMessage {
		copyMsg.RichMessage = post.RichMessage
	}
	copyMsg.EditDate = post.EditDate
	copyMsg.Pts = pts
	if err := replaceChannelMediaIndexTx(ctx, tx, group.ID, copyMsg.ID, copyMsg.Date, copyMsg.Media, copyMsg.Entities); err != nil {
		return nil, err
	}
	event := domain.ChannelUpdateEvent{
		ChannelID:    group.ID,
		Type:         domain.ChannelUpdateEditMessage,
		Pts:          pts,
		PtsCount:     1,
		Date:         post.EditDate,
		Message:      copyMsg,
		SenderUserID: req.UserID,
	}
	if err := insertChannelEventTx(ctx, tx, event); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE channels SET pts = $2, updated_at = now() WHERE id = $1`, group.ID, pts); err != nil {
		return nil, fmt.Errorf("update discussion copy edit pts: %w", err)
	}
	group.Pts = pts
	// The copy carries the post's @mentions into the group (the send path
	// writes them there); keep them in step with the edited text.
	if prevCopy.Body != copyMsg.Body || !sameMessageEntities(prevCopy.Entities, copyMsg.Entities) {
		if err := s.reconcileChannelEditMentionsTx(ctx, tx, group, copyMsg, req.UserID, req.MentionUserIDs); err != nil {
			return nil, err
		}
	}
	return &domain.EditChannelMessageResult{Channel: group, Message: copyMsg, Event: event}, nil
}

// cascadeDiscussionWebPageTx resolves the pending link preview of the post's
// discussion copy together with the post's own. The copy is created with the
// same pending placeholder, and the resolver only ever targets the post.
func (s *ChannelStore) cascadeDiscussionWebPageTx(ctx context.Context, tx pgx.Tx, channel domain.Channel, post domain.ChannelMessage, req domain.EditChannelMessageRequest, mediaJSON []byte) (*domain.EditChannelMessageResult, error) {
	group, copyMsg, ok, err := s.liveDiscussionCopyTx(ctx, tx, channel, post)
	if err != nil || !ok {
		return nil, err
	}
	if req.Media == nil || !domain.IsPendingWebPageMedia(copyMsg.Media, req.ExpectedWebPageID) {
		return nil, nil
	}
	pts, err := s.reserveChannelPts(ctx, tx, group.ID)
	if err != nil {
		return nil, fmt.Errorf("allocate discussion copy web page pts: %w", err)
	}
	if _, err := tx.Exec(ctx, `
UPDATE channel_messages SET media = $3, pts = $4, updated_at = now()
WHERE channel_id = $1 AND id = $2 AND NOT deleted`, group.ID, copyMsg.ID, mediaJSON, pts); err != nil {
		return nil, fmt.Errorf("update discussion copy web page media: %w", err)
	}
	if err := addMediaReferencesTx(ctx, tx, req.Media, domain.MediaRefKindChannelMessage, channelMessageRefKey(group.ID, copyMsg.ID)); err != nil {
		return nil, err
	}
	media := *req.Media
	copyMsg.Media = &media
	copyMsg.Pts = pts
	event := domain.ChannelUpdateEvent{
		ChannelID:    group.ID,
		Type:         domain.ChannelUpdateWebPage,
		Pts:          pts,
		PtsCount:     1,
		Date:         copyMsg.Date,
		Message:      copyMsg,
		SenderUserID: req.UserID,
	}
	if err := insertChannelEventTx(ctx, tx, event); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE channels SET pts = $2, updated_at = now() WHERE id = $1`, group.ID, pts); err != nil {
		return nil, fmt.Errorf("update discussion copy web page pts: %w", err)
	}
	group.Pts = pts
	return &domain.EditChannelMessageResult{Channel: group, Message: copyMsg, Event: event}, nil
}
