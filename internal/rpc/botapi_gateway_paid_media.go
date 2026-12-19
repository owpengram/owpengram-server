package rpc

import (
	"context"
	"errors"
	"unicode/utf8"

	"telesrv/internal/domain"
)

// wave3-paidmedia: Bot API sendPaidMedia and paid media in the bot's
// transaction list.

// BotAPISendPaidMedia implements sendPaidMedia. To a broadcast channel the
// bot posts in, the channel is paid; to a private chat, the bot itself.
func (r *Router) BotAPISendPaidMedia(ctx context.Context, botID, chatID int64, input domain.BotAPIPaidMediaInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if r == nil || botID == 0 || r.deps.Files == nil {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if input.StarCount <= 0 || input.StarCount > domain.PaidMediaMaxStars {
		return domain.Message{}, errors.New("STARS_AMOUNT_INVALID")
	}
	if len(input.Items) == 0 || len(input.Items) > domain.PaidMediaMaxItems {
		return domain.Message{}, errors.New("MEDIA_INVALID")
	}
	if len(input.Payload) > domain.PaidMediaMaxPayload {
		return domain.Message{}, errors.New("PAYLOAD_INVALID")
	}
	if utf8.RuneCountInString(input.Caption) > domain.BotCaptionLengthLimit() {
		return domain.Message{}, errors.New("MEDIA_CAPTION_TOO_LONG")
	}
	payee := domain.Peer{Type: domain.PeerTypeUser, ID: botID}
	switch peer.Type {
	case domain.PeerTypeChannel:
		if r.deps.Channels == nil {
			return domain.Message{}, errors.New("CHAT_ID_INVALID")
		}
		view, err := r.deps.Channels.GetChannel(ctx, botID, peer.ID)
		if err != nil {
			if mapped, ok := r.botAPIChannelAccessErr(ctx, peer.ID, err); ok {
				return domain.Message{}, mapped
			}
			return domain.Message{}, errors.New("CHAT_ID_INVALID")
		}
		if !view.Channel.Broadcast || view.Channel.Megagroup {
			// Telegram: paid media goes to channels and private chats only.
			return domain.Message{}, errors.New("MEDIA_INVALID")
		}
		if !canManageChannelStars(view) {
			return domain.Message{}, errors.New("CHAT_ADMIN_REQUIRED")
		}
		payee = peer
	case domain.PeerTypeUser:
		if r.deps.Messages != nil {
			if err := r.botAPICheckPrivateRecipient(ctx, botID, peer.ID); err != nil {
				return domain.Message{}, err
			}
		}
	default:
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	items := make([]domain.MessageMedia, 0, len(input.Items))
	for _, item := range input.Items {
		switch item.Kind {
		case "photo", "video", "live_photo":
		default:
			return domain.Message{}, errors.New("MEDIA_INVALID")
		}
		media, err := r.botAPIFileMedia(ctx, botID, item.Kind, item.File, item.Secondary)
		if err != nil {
			return domain.Message{}, err
		}
		media.Spoiler = false
		if !domain.PaidMediaItemAllowed(media) {
			return domain.Message{}, errors.New("MEDIA_INVALID")
		}
		items = append(items, *media)
	}
	paid := &domain.MessagePaidMedia{
		ID: randomNonZeroInt64(), Stars: input.StarCount, Items: items,
		PayeeType: payee.Type, PayeeID: payee.ID, Payload: input.Payload,
	}
	if !paid.Valid() {
		return domain.Message{}, errors.New("MEDIA_INVALID")
	}
	media := &domain.MessageMedia{
		Kind: domain.MessageMediaKindPaidMedia, PaidMedia: paid,
		InvertMedia: input.InvertMedia && input.Caption != "",
	}
	return r.botAPISendBuiltMedia(ctx, botID, chatID, media, input.Caption, input.Entities, replyMarkup, opts)
}

// attachPaidMediaToLedger gives each paid media sale of a bot's wallet the
// media it sold (Bot API TransactionPartnerUser.paid_media).
func (r *Router) attachPaidMediaToLedger(ctx context.Context, entries []domain.BotStarsLedgerEntry) {
	purchases := r.paidMediaStore()
	if purchases == nil {
		return
	}
	var charges []string
	for _, entry := range entries {
		if entry.Reason == domain.StarsReasonPaidMedia && entry.ChargeID != "" {
			charges = append(charges, entry.ChargeID)
		}
	}
	if len(charges) == 0 {
		return
	}
	sold, err := purchases.PaidMediaByCharges(ctx, charges)
	if err != nil {
		return
	}
	for i := range entries {
		if entries[i].Reason != domain.StarsReasonPaidMedia {
			continue
		}
		if media, ok := sold[entries[i].ChargeID]; ok {
			copied := media
			entries[i].PaidMedia = &copied
		}
	}
}
