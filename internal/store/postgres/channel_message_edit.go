package postgres

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

func (s *ChannelStore) EditChannelMessage(ctx context.Context, req domain.EditChannelMessageRequest) (domain.EditChannelMessageResult, error) {
	retentionPurge := req.RetentionPurge && req.RetentionPurgeAction != nil
	// RetentionPurge is a server-internal edit with no acting user (the
	// storage retention sweep, not an RPC caller) -- UserID==0 is normally
	// invalid, and req.UserID would otherwise also need to name an existing
	// channel member for getChannelForMember below.
	if (req.UserID == 0 && !retentionPurge) || req.ChannelID == 0 || req.ID <= 0 {
		return domain.EditChannelMessageResult{}, domain.ErrChannelInvalid
	}
	beginner, ok := s.db.(txBeginner)
	if !ok {
		return domain.EditChannelMessageResult{}, fmt.Errorf("edit channel message: db does not support transactions")
	}
	if req.EditDate == 0 {
		req.EditDate = nowUnix()
	}
	entities, err := encodeMessageEntities(req.Entities)
	if err != nil {
		return domain.EditChannelMessageResult{}, err
	}
	replyMarkupJSON, err := encodeReplyMarkup(req.ReplyMarkup)
	if err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("encode channel edit reply markup: %w", err)
	}
	richMessageJSON, err := encodeRichMessage(req.RichMessage)
	if err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("encode channel edit rich message: %w", err)
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("begin edit channel message: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()
	var (
		channel domain.Channel
		member  domain.ChannelMember
	)
	if retentionPurge {
		// No membership requirement: this is a server-internal edit, not an
		// action taken by any particular channel member.
		channel, err = s.channelByID(ctx, tx, req.ChannelID)
	} else {
		channel, member, err = s.getChannelForMember(ctx, tx, req.UserID, req.ChannelID)
	}
	if err != nil {
		return domain.EditChannelMessageResult{}, err
	}
	msg, err := s.getChannelMessage(ctx, tx, req.ChannelID, req.ID)
	if err != nil {
		return domain.EditChannelMessageResult{}, err
	}
	if retentionPurge {
		if msg.Deleted {
			return domain.EditChannelMessageResult{}, domain.ErrMessageIDInvalid
		}
		if msg.Action != nil {
			// 幂等守卫：已经是服务消息(含已被本路径转换过的 retention 通知)
			// 不再重复编辑 -- 见 EditMessageRequest.RetentionPurge 同款守卫。
			return domain.EditChannelMessageResult{}, domain.ErrMessageNotModified
		}
		return s.applyRetentionPurgeChannelMessage(ctx, tx, channel, msg, req)
	}
	if msg.Deleted || msg.Action != nil {
		return domain.EditChannelMessageResult{}, domain.ErrMessageIDInvalid
	}
	finalMedia := msg.Media
	if req.Media != nil {
		finalMedia = req.Media
	}
	finalRich := msg.RichMessage
	if req.SetRichMessage {
		finalRich = req.RichMessage
	}
	if strings.TrimSpace(req.Message) == "" && finalMedia.IsZero() && finalRich.IsZero() {
		return domain.EditChannelMessageResult{}, domain.ErrChannelInvalid
	}
	if req.WebPageResolve {
		// 频道链接预览就地替换：只换 media（不碰 body/entities/edit_date）+ reserve 频道 pts +
		// channel_web_page 事件。幂等守卫：仅当前 media 仍是匹配 id 的 pending 占位才换。
		if req.Media == nil || !domain.IsPendingWebPageMedia(msg.Media, req.ExpectedWebPageID) {
			return domain.EditChannelMessageResult{}, domain.ErrMessageNotModified
		}
		mediaJSON, err := encodeMessageMedia(req.Media)
		if err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("encode channel web page media: %w", err)
		}
		pts, err := s.reserveChannelPts(ctx, tx, req.ChannelID)
		if err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("allocate channel web page pts: %w", err)
		}
		if _, err := tx.Exec(ctx, `
UPDATE channel_messages SET media = $3, pts = $4, updated_at = now()
WHERE channel_id = $1 AND id = $2`, req.ChannelID, req.ID, mediaJSON, pts); err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("update channel web page media: %w", err)
		}
		// The resolved preview's photo/documents are references of the message.
		if err := addMediaReferencesTx(ctx, tx, req.Media, domain.MediaRefKindChannelMessage, channelMessageRefKey(req.ChannelID, req.ID)); err != nil {
			return domain.EditChannelMessageResult{}, err
		}
		media := *req.Media
		msg.Media = &media
		msg.Pts = pts
		event := domain.ChannelUpdateEvent{
			ChannelID:    req.ChannelID,
			Type:         domain.ChannelUpdateWebPage,
			Pts:          pts,
			PtsCount:     1,
			Date:         msg.Date,
			Message:      msg,
			SenderUserID: req.UserID,
		}
		if err := insertChannelEventTx(ctx, tx, event); err != nil {
			return domain.EditChannelMessageResult{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE channels SET pts = $2, updated_at = now() WHERE id = $1`, req.ChannelID, pts); err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("update channel web page pts: %w", err)
		}
		channel.Pts = pts
		discussionEdit, err := s.cascadeDiscussionWebPageTx(ctx, tx, channel, msg, req, mediaJSON)
		if err != nil {
			return domain.EditChannelMessageResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("commit channel web page resolve: %w", err)
		}
		committed = true
		recipients, _ := s.ListActiveChannelMemberIDs(ctx, req.UserID, req.ChannelID, 0)
		s.fillDiscussionEditRecipients(ctx, discussionEdit)
		return domain.EditChannelMessageResult{Channel: channel, Message: msg, Event: event, Recipients: recipients, DiscussionEdit: discussionEdit}, nil
	}
	if req.WidgetData != nil {
		// In-place channel widget data patch: only the media jsonb is rewritten
		// (body/entities/edit_date untouched, so the message is not marked edited);
		// reserves channel pts + appends a channel_widget_data event.
		viaBotEditRequested := req.ViaBotEditBotID != 0
		viaBotEdit := viaBotEditRequested && msg.ViaBotID == req.ViaBotEditBotID
		if viaBotEditRequested && !viaBotEdit {
			return domain.EditChannelMessageResult{}, domain.ErrMessageAuthorRequired
		}
		// Only the bot that sent the message (or the via bot) may rewrite its
		// widget data; admins and ordinary members must not.
		if msg.SenderUserID != req.UserID && !viaBotEdit {
			return domain.EditChannelMessageResult{}, domain.ErrMessageAuthorRequired
		}
		// Re-read the media under a row lock: concurrent patches must not both
		// start from stale media and lose a field (the pts reservation alone does
		// not serialize the read-modify-write).
		lockedMedia, err := s.lockChannelMessageMedia(ctx, tx, req.ChannelID, req.ID)
		if err != nil {
			return domain.EditChannelMessageResult{}, err
		}
		msg.Media = lockedMedia
		if !domain.ApplyWidgetDataPatch(msg.Media, req.WidgetData) {
			return domain.EditChannelMessageResult{}, domain.ErrMessageNotModified
		}
		mediaJSON, err := encodeMessageMedia(msg.Media)
		if err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("encode channel widget data media: %w", err)
		}
		pts, err := s.reserveChannelPts(ctx, tx, req.ChannelID)
		if err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("allocate channel widget data pts: %w", err)
		}
		if _, err := tx.Exec(ctx, `
UPDATE channel_messages SET media = $3, pts = $4, updated_at = now()
WHERE channel_id = $1 AND id = $2`, req.ChannelID, req.ID, mediaJSON, pts); err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("update channel widget data media: %w", err)
		}
		msg.Pts = pts
		// Store a compact event (only id + widget media, which is all
		// updateMessageWidgetData needs) and stamp it with the patch time so
		// retention cannot prune a fresh patch. The full message is returned.
		eventDate := nowUnix()
		event := domain.ChannelUpdateEvent{
			ChannelID: req.ChannelID,
			Type:      domain.ChannelUpdateWidgetData,
			Pts:       pts,
			PtsCount:  1,
			Date:      eventDate,
			Message: domain.ChannelMessage{
				ChannelID: req.ChannelID, ID: req.ID, Pts: pts, Date: eventDate,
				SenderUserID: req.UserID, Media: msg.Media,
			},
			SenderUserID: req.UserID,
		}
		if err := insertChannelEventTx(ctx, tx, event); err != nil {
			return domain.EditChannelMessageResult{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE channels SET pts = $2, updated_at = now() WHERE id = $1`, req.ChannelID, pts); err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("update channel widget data pts: %w", err)
		}
		channel.Pts = pts
		if err := tx.Commit(ctx); err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("commit channel widget data: %w", err)
		}
		committed = true
		recipients, _ := s.ListActiveChannelMemberIDs(ctx, req.UserID, req.ChannelID, 0)
		return domain.EditChannelMessageResult{Channel: channel, Message: msg, Event: event, Recipients: recipients}, nil
	}
	// participant todo 协作（append/toggle）等同于在频道产生新内容/服务消息，
	// 必须满足与正常发消息相同的权限：被 send_messages 禁言的成员、或无发帖权的
	// broadcast 订阅者不得借 OthersCanComplete/Append 绕过发言限制。
	participantTodoEdit := isChannelTodoParticipantEdit(req, msg) && canSendChannelMessage(channel, member)
	viaBotEditRequested := req.ViaBotEditBotID != 0
	viaBotEdit := viaBotEditRequested && msg.ViaBotID == req.ViaBotEditBotID
	if viaBotEditRequested && !viaBotEdit {
		return domain.EditChannelMessageResult{}, domain.ErrMessageAuthorRequired
	}
	canWriteEdit := viaBotEdit || msg.SenderUserID == req.UserID || canEditChannelMessage(member) || participantTodoEdit
	if !canWriteEdit {
		return domain.EditChannelMessageResult{}, domain.ErrMessageAuthorRequired
	}
	richChanged := req.SetRichMessage && !richMessagesEqual(msg.RichMessage, req.RichMessage)
	if req.Media == nil && !req.SetReplyMarkup && !richChanged && msg.Body == req.Message && sameMessageEntities(msg.Entities, req.Entities) {
		return domain.EditChannelMessageResult{}, domain.ErrMessageNotModified
	}
	ptsCount := 1
	if req.TodoServiceAction != nil {
		ptsCount = 2
	}
	finalPts, err := s.reserveChannelPtsN(ctx, tx, req.ChannelID, ptsCount)
	if err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("allocate channel edit pts: %w", err)
	}
	editPts := finalPts - ptsCount + 1
	prevMsg := msg
	if _, err := tx.Exec(ctx, `
UPDATE channel_messages
SET body = $4,
    entities = $5,
    edit_date = $6,
    pts = $7,
    reply_markup = CASE WHEN $9 THEN $10::jsonb ELSE reply_markup END,
    rich_message = CASE WHEN $11 THEN $12::jsonb ELSE rich_message END,
    updated_at = now()
WHERE channel_id = $1 AND id = $2 AND NOT deleted AND (sender_user_id = $3 OR $8)`,
		req.ChannelID, req.ID, req.UserID, req.Message, entities, req.EditDate, editPts, canWriteEdit, req.SetReplyMarkup, string(replyMarkupJSON), req.SetRichMessage, string(richMessageJSON)); err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("update channel edit: %w", err)
	}
	if req.Media != nil {
		mediaJSON, err := encodeMessageMedia(req.Media)
		if err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("encode channel edit media: %w", err)
		}
		if _, err := tx.Exec(ctx, `
UPDATE channel_messages SET media = $3, updated_at = now()
WHERE channel_id = $1 AND id = $2`, req.ChannelID, req.ID, mediaJSON); err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("update channel edit media: %w", err)
		}
		media := *req.Media
		msg.Media = &media
	}
	msg.Body = req.Message
	msg.Entities = append([]domain.MessageEntity(nil), req.Entities...)
	// 共享媒体索引(0118):编辑可换媒体、也可改文本里的链接实体 → 按编辑后的有效媒体+实体重建索引。
	if err := replaceChannelMediaIndexTx(ctx, tx, req.ChannelID, req.ID, msg.Date, msg.Media, msg.Entities); err != nil {
		return domain.EditChannelMessageResult{}, err
	}
	if req.SetReplyMarkup {
		msg.ReplyMarkup, err = decodeReplyMarkup(string(replyMarkupJSON))
		if err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("decode channel edit reply markup: %w", err)
		}
	}
	if req.SetRichMessage {
		msg.RichMessage, err = decodeRichMessage(string(richMessageJSON))
		if err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("decode channel edit rich message: %w", err)
		}
	}
	msg.EditDate = req.EditDate
	msg.Pts = editPts
	event := domain.ChannelUpdateEvent{
		ChannelID:    req.ChannelID,
		Type:         domain.ChannelUpdateEditMessage,
		Pts:          editPts,
		PtsCount:     1,
		Date:         req.EditDate,
		Message:      msg,
		SenderUserID: req.UserID,
	}
	if err := insertChannelEventTx(ctx, tx, event); err != nil {
		return domain.EditChannelMessageResult{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE channels SET pts = $2, updated_at = now() WHERE id = $1`, req.ChannelID, editPts); err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("update channel edit pts: %w", err)
	}
	channel.Pts = editPts
	if err := s.insertChannelAdminLogTx(ctx, tx, domain.ChannelAdminLogEvent{
		ChannelID:   req.ChannelID,
		UserID:      req.UserID,
		Date:        req.EditDate,
		Type:        domain.ChannelAdminLogEditMessage,
		PrevMessage: &prevMsg,
		NewMessage:  &msg,
		Query:       msg.Body,
	}); err != nil {
		return domain.EditChannelMessageResult{}, err
	}
	// 编辑后的 @ 集合与现有未读提及对账：新增者补提及（仍按"未读到该
	// 消息"的写入边界），被移除的实体提及删除；reply 隐式提及保留。
	// 仅在 body/entities 实际变化时执行：geolive 续报、todo append/toggle、poll
	// 关闭等 media-only 编辑保持正文与 @ 实体不变却不携带 MentionUserIDs（=nil），
	// 无条件对账会把 caption 里仍未读的 @ 提及当成"被移除"误删，导致未读提及计数
	// 无法由可见消息重算。
	if prevMsg.Body != req.Message || !sameMessageEntities(prevMsg.Entities, req.Entities) {
		if err := s.reconcileChannelEditMentionsTx(ctx, tx, channel, msg, req.UserID, req.MentionUserIDs); err != nil {
			return domain.EditChannelMessageResult{}, err
		}
	}
	var serviceMsg domain.ChannelMessage
	var serviceEvent domain.ChannelUpdateEvent
	if req.TodoServiceAction != nil {
		action := cloneChannelMessageAction(req.TodoServiceAction)
		if action == nil {
			return domain.EditChannelMessageResult{}, domain.ErrChannelInvalid
		}
		serviceMsgID, err := s.msgIDs.NextChannelMessageID(ctx, req.ChannelID)
		if err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("allocate channel todo service message id: %w", err)
		}
		servicePts := finalPts
		serviceMsg = domain.ChannelMessage{
			ChannelID:    req.ChannelID,
			ID:           serviceMsgID,
			SenderUserID: req.UserID,
			From:         domain.Peer{Type: domain.PeerTypeUser, ID: req.UserID},
			Date:         req.EditDate,
			Post:         channel.Broadcast,
			Silent:       msg.Silent,
			NoForwards:   msg.NoForwards || channel.NoForwards,
			ReplyTo:      channelTodoServiceReply(msg),
			Action:       action,
			Pts:          servicePts,
		}
		serviceEvent = domain.ChannelUpdateEvent{
			ChannelID:    req.ChannelID,
			Type:         domain.ChannelUpdateNewMessage,
			Pts:          servicePts,
			PtsCount:     1,
			Date:         req.EditDate,
			Message:      serviceMsg,
			SenderUserID: req.UserID,
		}
		if err := insertChannelMessageTx(ctx, tx, serviceMsg); err != nil {
			return domain.EditChannelMessageResult{}, err
		}
		if err := insertChannelEventTx(ctx, tx, serviceEvent); err != nil {
			return domain.EditChannelMessageResult{}, err
		}
		if err := updateForumTopicTopMessageTx(ctx, tx, req.ChannelID, serviceMsg); err != nil {
			return domain.EditChannelMessageResult{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE channels SET top_message_id = $2, pts = $3, updated_at = now() WHERE id = $1`, req.ChannelID, serviceMsgID, servicePts); err != nil {
			return domain.EditChannelMessageResult{}, fmt.Errorf("update channel todo service top: %w", err)
		}
		channel.TopMessageID = serviceMsgID
		channel.Pts = servicePts
		if err := upsertChannelDialogsForMessageTx(ctx, tx, channel, serviceMsg, req.UserID); err != nil {
			return domain.EditChannelMessageResult{}, err
		}
	}
	// A broadcast post's automatic copy in the linked discussion group is
	// edited together with the post (Telegram behaviour); before this the
	// copy kept the original text forever.
	discussionEdit, err := s.cascadeEditDiscussionCopyTx(ctx, tx, channel, msg, req, entities, replyMarkupJSON, richMessageJSON)
	if err != nil {
		return domain.EditChannelMessageResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("commit edit channel message: %w", err)
	}
	committed = true
	recipients, _ := s.ListActiveChannelMemberIDs(ctx, req.UserID, req.ChannelID, 0)
	s.fillDiscussionEditRecipients(ctx, discussionEdit)
	return domain.EditChannelMessageResult{Channel: channel, Message: msg, Event: event, ServiceMessage: serviceMsg, ServiceEvent: serviceEvent, Recipients: recipients, DiscussionEdit: discussionEdit}, nil
}

