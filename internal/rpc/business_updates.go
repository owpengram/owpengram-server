package rpc

import (
	"context"
	"sort"
	"strconv"

	"telesrv/internal/domain"
)

// wave4-business: business_message, edited_business_message and
// deleted_business_messages.
//
// A business account's private messages reach its connected bot when the
// connection is enabled and the recipients rules give the bot that chat:
// messages from the customer and the owner's own outgoing messages, as in
// Telegram. What the bot itself does through the connection is not echoed
// back to it. The queue row carries only ids; the message is read from the
// owner's box when the bot fetches its updates, so it is current and a
// deleted message is not delivered.

type businessEchoKey struct{}

// withoutBusinessEcho marks ctx as an action the connected bot of ownerUserID
// took itself: that owner's bot is not told about it.
func withoutBusinessEcho(ctx context.Context, ownerUserID int64) context.Context {
	return context.WithValue(ctx, businessEchoKey{}, ownerUserID)
}

func businessEchoOwner(ctx context.Context) int64 {
	v, _ := ctx.Value(businessEchoKey{}).(int64)
	return v
}

// enqueueBusinessMessageUpdatesAsync queues business_message for both sides of
// a private send.
func (r *Router) enqueueBusinessMessageUpdatesAsync(ctx context.Context, res domain.SendPrivateTextResult) {
	if r == nil || r.deps.BotAPIUpdates == nil || res.Duplicate {
		return
	}
	if _, ok := r.businessConnections(); !ok {
		return
	}
	skip := businessEchoOwner(ctx)
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		if res.SenderMessage.Out && res.SenderMessage.OwnerUserID != skip {
			r.enqueueBusinessMessage(jobCtx, domain.BotAPIUpdateBusinessMessage, res.SenderMessage)
		}
		if res.RecipientMessage.OwnerUserID != skip {
			r.enqueueBusinessMessage(jobCtx, domain.BotAPIUpdateBusinessMessage, res.RecipientMessage)
		}
	})
}

// enqueueBusinessEditUpdatesAsync queues edited_business_message for every
// side of a private edit.
func (r *Router) enqueueBusinessEditUpdatesAsync(ctx context.Context, res domain.EditMessageResult) {
	if r == nil || r.deps.BotAPIUpdates == nil || len(res.Edited) == 0 {
		return
	}
	if _, ok := r.businessConnections(); !ok {
		return
	}
	skip := businessEchoOwner(ctx)
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		for _, item := range res.Edited {
			if item.Message.OwnerUserID == 0 {
				item.Message.OwnerUserID = item.UserID
			}
			if item.Message.OwnerUserID == skip {
				continue
			}
			r.enqueueBusinessMessage(jobCtx, domain.BotAPIUpdateEditedBusinessMessage, item.Message)
		}
	})
}

func (r *Router) enqueueBusinessMessage(ctx context.Context, kind domain.BotAPIUpdateKind, msg domain.Message) {
	owner := msg.OwnerUserID
	if owner <= 0 || msg.ID <= 0 || msg.Peer.Type != domain.PeerTypeUser || msg.Peer.ID <= 0 || msg.Peer.ID == owner {
		return
	}
	conn, bot, ok := r.businessOwnerConnection(ctx, owner)
	if !ok || !r.businessOwnerPremium(ctx, owner) || !r.businessChatInScope(ctx, conn, bot, msg.Peer.ID) {
		return
	}
	svc, ok := r.businessConnections()
	if !ok {
		return
	}
	date := msg.Date
	if kind == domain.BotAPIUpdateEditedBusinessMessage && msg.EditDate > 0 {
		date = msg.EditDate
	}
	if date <= 0 {
		date = int(r.clock.Now().Unix())
	}
	if err := svc.RecordBusinessBotMessages(ctx, []domain.BusinessBotMessage{{
		OwnerUserID: owner, MessageID: msg.ID, PeerUserID: msg.Peer.ID, BotUserID: conn.BotUserID,
		ConnectionID: conn.ID, Outgoing: msg.Out, Date: msg.Date,
	}}); err != nil {
		r.log.Warn("record business message")
	}
	key := "business:" + conn.ID + ":" + strconv.Itoa(msg.ID)
	if kind == domain.BotAPIUpdateEditedBusinessMessage {
		key += ":" + strconv.Itoa(date) + ":" + strconv.FormatInt(randomNonZeroInt64(), 36)
	}
	r.enqueueBotAPIEvent(ctx, conn.BotUserID, kind, domain.BotAPIEvent{
		Key:  key,
		Chat: msg.Peer,
		Date: date,
		Business: &domain.BotAPIBusinessEvent{
			ConnectionID: conn.ID, OwnerUserID: owner, BotUserID: conn.BotUserID, MessageID: msg.ID,
		},
	})
}

// enqueueBusinessDeleteUpdatesAsync queues deleted_business_messages for the
// ids a delete removed from business accounts' boxes. Only messages the bot
// was given (and so knows) are reported, grouped by chat.
func (r *Router) enqueueBusinessDeleteUpdatesAsync(ctx context.Context, res domain.DeleteMessagesResult) {
	if r == nil || r.deps.BotAPIUpdates == nil {
		return
	}
	svc, ok := r.businessConnections()
	if !ok {
		return
	}
	var items []domain.DeletedMessagesForUser
	for _, item := range res.Deleted {
		if item.UserID > 0 && len(item.MessageIDs) > 0 {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return
	}
	skip := businessEchoOwner(ctx)
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		for _, item := range items {
			r.enqueueBusinessDeleted(jobCtx, svc, item.UserID, item.MessageIDs, item.UserID != skip)
		}
	})
}

