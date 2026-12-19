package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
)

// wave3-paidmedia: messages.sendMedia(inputMediaPaidMedia).

// paidMediaPayee decides who is paid for paid media sent by userID to peer:
// the channel for a post in a broadcast channel the user may post to, the bot
// itself for a bot's private message. Anything else can't carry paid media.
func (r *Router) paidMediaPayee(ctx context.Context, userID int64, peer domain.Peer) (domain.Peer, error) {
	switch peer.Type {
	case domain.PeerTypeChannel:
		if r.deps.Channels == nil {
			return domain.Peer{}, peerIDInvalidErr()
		}
		view, err := r.deps.Channels.GetChannel(ctx, userID, peer.ID)
		if err != nil || view.Forbidden {
			return domain.Peer{}, channelInvalidErr(err)
		}
		if !view.Channel.Broadcast || view.Channel.Megagroup {
			return domain.Peer{}, mediaInvalidErr()
		}
		if !canManageChannelStars(view) {
			return domain.Peer{}, tgerr.New(403, "CHAT_ADMIN_REQUIRED")
		}
		return peer, nil
	case domain.PeerTypeUser:
		if !r.userIsBot(ctx, userID) || peer.ID == userID {
			return domain.Peer{}, mediaInvalidErr()
		}
		return domain.Peer{Type: domain.PeerTypeUser, ID: userID}, nil
	default:
		return domain.Peer{}, mediaInvalidErr()
	}
}

// resolvePaidMediaItems resolves the photos and videos of a paid media.
func (r *Router) resolvePaidMediaItems(ctx context.Context, userID int64, inputs []tg.InputMediaClass) ([]domain.MessageMedia, error) {
	if len(inputs) == 0 || len(inputs) > domain.PaidMediaMaxItems {
		return nil, mediaInvalidErr()
	}
	items := make([]domain.MessageMedia, 0, len(inputs))
	for _, input := range inputs {
		switch input.(type) {
		case *tg.InputMediaUploadedPhoto, *tg.InputMediaPhoto, *tg.InputMediaPhotoExternal,
			*tg.InputMediaUploadedDocument, *tg.InputMediaDocument, *tg.InputMediaDocumentExternal:
		default:
			return nil, mediaInvalidErr()
		}
		media, err := r.resolveInputMedia(ctx, userID, input)
		if err != nil {
			return nil, err
		}
		if media == nil {
			return nil, mediaInvalidErr()
		}
		// The paid media hides the content itself: a spoiler on top of it
		// means nothing.
		item := *media
		item.Spoiler = false
		if !domain.PaidMediaItemAllowed(&item) {
			return nil, mediaInvalidErr()
		}
		items = append(items, item)
	}
	return items, nil
}

// buildPaidMedia validates inputMediaPaidMedia and resolves it.
func (r *Router) buildPaidMedia(ctx context.Context, userID int64, peer domain.Peer, input *tg.InputMediaPaidMedia) (*domain.MessageMedia, error) {
	if input.StarsAmount <= 0 || input.StarsAmount > domain.PaidMediaMaxStars {
		return nil, starsAmountInvalidErr()
	}
	payee, err := r.paidMediaPayee(ctx, userID, peer)
	if err != nil {
		return nil, err
	}
	payload := ""
	if raw, ok := input.GetPayload(); ok && r.userIsBot(ctx, userID) {
		// The payload is a bot-only field.
		if len(raw) > domain.PaidMediaMaxPayload {
			return nil, tgerr.New(400, "PAYLOAD_INVALID")
		}
		payload = raw
	}
	items, err := r.resolvePaidMediaItems(ctx, userID, input.ExtendedMedia)
	if err != nil {
		return nil, err
	}
	paid := &domain.MessagePaidMedia{
		ID: randomNonZeroInt64(), Stars: input.StarsAmount, Items: items,
		PayeeType: payee.Type, PayeeID: payee.ID, Payload: payload,
	}
	if !paid.Valid() {
		return nil, mediaInvalidErr()
	}
	return &domain.MessageMedia{Kind: domain.MessageMediaKindPaidMedia, PaidMedia: paid}, nil
}

// sendPaidMediaMessage sends a paid media post: the rest of
// messages.sendMedia (replay, rate limit, peer access) already ran.
func (r *Router) sendPaidMediaMessage(ctx context.Context, userID int64, peer domain.Peer, req *tg.MessagesSendMediaRequest, input *tg.InputMediaPaidMedia, entities []tg.MessageEntityClass, fingerprint []byte, preflighted bool) (tg.UpdatesClass, error) {
	media, err := r.buildPaidMedia(ctx, userID, peer, input)
	if err != nil {
		return nil, err
	}
	var replyMarkup *domain.MessageReplyMarkup
	if req.ReplyMarkup != nil {
		replyMarkup, err = domainOutgoingReplyMarkupForSender(req.ReplyMarkup, r.userIsBot(ctx, userID))
		if err != nil {
			return nil, replyMarkupErr(err)
		}
		if err := r.validateReplyMarkupForPeer(ctx, userID, peer, replyMarkup); err != nil {
			return nil, err
		}
	}
	send := outgoingSend{
		randomID:               req.RandomID,
		idempotencyFingerprint: fingerprint,
		idempotencyPreflighted: preflighted,
		message:                req.Message,
		entities:               entities,
		media:                  media,
		silent:                 req.Silent,
		noforwards:             req.Noforwards,
		replyToInput:           req.ReplyTo,
		sendAsInput:            req.SendAs,
		clearDraft:             req.ClearDraft,
		replyMarkup:            replyMarkup,
		allowPaidStars:         req.AllowPaidStars,
	}
	var updates tg.UpdatesClass
	if req.ScheduleDate != 0 && !scheduleDateIsImmediate(req.ScheduleDate, int(r.clock.Now().Unix())) {
		updates, err = r.scheduleOutgoing(ctx, userID, peer, send, req.ScheduleDate, req.ScheduleRepeatPeriod)
	} else {
		updates, _, err = r.sendOutgoing(ctx, userID, peer, send)
	}
	if err != nil {
		return nil, err
	}
	// The sender may see what it just posted: it is the paid bot or an admin
	// of the paid channel.
	unlockPaidMediaEcho(updates, media)
	return updates, nil
}

// unlockPaidMediaEcho replaces the locked paid media of the sender's own
// echo with the unlocked one.
func unlockPaidMediaEcho(updates tg.UpdatesClass, media *domain.MessageMedia) {
	box, ok := updates.(*tg.Updates)
	if !ok || box == nil {
		return
	}
	unlocked := tgMessageMedia(domain.WithPaidMediaUnlocked(media))
	for _, update := range box.Updates {
		var msg tg.MessageClass
		switch u := update.(type) {
		case *tg.UpdateNewMessage:
			msg = u.Message
		case *tg.UpdateNewChannelMessage:
			msg = u.Message
		case *tg.UpdateNewScheduledMessage:
			msg = u.Message
		}
		if m, ok := msg.(*tg.Message); ok {
			if _, isPaid := m.Media.(*tg.MessageMediaPaidMedia); isPaid {
				m.Media = unlocked
			}
		}
	}
}