// fillDiscussionEditRecipients lists the discussion group's members for a
// mirrored copy edit (after commit, like the delete cascade).
func (s *ChannelStore) fillDiscussionEditRecipients(ctx context.Context, edit *domain.EditChannelMessageResult) {
	if edit == nil || edit.Channel.ID == 0 {
		return
	}
	// No viewer: the editor need not be a member of the discussion group.
	edit.Recipients, _ = s.listActiveChannelMemberIDs(ctx, s.db, edit.Channel.ID, 0)
}

// applyRetentionPurgeChannelMessage turns msg into a real service message
// (messageActionCustomAction via req.RetentionPurgeAction) in place. Unlike a
// normal channel edit -- which only ever replaces body/entities/media --
// channel service actions live in a structurally separate Action column
// (see tgChannelMessage: m.Action != nil renders tg.MessageService instead of
// tg.Message), so this clears body/media and sets Action instead of touching
// them. Reuses the same pts/durable-event/admin-log machinery as a normal
// edit so getChannelDifference and the fanout dispatcher see it identically.
func (s *ChannelStore) applyRetentionPurgeChannelMessage(ctx context.Context, tx pgx.Tx, channel domain.Channel, msg domain.ChannelMessage, req domain.EditChannelMessageRequest) (domain.EditChannelMessageResult, error) {
	actionJSON, err := marshalJSON(req.RetentionPurgeAction, "{}")
	if err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("encode retention purge channel action: %w", err)
	}
	pts, err := s.reserveChannelPts(ctx, tx, req.ChannelID)
	if err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("allocate retention purge channel pts: %w", err)
	}
	if _, err := tx.Exec(ctx, `
UPDATE channel_messages
SET body = '', entities = '[]'::jsonb, media = '{}'::jsonb, action = $3, edit_date = $4, pts = $5, updated_at = now()
WHERE channel_id = $1 AND id = $2`, req.ChannelID, req.ID, actionJSON, req.EditDate, pts); err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("update retention purge channel message: %w", err)
	}
	prevMsg := msg
	msg.Body = ""
	msg.Entities = nil
	msg.Media = nil
	msg.Action = req.RetentionPurgeAction
	msg.EditDate = req.EditDate
	msg.Pts = pts
	// 媒体索引/media_references 靠这次替换后的（空）媒体重建：原文档/照片
	// 不再被这条消息引用，storage retention 的孤儿判定据此推进。
	if err := replaceChannelMediaIndexTx(ctx, tx, req.ChannelID, req.ID, msg.Date, msg.Media, nil); err != nil {
		return domain.EditChannelMessageResult{}, err
	}
	event := domain.ChannelUpdateEvent{
		ChannelID:    req.ChannelID,
		Type:         domain.ChannelUpdateEditMessage,
		Pts:          pts,
		PtsCount:     1,
		Date:         req.EditDate,
		Message:      msg,
		SenderUserID: req.UserID,
	}
	if err := insertChannelEventTx(ctx, tx, event); err != nil {
		return domain.EditChannelMessageResult{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE channels SET pts = $2, updated_at = now() WHERE id = $1`, req.ChannelID, pts); err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("update retention purge channel pts: %w", err)
	}
	channel.Pts = pts
	if err := s.insertChannelAdminLogTx(ctx, tx, domain.ChannelAdminLogEvent{
		ChannelID:   req.ChannelID,
		UserID:      req.UserID,
		Date:        req.EditDate,
		Type:        domain.ChannelAdminLogEditMessage,
		PrevMessage: &prevMsg,
		NewMessage:  &msg,
	}); err != nil {
		return domain.EditChannelMessageResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.EditChannelMessageResult{}, fmt.Errorf("commit retention purge channel message: %w", err)
	}
	recipients, _ := s.ListActiveChannelMemberIDs(ctx, req.UserID, req.ChannelID, 0)
	return domain.EditChannelMessageResult{Channel: channel, Message: msg, Event: event, Recipients: recipients}, nil
}

func isChannelTodoParticipantEdit(req domain.EditChannelMessageRequest, msg domain.ChannelMessage) bool {
	if !req.AllowTodoParticipantMutation || req.SetReplyMarkup || req.Media == nil || req.Media.Kind != domain.MessageMediaKindTodo || req.Media.Todo == nil {
		return false
	}
	if msg.Media == nil || msg.Media.Kind != domain.MessageMediaKindTodo || msg.Media.Todo == nil {
		return false
	}
	if req.TodoServiceAction == nil {
		return false
	}
	switch req.TodoServiceAction.Type {
	case domain.ChannelActionTodoCompletions:
		if !msg.Media.Todo.OthersCanComplete {
			return false
		}
	case domain.ChannelActionTodoAppendTasks:
		if !msg.Media.Todo.OthersCanAppend {
			return false
		}
	default:
		return false
	}
	return msg.Body == req.Message && sameMessageEntities(msg.Entities, req.Entities)
}

func channelTodoServiceReply(msg domain.ChannelMessage) *domain.MessageReply {
	reply := &domain.MessageReply{
		Peer:      domain.Peer{Type: domain.PeerTypeChannel, ID: msg.ChannelID},
		MessageID: msg.ID,
	}
	if msg.ReplyTo != nil {
		reply.TopMessageID = msg.ReplyTo.TopMessageID
		reply.ForumTopic = msg.ReplyTo.ForumTopic
	}
	return reply
}

func (s *ChannelStore) UpdatePinnedMessage(ctx context.Context, req domain.UpdateChannelPinnedMessageRequest) (domain.UpdateChannelPinnedMessageResult, error) {
	if req.UserID == 0 || req.ChannelID == 0 || req.MessageID <= 0 {
		return domain.UpdateChannelPinnedMessageResult{}, domain.ErrChannelInvalid
	}
	beginner, ok := s.db.(txBeginner)
	if !ok {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("pin channel message: db does not support transactions")
	}
	if req.Date == 0 {
		req.Date = nowUnix()
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("begin pin channel message: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()
	channel, member, err := s.getChannelForMember(ctx, tx, req.UserID, req.ChannelID)
	if err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, err
	}
	if !canPinChannelMessages(channel, member) {
		return domain.UpdateChannelPinnedMessageResult{}, domain.ErrChannelAdminRequired
	}
	msg, err := s.getChannelMessage(ctx, tx, req.ChannelID, req.MessageID)
	if err != nil || msg.Deleted {
		return domain.UpdateChannelPinnedMessageResult{}, domain.ErrMessageIDInvalid
	}
	// 多置顶模型：pin/unpin 只翻转目标消息自身的 pinned flag，不影响其它
	// 置顶；与官方一致不设数量上限。
	if msg.Pinned == req.Pinned {
		return domain.UpdateChannelPinnedMessageResult{}, domain.ErrChannelNotModified
	}
	pts, err := s.reserveChannelPts(ctx, tx, req.ChannelID)
	if err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("allocate channel pin pts: %w", err)
	}
	if _, err := tx.Exec(ctx, `
UPDATE channel_messages SET pinned = $3
WHERE channel_id = $1 AND id = $2`, req.ChannelID, req.MessageID, req.Pinned); err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("update channel message pinned: %w", err)
	}
	// channels.pinned_message_id 维护为最新置顶 id（channelFull.pinned_msg_id 输出语义）。
	var latestPinned int
	if err := tx.QueryRow(ctx, `
UPDATE channels
SET pinned_message_id = COALESCE((
        SELECT MAX(id) FROM channel_messages
        WHERE channel_id = $1 AND pinned AND NOT deleted
    ), 0),
    pts = $2, updated_at = now()
WHERE id = $1
RETURNING pinned_message_id`, req.ChannelID, pts).Scan(&latestPinned); err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("update channel pinned message: %w", err)
	}
	channel.PinnedMessageID = latestPinned
	channel.Pts = pts
	event := domain.ChannelUpdateEvent{
		ChannelID:    req.ChannelID,
		Type:         domain.ChannelUpdatePinnedMessages,
		Pts:          pts,
		PtsCount:     1,
		Date:         req.Date,
		MessageIDs:   []int{req.MessageID},
		SenderUserID: req.UserID,
		Pinned:       req.Pinned,
	}
	if err := insertChannelEventTx(ctx, tx, event); err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, err
	}
	logMsg := msg
	logMsg.Pinned = req.Pinned
	if err := s.insertChannelAdminLogTx(ctx, tx, domain.ChannelAdminLogEvent{
		ChannelID: req.ChannelID,
		UserID:    req.UserID,
		Date:      req.Date,
		Type:      domain.ChannelAdminLogUpdatePinned,
		Message:   &logMsg,
		Query:     msg.Body,
	}); err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, err
	}
	out := domain.UpdateChannelPinnedMessageResult{Channel: channel, Event: event}
	if req.Pinned {
		// wave3-small: a pin leaves "pinned a message" in the chat, replying
		// to the pinned message, as in Telegram.
		svc, svcEvent, err := s.insertServiceMessageWithReply(ctx, tx, channel, req.UserID, req.Date,
			domain.ChannelMessageAction{Type: domain.ChannelActionPinMessage}, channelTodoServiceReply(msg), req.Silent)
		if err != nil {
			return domain.UpdateChannelPinnedMessageResult{}, err
		}
		channel.TopMessageID = svc.ID
		channel.Pts = svcEvent.Pts
		if err := upsertChannelDialogTx(ctx, tx, req.UserID, channel, svc, svc.ID, 0); err != nil {
			return domain.UpdateChannelPinnedMessageResult{}, err
		}
		out.Channel = channel
		out.ServiceMessage = svc
		out.ServiceEvent = svcEvent
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("commit pin channel message: %w", err)
	}
	committed = true
	out.Recipients, _ = s.ListActiveChannelMemberIDs(ctx, req.UserID, req.ChannelID, 0)
	return out, nil
}

// UnpinAllChannelMessages clears every pinned message in the channel with one
// channel-pts event carrying all cleared ids.
func (s *ChannelStore) UnpinAllChannelMessages(ctx context.Context, req domain.UnpinAllChannelMessagesRequest) (domain.UpdateChannelPinnedMessageResult, error) {
	if req.UserID == 0 || req.ChannelID == 0 {
		return domain.UpdateChannelPinnedMessageResult{}, domain.ErrChannelInvalid
	}
	beginner, ok := s.db.(txBeginner)
	if !ok {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("unpin all channel messages: db does not support transactions")
	}
	if req.Date == 0 {
		req.Date = nowUnix()
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("begin unpin all channel messages: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()
	channel, member, err := s.getChannelForMember(ctx, tx, req.UserID, req.ChannelID)
	if err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, err
	}
	if !canPinChannelMessages(channel, member) {
		return domain.UpdateChannelPinnedMessageResult{}, domain.ErrChannelAdminRequired
	}
	rows, err := tx.Query(ctx, `
UPDATE channel_messages SET pinned = false
WHERE channel_id = $1 AND pinned AND NOT deleted
RETURNING id`, req.ChannelID)
	if err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("unpin all channel messages: %w", err)
	}
	cleared := []int(nil)
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return domain.UpdateChannelPinnedMessageResult{}, err
		}
		cleared = append(cleared, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, err
	}
	if len(cleared) == 0 {
		return domain.UpdateChannelPinnedMessageResult{}, domain.ErrChannelNotModified
	}
	sort.Ints(cleared)
	pts, err := s.reserveChannelPts(ctx, tx, req.ChannelID)
	if err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("allocate channel unpin-all pts: %w", err)
	}
	if _, err := tx.Exec(ctx, `
UPDATE channels SET pinned_message_id = 0, pts = $2, updated_at = now()
WHERE id = $1`, req.ChannelID, pts); err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("clear channel pinned message: %w", err)
	}
	channel.PinnedMessageID = 0
	channel.Pts = pts
	event := domain.ChannelUpdateEvent{
		ChannelID:    req.ChannelID,
		Type:         domain.ChannelUpdatePinnedMessages,
		Pts:          pts,
		PtsCount:     1,
		Date:         req.Date,
		MessageIDs:   cleared,
		SenderUserID: req.UserID,
		Pinned:       false,
	}
	if err := insertChannelEventTx(ctx, tx, event); err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.UpdateChannelPinnedMessageResult{}, fmt.Errorf("commit unpin all channel messages: %w", err)
	}
	committed = true
	recipients, _ := s.ListActiveChannelMemberIDs(ctx, req.UserID, req.ChannelID, 0)
	return domain.UpdateChannelPinnedMessageResult{Channel: channel, Event: event, Recipients: recipients}, nil
}

func canPinChannelMessages(channel domain.Channel, member domain.ChannelMember) bool {
	if member.Role == domain.ChannelRoleCreator {
		return true
	}
	if member.Role == domain.ChannelRoleAdmin {
		// broadcast 频道管理员按 edit_messages 判定（频道的权限编辑 UI
		// 没有 pin_messages 位）；megagroup 管理员按 pin_messages。
		if channel.Broadcast && !channel.Megagroup {
			return member.AdminRights.EditMessages
		}
		return member.AdminRights.PinMessages
	}
	// 公开 megagroup 普通成员不可 pin；私有 megagroup 按默认/个人禁言位。
	if !channel.Megagroup || channel.Username != "" {
		return false
	}
	return !channel.DefaultBannedRights.PinMessages && !member.BannedRights.PinMessages
}

func canEditChannelMessage(member domain.ChannelMember) bool {
	return member.Role == domain.ChannelRoleCreator || (member.Role == domain.ChannelRoleAdmin && member.AdminRights.EditMessages)
}

// ClearDanglingPinnedMessage 把指向已删除消息的置顶值清零；不占 channel
// pts、不发事件（官方删除即从置顶集合移除，无对应 update）。
func (s *ChannelStore) ClearDanglingPinnedMessage(ctx context.Context, channelID int64, messageID int) error {
	if channelID == 0 || messageID <= 0 {
		return domain.ErrChannelInvalid
	}
	_, err := s.db.Exec(ctx, `
UPDATE channels
SET pinned_message_id = 0, updated_at = now()
WHERE id = $1 AND pinned_message_id = $2`, channelID, messageID)
	if err != nil {
		return fmt.Errorf("clear dangling pinned message: %w", err)
	}
	return nil
}

// reconcileChannelEditMentionsTx 在文本编辑后维护 channel_unread_mentions：
// 新出现的 @ 目标按发送时的写入边界补行；不再被 @ 的用户删除其行并重算
// dialog 计数。被回复消息作者的隐式提及不在实体集合内，显式排除。
func (s *ChannelStore) reconcileChannelEditMentionsTx(ctx context.Context, tx pgx.Tx, channel domain.Channel, msg domain.ChannelMessage, actorUserID int64, newTargets []int64) error {
	if channel.Broadcast && !channel.Megagroup {
		return nil
	}
	keep := make(map[int64]struct{}, len(newTargets)+1)
	for _, id := range newTargets {
		if id != 0 {
			keep[id] = struct{}{}
		}
	}
	if msg.ReplyTo != nil && msg.ReplyTo.MessageID > 0 {
		if target, err := s.getChannelMessage(ctx, tx, channel.ID, msg.ReplyTo.MessageID); err == nil {
			if author := target.ReplyMentionUserID(); author != 0 {
				keep[author] = struct{}{}
			}
		}
	}
	rows, err := tx.Query(ctx, `
SELECT user_id FROM channel_unread_mention_index
WHERE channel_id = $1 AND message_id = $2`, channel.ID, msg.ID)
	if err != nil {
		return fmt.Errorf("list edit mention owners: %w", err)
	}
	existing := make(map[int64]struct{})
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		existing[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	removed := make([]int64, 0)
	for id := range existing {
		if _, ok := keep[id]; !ok {
			removed = append(removed, id)
		}
	}
	added := make([]int64, 0, len(newTargets))
	for _, id := range newTargets {
		if id == 0 {
			continue
		}
		if _, ok := existing[id]; !ok {
			added = append(added, id)
		}
	}
	if len(removed) > 0 {
		if err := deleteChannelUnreadMentionsForUsersTx(ctx, tx, channel.ID, []int{msg.ID}, removed); err != nil {
			return err
		}
	}
	if len(added) > 0 {
		if err := insertChannelUnreadMentionsTx(ctx, tx, channel.ID, msg, actorUserID, added); err != nil {
			return err
		}
	}
	return nil
}
