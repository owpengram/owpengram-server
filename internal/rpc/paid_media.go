package rpc

import (
	"context"
	"errors"
	"strconv"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// wave3-paidmedia: paid media over MTProto.
//
//   - messages.sendMedia(inputMediaPaidMedia): a channel admin posts paid
//     photos/videos to a broadcast channel (the channel is paid), a bot sends
//     them to a user (the bot is paid).
//   - Who sees the media: the paid bot, the admins of the paid channel and
//     the buyers. Everybody else gets previews (paid_media_convert.go). The
//     check runs per viewer on the history/getMessages/search/difference
//     projections and on messages.getExtendedMedia, which the official
//     clients poll for visible paid posts.
//   - payments.getPaymentForm / sendStarsForm(inputInvoiceMessage) buy it: the
//     money layer debits the buyer and credits the seller as pending, and the
//     buyer gets updateMessageExtendedMedia.

// paidMediaStoreProvider is how app/bots.Service exposes the purchase store.
type paidMediaStoreProvider interface {
	PaidMediaStore() store.PaidMedia
}

func (r *Router) paidMediaStore() store.PaidMedia {
	if r == nil || r.deps.Bots == nil {
		return nil
	}
	if direct, ok := r.deps.Bots.(store.PaidMedia); ok {
		return direct
	}
	if p, ok := r.deps.Bots.(paidMediaStoreProvider); ok {
		return p.PaidMediaStore()
	}
	return nil
}

// paidMediaChargeID is the charge id of a paid media purchase. It is bound to
// the buyer and the form, so a resubmitted form replays instead of charging
// twice, and no one can take another user's charge id.
func paidMediaChargeID(userID, formID int64) string {
	return "pm-" + strconv.FormatInt(userID, 10) + "-" + strconv.FormatInt(formID, 10)
}

// paidMediaUnlockedIDs returns the ids of the media in paid the viewer may
// see: the paid bot itself, an admin of the paid channel, or a buyer.
func (r *Router) paidMediaUnlockedIDs(ctx context.Context, viewerID int64, paid []*domain.MessagePaidMedia) map[int64]bool {
	out := make(map[int64]bool, len(paid))
	if viewerID <= 0 || len(paid) == 0 {
		return out
	}
	admins := make(map[int64]bool)
	var check []int64
	checked := make(map[int64]bool)
	for _, p := range paid {
		if p == nil || out[p.ID] {
			continue
		}
		switch p.PayeeType {
		case domain.PeerTypeUser:
			if p.PayeeID == viewerID {
				out[p.ID] = true
				continue
			}
		case domain.PeerTypeChannel:
			admin, seen := admins[p.PayeeID]
			if !seen {
				admin = r.paidMediaChannelAdmin(ctx, viewerID, p.PayeeID)
				admins[p.PayeeID] = admin
			}
			if admin {
				out[p.ID] = true
				continue
			}
		}
		if !checked[p.ID] {
			checked[p.ID] = true
			check = append(check, p.ID)
		}
	}
	if len(check) == 0 {
		return out
	}
	purchases := r.paidMediaStore()
	if purchases == nil {
		return out
	}
	bought, err := purchases.PaidMediaPurchasedIDs(ctx, viewerID, check)
	if err != nil {
		if r.log != nil {
			r.log.Warn("paid media purchase lookup failed", zap.Int64("viewer_id", viewerID), zap.Error(err))
		}
		return out
	}
	for id, ok := range bought {
		if ok {
			out[id] = true
		}
	}
	return out
}

// paidMediaChannelAdmin reports whether viewerID administers the channel.
func (r *Router) paidMediaChannelAdmin(ctx context.Context, viewerID, channelID int64) bool {
	if r.deps.Channels == nil || channelID <= 0 {
		return false
	}
	view, err := r.deps.Channels.GetChannel(ctx, viewerID, channelID)
	if err != nil || view.Forbidden || view.Self.UserID != viewerID || view.Self.Status != domain.ChannelMemberActive {
		return false
	}
	return view.Self.Role == domain.ChannelRoleCreator || view.Self.Role == domain.ChannelRoleAdmin
}

// unlockPaidMediaMessages returns msgs with the paid media the viewer may see
// unlocked. The input slice and its media are never modified.
func (r *Router) unlockPaidMediaMessages(ctx context.Context, viewerID int64, msgs []domain.Message) []domain.Message {
	var paid []*domain.MessagePaidMedia
	for i := range msgs {
		if p := domain.PaidMediaOf(msgs[i].Media); p != nil && !p.Unlocked {
			paid = append(paid, p)
		}
	}
	if len(paid) == 0 {
		return msgs
	}
	unlocked := r.paidMediaUnlockedIDs(ctx, viewerID, paid)
	if len(unlocked) == 0 {
		return msgs
	}
	out := append([]domain.Message(nil), msgs...)
	for i := range out {
		if p := domain.PaidMediaOf(out[i].Media); p != nil && unlocked[p.ID] {
			out[i].Media = domain.WithPaidMediaUnlocked(out[i].Media)
		}
	}
	return out
}

// unlockPaidMediaChannelMessages is unlockPaidMediaMessages for channel
// messages.
func (r *Router) unlockPaidMediaChannelMessages(ctx context.Context, viewerID int64, msgs []domain.ChannelMessage) []domain.ChannelMessage {
	var paid []*domain.MessagePaidMedia
	for i := range msgs {
		if p := domain.PaidMediaOf(msgs[i].Media); p != nil && !p.Unlocked {
			paid = append(paid, p)
		}
	}
	if len(paid) == 0 {
		return msgs
	}
	unlocked := r.paidMediaUnlockedIDs(ctx, viewerID, paid)
	if len(unlocked) == 0 {
		return msgs
	}
	out := append([]domain.ChannelMessage(nil), msgs...)
	for i := range out {
		if p := domain.PaidMediaOf(out[i].Media); p != nil && unlocked[p.ID] {
			out[i].Media = domain.WithPaidMediaUnlocked(out[i].Media)
		}
	}
	return out
}

// unlockPaidMediaDifference unlocks the paid media of a difference's
// message events for the viewer.
func (r *Router) unlockPaidMediaDifference(ctx context.Context, viewerID int64, diff domain.UpdateDifference) domain.UpdateDifference {
	diff.Events = r.unlockPaidMediaEvents(ctx, viewerID, diff.Events)
	return diff
}

// unlockPaidMediaEvents unlocks the paid media of message events for the
// viewer. The input slice is never modified.
func (r *Router) unlockPaidMediaEvents(ctx context.Context, viewerID int64, events []domain.UpdateEvent) []domain.UpdateEvent {
	msgs := make([]domain.Message, len(events))
	hasPaid := false
	for i := range events {
		msgs[i] = events[i].Message
		if p := domain.PaidMediaOf(msgs[i].Media); p != nil && !p.Unlocked {
			hasPaid = true
		}
	}
	if !hasPaid {
		return events
	}
	unlocked := r.unlockPaidMediaMessages(ctx, viewerID, msgs)
	out := append([]domain.UpdateEvent(nil), events...)
	for i := range out {
		out[i].Message.Media = unlocked[i].Media
	}
	return out
}

// unlockPaidMediaChannelDifference unlocks the paid media of a channel
// difference for the viewer.
func (r *Router) unlockPaidMediaChannelDifference(ctx context.Context, viewerID int64, diff domain.ChannelDifference) domain.ChannelDifference {
	diff.NewMessages = r.unlockPaidMediaChannelMessages(ctx, viewerID, diff.NewMessages)
	msgs := make([]domain.ChannelMessage, len(diff.OtherUpdates))
	hasPaid := false
	for i := range diff.OtherUpdates {
		msgs[i] = diff.OtherUpdates[i].Message
		if p := domain.PaidMediaOf(msgs[i].Media); p != nil && !p.Unlocked {
			hasPaid = true
		}
	}
	if !hasPaid {
		return diff
	}
	unlocked := r.unlockPaidMediaChannelMessages(ctx, viewerID, msgs)
	others := append([]domain.ChannelUpdateEvent(nil), diff.OtherUpdates...)
	for i := range others {
		others[i].Message.Media = unlocked[i].Media
	}
	diff.OtherUpdates = others
	return diff
}

// paidMediaMessage is one loaded message carrying paid media, in the
// viewer's own view (private box id or channel message id).
type paidMediaMessage struct {
	peer  domain.Peer
	msgID int
	media *domain.MessageMedia
	paid  *domain.MessagePaidMedia
}

// paidMediaMessages loads the messages ids of peer the viewer can see and
// keeps those with paid media.
func (r *Router) paidMediaMessages(ctx context.Context, viewerID int64, peer domain.Peer, ids []int) []paidMediaMessage {
	if viewerID <= 0 || len(ids) == 0 {
		return nil
	}
	var out []paidMediaMessage
	switch peer.Type {
	case domain.PeerTypeUser:
		if r.deps.Messages == nil {
			return nil
		}
		list, err := r.deps.Messages.GetMessages(ctx, viewerID, ids)
		if err != nil {
			return nil
		}
		for _, msg := range list.Messages {
			if msg.Deleted || msg.Peer != peer {
				continue
			}
			if paid := domain.PaidMediaOf(msg.Media); paid != nil {
				out = append(out, paidMediaMessage{peer: peer, msgID: msg.ID, media: msg.Media, paid: paid})
			}
		}
	case domain.PeerTypeChannel:
		if r.deps.Channels == nil {
			return nil
		}
		history, err := r.deps.Channels.GetMessages(ctx, viewerID, peer.ID, ids)
		if err != nil {
			return nil
		}
		for _, msg := range history.Messages {
			if msg.Deleted || msg.ChannelID != peer.ID {
				continue
			}
			if paid := domain.PaidMediaOf(msg.Media); paid != nil {
				out = append(out, paidMediaMessage{peer: peer, msgID: msg.ID, media: msg.Media, paid: paid})
			}
		}
	}
	return out
}

// paidMediaExtendedMediaUpdates answers messages.getExtendedMedia: one
// updateMessageExtendedMedia per requested paid media the viewer may see.
func (r *Router) paidMediaExtendedMediaUpdates(ctx context.Context, viewerID int64, peer domain.Peer, ids []int) *tg.Updates {
	out := tgEmptyUpdates(int(r.clock.Now().Unix()))
	loaded := r.paidMediaMessages(ctx, viewerID, peer, ids)
	if len(loaded) == 0 {
		return out
	}
	paid := make([]*domain.MessagePaidMedia, 0, len(loaded))
	for _, item := range loaded {
		paid = append(paid, item.paid)
	}
	unlocked := r.paidMediaUnlockedIDs(ctx, viewerID, paid)
	for _, item := range loaded {
		if !unlocked[item.paid.ID] {
			continue
		}
		out.Updates = append(out.Updates, paidMediaExtendedUpdate(item.peer, item.msgID, item.media))
	}
	return out
}

func paidMediaExtendedUpdate(peer domain.Peer, msgID int, media *domain.MessageMedia) *tg.UpdateMessageExtendedMedia {
	unlocked := domain.WithPaidMediaUnlocked(media)
	return &tg.UpdateMessageExtendedMedia{
		Peer: tgPeer(peer), MsgID: msgID, ExtendedMedia: tgPaidMediaExtended(unlocked.PaidMedia),
	}
}

// paidMediaForInvoice resolves inputInvoiceMessage to a paid media the
// viewer can see. handled is false when the message carries no paid media,
// so the bot invoice and Premium paths can try it.
func (r *Router) paidMediaForInvoice(ctx context.Context, viewerID int64, inv *tg.InputInvoiceMessage) (paidMediaMessage, bool) {
	if inv == nil || inv.MsgID <= 0 {
		return paidMediaMessage{}, false
	}
	peer, err := r.checkedDomainPeerFromInputPeer(ctx, viewerID, inv.Peer)
	if err != nil {
		return paidMediaMessage{}, false
	}
	loaded := r.paidMediaMessages(ctx, viewerID, peer, []int{inv.MsgID})
	if len(loaded) != 1 || loaded[0].msgID != inv.MsgID {
		return paidMediaMessage{}, false
	}
	return loaded[0], true
}

// paidMediaOwnedErr refuses to sell media to whoever may already see it.
func (r *Router) paidMediaOwnedErr(ctx context.Context, viewerID int64, paid *domain.MessagePaidMedia) error {
	if r.paidMediaUnlockedIDs(ctx, viewerID, []*domain.MessagePaidMedia{paid})[paid.ID] {
		return tgerr.New(400, "INVOICE_ALREADY_PAID")
	}
	return nil
}

// paidMediaPaymentForm answers getPaymentForm(inputInvoiceMessage) for a
// paid media message.
func (r *Router) paidMediaPaymentForm(ctx context.Context, userID int64, inv *tg.InputInvoiceMessage) (tg.PaymentsPaymentFormClass, bool, error) {
	target, ok := r.paidMediaForInvoice(ctx, userID, inv)
	if !ok {
		return nil, false, nil
	}
	if r.paidMediaStore() == nil {
		return nil, true, notImplementedErr()
	}
	if err := r.paidMediaOwnedErr(ctx, userID, target.paid); err != nil {
		return nil, true, err
	}
	formID := randomNonZeroInt64()
	if formID < 0 {
		formID = -formID
	}
	if formID <= 0 {
		formID = 1
	}
	title := "Paid media"
	form := &tg.PaymentsPaymentFormStars{
		FormID:      formID,
		Title:       title,
		Description: withPaidOnlyNote("", r.botPaymentPaidOnlyNote(ctx, userID, target.paid.Stars)),
		Invoice: tg.Invoice{
			Currency: domain.PremiumCurrencyStars,
			Prices:   []tg.LabeledPrice{{Label: title, Amount: target.paid.Stars}},
			TermsURL: r.cfg.StarsTermsURL,
		},
		Users: []tg.UserClass{},
	}
	if payee := target.paid.Payee(); payee.Type == domain.PeerTypeUser {
		// Like Telegram: the bot that sells the media is the form's bot.
		form.BotID = payee.ID
		if r.deps.Users != nil {
			if bot, found, err := r.deps.Users.ByID(ctx, userID, payee.ID); err == nil && found {
				form.Users = tgUsersForViewer(userID, []domain.User{bot})
			}
		}
	}
	return form, true, nil
}

// sendPaidMediaStarsForm buys a paid media (sendStarsForm with
// inputInvoiceMessage).
func (r *Router) sendPaidMediaStarsForm(ctx context.Context, userID, formID int64, inv *tg.InputInvoiceMessage) (tg.PaymentsPaymentResultClass, bool, error) {
	target, ok := r.paidMediaForInvoice(ctx, userID, inv)
	if !ok {
		return nil, false, nil
	}
	purchases := r.paidMediaStore()
	if purchases == nil {
		return nil, true, notImplementedErr()
	}
	if formID <= 0 {
		return nil, true, tgerr.New(400, "PAYMENT_FORM_INVALID")
	}
	payee := target.paid.Payee()
	if payee.Type == domain.PeerTypeUser && payee.ID == userID || payee.Type == domain.PeerTypeChannel && r.paidMediaChannelAdmin(ctx, userID, payee.ID) {
		return nil, true, tgerr.New(400, "INVOICE_ALREADY_PAID")
	}
	if r.deps.Stars != nil {
		// Apply the configured starting grant before checkout, as the other
		// Stars purchases do.
		if _, err := r.deps.Stars.GetBalance(ctx, userID); err != nil {
			return nil, true, starsErr(err)
		}
	}
	now := int(r.clock.Now().Unix())
	charge, replayed, err := purchases.PayPaidMedia(ctx, domain.PaidMediaPurchase{
		ChargeID: paidMediaChargeID(userID, formID), UserID: userID, MediaID: target.paid.ID,
		Payee: payee, Amount: target.paid.Stars, Payload: target.paid.Payload,
		Peer: target.peer, MsgID: target.msgID, Date: now, Media: target.paid,
	})
	if err != nil {
		if errors.Is(err, domain.ErrPaidMediaAlreadyPurchased) {
			return nil, true, tgerr.New(400, "INVOICE_ALREADY_PAID")
		}
		r.notifyStarsPaidOnly(ctx, userID, err)
		return nil, true, starsFormErr(err)
	}
	if replayed && charge.Refunded {
		return nil, true, tgerr.New(400, "FORM_EXPIRED")
	}
	updates := []tg.UpdateClass{paidMediaExtendedUpdate(target.peer, target.msgID, target.media)}
	if r.deps.Stars != nil {
		if balance, err := r.deps.Stars.GetBalance(ctx, userID); err == nil {
			updates = append(updates, &tg.UpdateStarsBalance{Balance: &tg.StarsAmount{Amount: balance.Balance}})
		}
	}
	if !replayed {
		// The buyer's other sessions unlock the media as well.
		r.pushUserUpdates(ctx, userID, &tg.Updates{Updates: updates, Users: []tg.UserClass{}, Chats: []tg.ChatClass{}, Date: now})
		r.notifyPaidMediaPurchase(ctx, userID, charge, target.paid)
	}
	return &tg.PaymentsPaymentResult{Updates: &tg.Updates{Updates: updates, Users: []tg.UserClass{}, Chats: []tg.ChatClass{}, Date: now}}, true, nil
}

// notifyPaidMediaPurchase gives the selling bot Update.purchased_paid_media:
// Telegram sends it for media a bot sold (not a channel) with a non-empty
// payload.
func (r *Router) notifyPaidMediaPurchase(ctx context.Context, buyerID int64, charge domain.StarsCharge, paid *domain.MessagePaidMedia) {
	if paid == nil || paid.PayeeType != domain.PeerTypeUser || paid.Payload == "" {
		return
	}
	if r.enqueueBotAPIEvent(ctx, paid.PayeeID, domain.BotAPIUpdatePurchasedPaidMedia, domain.BotAPIEvent{
		Key: "paid-media:" + charge.ChargeID, ActorUserID: buyerID, Date: charge.PaidAt,
		PaidMediaPurchased: &domain.BotAPIPaidMediaPurchased{Payload: paid.Payload},
	}) {
		r.notifyBotAPIUpdate(paid.PayeeID)
	}
	r.pushBotPurchasedPaidMedia(ctx, paid.PayeeID, buyerID, paid.Payload) // wave4-misc
}
