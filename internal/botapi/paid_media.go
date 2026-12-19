package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// wave3-paidmedia: Bot API sendPaidMedia, Message.paid_media (PaidMediaInfo),
// Update.purchased_paid_media and paid media in getStarTransactions.

// PaidMediaGatewayService sends paid media. Optional surface.
type PaidMediaGatewayService interface {
	BotAPISendPaidMedia(ctx context.Context, botID, chatID int64, input domain.BotAPIPaidMediaInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error)
}

// dispatchPaidMedia handles this area's methods; false when method is not
// one of them.
func (h *handler) dispatchPaidMedia(w http.ResponseWriter, r *http.Request, botID int64, method string) bool {
	switch method {
	case "sendpaidmedia":
		h.sendPaidMedia(w, r, botID)
	default:
		return false
	}
	return true
}

// sendPaidMedia: 1-10 photos/videos behind a price of 1-25000 Stars, to a
// channel (the channel is paid) or a private chat (the bot is paid).
func (h *handler) sendPaidMedia(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(PaidMediaGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	values, files, chatID, ok := h.msgsSendPrelude(w, r, botID, true)
	if !ok {
		return
	}
	starCount, err := strconv.ParseInt(strings.TrimSpace(values["star_count"]), 10, 64)
	if err != nil || starCount <= 0 || starCount > domain.PaidMediaMaxStars {
		writeAPIError(w, http.StatusBadRequest, "STARS_AMOUNT_INVALID")
		return
	}
	items, errText := parseInputPaidMedia(values["media"], files)
	if errText != "" {
		writeAPIError(w, http.StatusBadRequest, errText)
		return
	}
	payload := values["payload"]
	if len(payload) > domain.PaidMediaMaxPayload {
		writeAPIError(w, http.StatusBadRequest, "PAYLOAD_INVALID")
		return
	}
	caption, entities, err := botAPIFormattedTextRaw(values["caption"], values["parse_mode"], values["caption_entities"], domain.BotCaptionLengthLimit(), false)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	markup, err := optionalReplyMarkup(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts, err := parseSendOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts.InvertMedia, opts.Spoiler, opts.LinkPreview = false, false, domain.BotAPILinkPreviewOptions{}
	msg, err := gateway.BotAPISendPaidMedia(r.Context(), botID, chatID, domain.BotAPIPaidMediaInput{
		StarCount: starCount, Items: items, Payload: payload, Caption: caption, Entities: entities,
		InvertMedia: apiBool(values["show_caption_above_media"]),
	}, markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

// parseInputPaidMedia reads the InputPaidMedia array with telegram-bot-api's
// error texts (Client.cpp get_input_paid_media).
func parseInputPaidMedia(raw string, files map[string]uploadedFile) ([]domain.BotAPIPaidMediaItem, string) {
	var rawItems []json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &rawItems); err != nil {
		return nil, "Can't parse input paid media JSON object"
	}
	if len(rawItems) == 0 || len(rawItems) > domain.PaidMediaMaxItems {
		return nil, "MEDIA_INVALID"
	}
	items := make([]domain.BotAPIPaidMediaItem, 0, len(rawItems))
	for _, rawItem := range rawItems {
		values, ok := jsonObjectValues(rawItem)
		if !ok {
			return nil, "Can't parse InputPaidMedia: expected an Object"
		}
		kind := strings.TrimSpace(values["type"])
		item := domain.BotAPIPaidMediaItem{Kind: kind}
		switch kind {
		case "photo", "video":
			file, ok := botAPIInputMediaFile(values, files)
			if !ok {
				return nil, "Can't parse InputPaidMedia: media not found"
			}
			item.File = file
		case "live_photo":
			photo, ok := botAPIFileInput(values["photo"], files, "", values)
			if !ok {
				return nil, "Can't parse InputPaidMedia: photo not found"
			}
			video, ok := botAPIInputMediaFile(values, files)
			if !ok {
				return nil, "Can't parse InputPaidMedia: media not found"
			}
			if video.RemoteURL != "" {
				// As sendLivePhoto: the video part can't be an HTTP URL.
				return nil, "FILE_ID_INVALID"
			}
			item.File, item.Secondary = photo, video
		default:
			return nil, `Can't parse InputPaidMedia: type "` + kind + `" is unsupported`
		}
		items = append(items, item)
	}
	return items, ""
}

// apiPaidMediaForBot unlocks the paid media of a message the bot itself
// sells: its own private message, or a post in the channel that is paid
// (bots in channels are admins).
func apiPaidMediaForBot(msg domain.Message) *domain.MessageMedia {
	paid := domain.PaidMediaOf(msg.Media)
	if paid == nil || paid.Unlocked {
		return msg.Media
	}
	switch {
	case paid.PayeeType == domain.PeerTypeUser && paid.PayeeID == msg.OwnerUserID && msg.OwnerUserID != 0,
		paid.PayeeType == domain.PeerTypeChannel && msg.Peer == paid.Payee():
		return domain.WithPaidMediaUnlocked(msg.Media)
	}
	return msg.Media
}

// apiPaidMediaInfo is Message.paid_media (PaidMediaInfo).
func apiPaidMediaInfo(paid *domain.MessagePaidMedia) map[string]any {
	if paid == nil || len(paid.Items) == 0 {
		return nil
	}
	return map[string]any{"paid_media": map[string]any{
		"star_count": paid.Stars,
		"paid_media": apiPaidMediaItems(paid),
	}}
}

// apiPaidMediaItems is the PaidMedia array: PaidMediaPhoto/Video/LivePhoto
// when the bot may see the media, PaidMediaPreview otherwise.
func apiPaidMediaItems(paid *domain.MessagePaidMedia) []map[string]any {
	out := make([]map[string]any, 0, len(paid.Items))
	for i := range paid.Items {
		item := &paid.Items[i]
		if paid.Unlocked && item.Kind != domain.MessageMediaKindPaidMedia {
			projected := apiMessageMedia(item, nil, nil)
			if live, ok := projected["live_photo"]; ok {
				out = append(out, map[string]any{"type": "live_photo", "live_photo": live})
				continue
			}
			if photo, ok := projected["photo"]; ok {
				out = append(out, map[string]any{"type": "photo", "photo": photo})
				continue
			}
			if video, ok := projected["video"]; ok {
				out = append(out, map[string]any{"type": "video", "video": video})
				continue
			}
		}
		out = append(out, apiPaidMediaPreview(item))
	}
	return out
}

// apiPaidMediaPreview is PaidMediaPreview: only the size and duration.
func apiPaidMediaPreview(item *domain.MessageMedia) map[string]any {
	out := map[string]any{"type": "preview"}
	var w, h, duration int
	switch {
	case item.Kind == domain.MessageMediaKindPhoto && item.Photo != nil:
		for _, size := range item.Photo.Sizes {
			if size.Kind != domain.PhotoSizeKindStripped && size.W*size.H > w*h {
				w, h = size.W, size.H
			}
		}
	case item.Kind == domain.MessageMediaKindDocument && item.Document != nil:
		for _, attr := range item.Document.Attributes {
			if attr.Kind == domain.DocAttrVideo {
				w, h, duration = attr.W, attr.H, int(attr.Duration+0.5)
				break
			}
		}
	}
	if w > 0 && h > 0 {
		out["width"], out["height"] = w, h
	}
	if duration > 0 {
		out["duration"] = duration
	}
	return out
}

// apiPaidMediaPurchased is Update.purchased_paid_media (PaidMediaPurchased).
func apiPaidMediaPurchased(event domain.BotAPIEvent, users map[int64]domain.User) map[string]any {
	return map[string]any{
		"from":               apiUser(apiKnownUser(users, event.ActorUserID)),
		"paid_media_payload": event.PaidMediaPurchased.Payload,
	}
}

// apiPaidMediaTransactionPartner fills TransactionPartnerUser for a paid
// media sale: transaction_type paid_media_payment with the media sold and
// its payload.
func apiPaidMediaTransactionPartner(partner map[string]any, entry domain.BotStarsLedgerEntry) {
	partner["transaction_type"] = "paid_media_payment"
	if entry.PaidMedia != nil {
		sold := *entry.PaidMedia
		sold.Unlocked = true // the seller sees what it sold
		partner["paid_media"] = apiPaidMediaItems(&sold)
	}
	if entry.Payload != "" {
		partner["paid_media_payload"] = entry.Payload
	}
}