// enqueueBusinessDeleted reports deleted ids of one owner and forgets them.
// notify=false only forgets (the bot deleted them itself).
func (r *Router) enqueueBusinessDeleted(ctx context.Context, svc BusinessConnectionService, owner int64, ids []int, notify bool) {
	known, err := svc.ListBusinessBotMessages(ctx, owner, ids)
	if err != nil || len(known) == 0 {
		return
	}
	if err := svc.DeleteBusinessBotMessages(ctx, owner, ids); err != nil {
		r.log.Warn("forget deleted business messages")
	}
	if !notify {
		return
	}
	conn, _, ok := r.businessOwnerConnection(ctx, owner)
	if !ok || !r.businessOwnerPremium(ctx, owner) {
		return
	}
	byPeer := map[int64][]int{}
	for _, msg := range known {
		if msg.BotUserID == conn.BotUserID {
			byPeer[msg.PeerUserID] = append(byPeer[msg.PeerUserID], msg.MessageID)
		}
	}
	date := int(r.clock.Now().Unix())
	for peerID, peerIDs := range byPeer {
		sort.Ints(peerIDs)
		r.enqueueBotAPIEvent(ctx, conn.BotUserID, domain.BotAPIUpdateDeletedBusinessMessages, domain.BotAPIEvent{
			Key:  "business_deleted:" + conn.ID + ":" + strconv.FormatInt(randomNonZeroInt64(), 36),
			Chat: domain.Peer{Type: domain.PeerTypeUser, ID: peerID},
			Date: date,
			Business: &domain.BotAPIBusinessEvent{
				ConnectionID: conn.ID, OwnerUserID: owner, BotUserID: conn.BotUserID, MessageIDs: peerIDs,
			},
		})
	}
}

// botAPIAttachBusinessMessages fills business_message and
// edited_business_message events with the message from the owner's box (and
// the message it replies to). An event whose message is gone is dropped.
func (r *Router) botAPIAttachBusinessMessages(ctx context.Context, botID int64, events []domain.UpdateEvent) []domain.UpdateEvent {
	if r == nil || r.deps.Messages == nil || len(events) == 0 {
		return events
	}
	idsByOwner := map[int64][]int{}
	for _, event := range events {
		if b := businessMessageEvent(event); b != nil && b.BotUserID == botID {
			idsByOwner[b.OwnerUserID] = append(idsByOwner[b.OwnerUserID], b.MessageID)
		}
	}
	if len(idsByOwner) == 0 {
		return events
	}
	messages := map[int64]map[int]domain.Message{}
	sentByBot := map[int64]map[int]bool{}
	svc, _ := r.businessConnections()
	for owner, ids := range idsByOwner {
		list, err := r.deps.Messages.GetMessages(ctx, owner, ids)
		if err != nil {
			continue
		}
		byID := map[int]domain.Message{}
		var replyIDs []int
		for _, msg := range list.Messages {
			byID[msg.ID] = msg
			if id := botAPISameChatReplyID(msg); id > 0 {
				replyIDs = append(replyIDs, id)
			}
		}
		if len(replyIDs) > 0 {
			if replies, err := r.deps.Messages.GetMessages(ctx, owner, replyIDs); err == nil {
				for _, msg := range replies.Messages {
					if _, exists := byID[msg.ID]; !exists {
						byID[msg.ID] = msg
					}
				}
			}
		}
		messages[owner] = byID
		if svc != nil {
			known, err := svc.ListBusinessBotMessages(ctx, owner, ids)
			if err == nil {
				flags := map[int]bool{}
				for _, item := range known {
					if item.SentByBot && item.BotUserID == botID {
						flags[item.MessageID] = true
					}
				}
				sentByBot[owner] = flags
			}
		}
	}
	out := events[:0]
	for _, event := range events {
		b := businessMessageEvent(event)
		if b == nil {
			out = append(out, event)
			continue
		}
		if b.BotUserID != botID {
			continue
		}
		msg, ok := messages[b.OwnerUserID][b.MessageID]
		if !ok || msg.Peer != event.BotAPIEvent.Chat {
			continue
		}
		event.Message = msg
		event.BotAPIEvent.Business.SentByBot = sentByBot[b.OwnerUserID][b.MessageID]
		if id := botAPISameChatReplyID(msg); id > 0 {
			if reply, ok := messages[b.OwnerUserID][id]; ok && reply.Peer == msg.Peer {
				reply := reply
				event.BotAPIReplyTo = &reply
			}
		}
		out = append(out, event)
	}
	return out
}

func businessMessageEvent(event domain.UpdateEvent) *domain.BotAPIBusinessEvent {
	if event.Type != domain.UpdateEventBotAPIEvent || event.BotAPIEvent == nil || event.BotAPIEvent.Business == nil {
		return nil
	}
	switch event.BotAPIEventKind {
	case domain.BotAPIUpdateBusinessMessage, domain.BotAPIUpdateEditedBusinessMessage:
		return event.BotAPIEvent.Business
	}
	return nil
}
