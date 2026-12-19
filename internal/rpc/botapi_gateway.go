package rpc

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// BotAPIAvailableGifts implements Bot API getAvailableGifts over the same
// catalog payments.getStarGifts serves. Sold-out/unreleased gifts are kept:
// remaining_count tells a bot "sold out" from "gone"; availability is
// enforced at purchase time. Ported from gramsrv a3036868.
func (r *Router) BotAPIAvailableGifts(ctx context.Context) ([]domain.StarGift, error) {
	if r == nil || r.deps.Gifts == nil {
		return nil, errors.New("STAR_GIFT_UNAVAILABLE")
	}
	return r.deps.Gifts.Catalog(ctx)
}

var botAPIAuthKeyID = [8]byte{'B', 'O', 'T', 'A', 'P', 'I', 0, 1}

const botAPIChannelChatIDBase int64 = 1000000000000

// BotAPISelf returns the authenticated bot as a domain user.
func (r *Router) BotAPISelf(ctx context.Context, botID int64) (domain.User, error) {
	if r == nil || r.deps.Users == nil || botID == 0 {
		return domain.User{}, errors.New("BOT_INVALID")
	}
	u, found, err := r.deps.Users.ByID(ctx, botID, botID)
	if err != nil {
		return domain.User{}, err
	}
	if !found || !u.Bot {
		return domain.User{}, errors.New("BOT_INVALID")
	}
	return u, nil
}

// BotAPIUpdates returns durable update_id based events projected for the HTTP
// Bot API. New deployments use the dedicated Bot API queue; the legacy
// user_update_events fallback is kept for tests that have not wired the queue.
func (r *Router) BotAPIUpdates(ctx context.Context, botID int64, offset int64) ([]domain.UpdateEvent, error) {
	if r == nil || botID == 0 {
		return nil, nil
	}
	if r.deps.BotAPIUpdates != nil {
		return r.botAPIQueuedUpdates(ctx, botID, offset)
	}
	if r.deps.Updates == nil {
		return nil, nil
	}
	fromPts := 0
	if offset > 0 {
		fromPts = int(offset - 1)
	} else if st, found, err := r.deps.Updates.ConfirmedState(ctx, botAPIAuthKeyID, botID); err != nil {
		return nil, err
	} else if found {
		fromPts = st.Pts
	}
	diff, err := r.deps.Updates.GetDifference(ctx, botAPIAuthKeyID, botID, domain.UpdateState{Pts: fromPts})
	if err != nil {
		return nil, err
	}
	if len(diff.Events) == 0 {
		return nil, nil
	}
	return r.enrichUpdateEvents(ctx, botID, diff.Events), nil
}

func (r *Router) BotAPISetAllowedUpdates(ctx context.Context, botID int64, allowed []domain.BotAPIUpdateKind) error {
	if r == nil || r.deps.BotAPIUpdates == nil || botID == 0 {
		return nil
	}
	return r.deps.BotAPIUpdates.SetBotAPIAllowedUpdates(ctx, botID, allowed)
}

func (r *Router) BotAPIDropPendingUpdates(ctx context.Context, botID int64) error {
	if r == nil || r.deps.BotAPIUpdates == nil || botID == 0 {
		return nil
	}
	return r.deps.BotAPIUpdates.DropPendingBotAPIUpdates(ctx, botID)
}

func (r *Router) BotAPIPendingUpdateCount(ctx context.Context, botID int64) (int, error) {
	if r == nil || r.deps.BotAPIUpdates == nil || botID == 0 {
		return 0, nil
	}
	return r.deps.BotAPIUpdates.PendingBotAPIUpdateCount(ctx, botID)
}

func (r *Router) AcquireBotAPIPollLease(ctx context.Context, botID int64, owner string, ttl time.Duration) (bool, error) {
	leases, ok := r.deps.BotAPIUpdates.(store.BotAPIPollLeaseStore)
	if !ok || botID <= 0 {
		return true, nil
	}
	return leases.AcquireBotAPIPollLease(ctx, botID, owner, ttl)
}

// TakeOverBotAPIPollLease gives the getUpdates lease to the newest request.
// Without a takeover-capable store it acquires the lease when it is free and
// otherwise leaves it to its current owner.
func (r *Router) TakeOverBotAPIPollLease(ctx context.Context, botID int64, owner string, ttl time.Duration) error {
	if takeover, ok := r.deps.BotAPIUpdates.(store.BotAPIPollLeaseTakeoverStore); ok && botID > 0 {
		return takeover.TakeOverBotAPIPollLease(ctx, botID, owner, ttl)
	}
	_, err := r.AcquireBotAPIPollLease(ctx, botID, owner, ttl)
	return err
}

// RenewBotAPIPollLease extends a getUpdates lease while owner still holds it.
func (r *Router) RenewBotAPIPollLease(ctx context.Context, botID int64, owner string, ttl time.Duration) (bool, error) {
	if takeover, ok := r.deps.BotAPIUpdates.(store.BotAPIPollLeaseTakeoverStore); ok && botID > 0 {
		return takeover.RenewBotAPIPollLease(ctx, botID, owner, ttl)
	}
	return r.AcquireBotAPIPollLease(ctx, botID, owner, ttl)
}

func (r *Router) ReleaseBotAPIPollLease(ctx context.Context, botID int64, owner string) error {
	leases, ok := r.deps.BotAPIUpdates.(store.BotAPIPollLeaseStore)
	if !ok || botID <= 0 {
		return nil
	}
	return leases.ReleaseBotAPIPollLease(ctx, botID, owner)
}

func (r *Router) BotAPISetWebhook(ctx context.Context, config domain.BotAPIWebhook, dropPending bool) error {
	webhooks, ok := r.deps.BotAPIUpdates.(store.BotAPIWebhookStore)
	if !ok {
		return errors.New("WEBHOOK_UNSUPPORTED")
	}
	return webhooks.SetBotAPIWebhook(ctx, config, dropPending)
}

func (r *Router) BotAPIDeleteWebhook(ctx context.Context, botID int64, dropPending bool) error {
	webhooks, ok := r.deps.BotAPIUpdates.(store.BotAPIWebhookStore)
	if !ok {
		return errors.New("WEBHOOK_UNSUPPORTED")
	}
	return webhooks.DeleteBotAPIWebhook(ctx, botID, dropPending)
}

func (r *Router) BotAPIWebhook(ctx context.Context, botID int64) (domain.BotAPIWebhook, bool, error) {
	webhooks, ok := r.deps.BotAPIUpdates.(store.BotAPIWebhookStore)
	if !ok {
		return domain.BotAPIWebhook{}, false, nil
	}
	return webhooks.BotAPIWebhook(ctx, botID)
}

func (r *Router) ListDueBotAPIWebhooks(ctx context.Context, limit int) ([]domain.BotAPIWebhook, error) {
	webhooks, ok := r.deps.BotAPIUpdates.(store.BotAPIWebhookStore)
	if !ok {
		return nil, nil
	}
	return webhooks.ListDueBotAPIWebhooks(ctx, limit)
}

func (r *Router) AcquireBotAPIWebhookLease(ctx context.Context, botID int64, owner string, ttl time.Duration) (bool, error) {
	webhooks, ok := r.deps.BotAPIUpdates.(store.BotAPIWebhookStore)
	if !ok {
		return false, nil
	}
	return webhooks.AcquireBotAPIWebhookLease(ctx, botID, owner, ttl)
}

func (r *Router) ReleaseBotAPIWebhookLease(ctx context.Context, botID int64, owner string) error {
	webhooks, ok := r.deps.BotAPIUpdates.(store.BotAPIWebhookStore)
	if !ok {
		return nil
	}
	return webhooks.ReleaseBotAPIWebhookLease(ctx, botID, owner)
}

func (r *Router) RecordBotAPIWebhookFailure(ctx context.Context, botID int64, owner string, nextAttempt time.Time, message string) error {
	webhooks, ok := r.deps.BotAPIUpdates.(store.BotAPIWebhookStore)
	if !ok {
		return nil
	}
	return webhooks.RecordBotAPIWebhookFailure(ctx, botID, owner, nextAttempt, message)
}

func (r *Router) RecordBotAPIWebhookSuccess(ctx context.Context, botID int64, owner string, nextAttempt time.Time) error {
	webhooks, ok := r.deps.BotAPIUpdates.(store.BotAPIWebhookStore)
	if !ok {
		return nil
	}
	return webhooks.RecordBotAPIWebhookSuccess(ctx, botID, owner, nextAttempt)
}

func (r *Router) ConfirmBotAPIWebhookDelivery(ctx context.Context, botID, updateID int64) error {
	if r == nil || r.deps.BotAPIUpdates == nil || botID <= 0 || updateID <= 0 {
		return nil
	}
	return r.deps.BotAPIUpdates.ConfirmBotAPIUpdates(ctx, botID, updateID)
}

// BotAPISendMessage sends a text message as a bot through the normal private
// or channel message state machine. Positive chat_id is a user private chat;
// -1000000000000-channel_id is a supergroup/channel chat. The link preview
// follows link_preview_options like messages.sendMessage follows no_webpage
// and invert_media.
func (r *Router) BotAPISendMessage(ctx context.Context, botID, chatID int64, text string, entities []domain.MessageEntity, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
		return domain.Message{}, replyMarkupErr(err)
	}
	if err := r.validateReplyMarkupForPeer(ctx, botID, peer, replyMarkup); err != nil {
		return domain.Message{}, err
	}
	if text == "" {
		return domain.Message{}, errors.New("MESSAGE_EMPTY")
	}
	if utf8.RuneCountInString(text) > domain.MaxMessageTextLength {
		return domain.Message{}, errors.New("MESSAGE_TOO_LONG")
	}
	// 服务端自动实体补全必须早于私聊/频道分流，两条写路径落同一份结果。
	entities = r.augmentBotAPIAutoEntities(text, entities)
	// Bots are not Premium: their custom emoji are dropped (premium_gating_emoji.go).
	var err error
	if entities, err = r.gateCustomEmojiDomainEntities(ctx, botID, peer, entities); err != nil {
		return domain.Message{}, err
	}
	return r.botAPIDeliver(ctx, botID, peer, botAPIOutgoing{
		text: text, entities: entities, media: r.botAPILinkPreviewMedia(ctx, text, entities, opts.LinkPreview),
	}, replyMarkup, opts)
}

// BotAPISendRichMessage sends one durable rich message through the same
// private/channel state machines as messages.sendMessage. The HTTP input is
// parsed into canonical PageBlocks before any message row, pts or outbox entry
// is written.
func (r *Router) BotAPISendRichMessage(ctx context.Context, botID, chatID int64, input domain.BotAPIRichMessageInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
		return domain.Message{}, replyMarkupErr(err)
	}
	if err := r.validateReplyMarkupForPeer(ctx, botID, peer, replyMarkup); err != nil {
		return domain.Message{}, err
	}
	if opts.EffectID != 0 && (peer.Type != domain.PeerTypeUser || r.messageEffectInvalid(ctx, opts.EffectID)) {
		return domain.Message{}, effectIDInvalidErr()
	}
	wire, err := tgInputRichMessageFromBotAPI(input)
	if err != nil {
		return domain.Message{}, err
	}
	richMessage, err := r.domainRichMessageFromInput(ctx, wire)
	if err != nil {
		return domain.Message{}, err
	}
	if richMessage.IsZero() {
		return domain.Message{}, richMessageInvalidErr()
	}
	return r.botAPIDeliver(ctx, botID, peer, botAPIOutgoing{rich: richMessage}, replyMarkup, opts)
}

// BotAPISendMedia sends one Bot API media message (sendPhoto, sendDocument,
// sendAudio, sendVideo, sendAnimation, sendVoice, sendVideoNote, sendSticker,
// sendLivePhoto, and the request-described sendLocation / sendVenue /
// sendContact) through the same files service and private/channel message
// state machines used by MTProto sendMedia.
func (r *Router) BotAPISendMedia(ctx context.Context, botID, chatID int64, input domain.BotAPISendMediaInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if r == nil || botID == 0 || (input.DirectMedia == nil && r.deps.Files == nil) {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
		return domain.Message{}, replyMarkupErr(err)
	}
	if err := r.validateReplyMarkupForPeer(ctx, botID, peer, replyMarkup); err != nil {
		return domain.Message{}, err
	}
	caption := input.Caption
	if utf8.RuneCountInString(caption) > domain.MaxMessageTextLength {
		return domain.Message{}, errors.New("MESSAGE_TOO_LONG")
	}
	// caption 与正文同口径：/buy 等命令、@mention、裸域名都要有服务端实体才蓝显。
	entities := r.augmentBotAPIAutoEntities(caption, input.Entities)
	entities, err := r.gateCustomEmojiDomainEntities(ctx, botID, peer, entities)
	if err != nil {
		return domain.Message{}, err
	}
	// Refuse a private recipient before fetching or storing any media.
	if peer.Type == domain.PeerTypeUser && r.deps.Messages != nil {
		if err := r.botAPICheckPrivateRecipient(ctx, botID, peer.ID); err != nil {
			return domain.Message{}, err
		}
	}
	var media *domain.MessageMedia
	if input.DirectMedia != nil {
		media = botAPIDirectMedia(*input.DirectMedia)
		if media == nil {
			return domain.Message{}, errors.New("MEDIA_INVALID")
		}
	} else {
		media, err = r.botAPIFileMedia(ctx, botID, input.Kind, input.File, input.SecondaryFile)
		if err != nil {
			return domain.Message{}, err
		}
	}
	switch input.Kind {
	case "photo", "live_photo", "video", "animation":
		// has_spoiler and show_caption_above_media exist only for these.
		media.Spoiler = opts.Spoiler
		media.InvertMedia = opts.InvertMedia && caption != ""
	}
	return r.botAPIDeliver(ctx, botID, peer, botAPIOutgoing{text: caption, entities: entities, media: media}, replyMarkup, opts)
}

// botAPIDirectMedia copies request-described media (location, live
// location, venue, contact) and gives its geo point the access hash MTProto
// clients expect, as messages.sendMedia does.
func botAPIDirectMedia(in domain.MessageMedia) *domain.MessageMedia {
	media := in
	switch media.Kind {
	case domain.MessageMediaKindGeo:
		if media.Geo == nil {
			return nil
		}
		geo := *media.Geo
		media.Geo = &geo
		if geo.AccessHash == 0 {
			media.Geo.AccessHash, _ = randomGeoAccessHash()
		}
	case domain.MessageMediaKindGeoLive:
		if media.GeoLive == nil {
			return nil
		}
		live := *media.GeoLive
		media.GeoLive = &live
		if live.Geo.AccessHash == 0 {
			media.GeoLive.Geo.AccessHash, _ = randomGeoAccessHash()
		}
	case domain.MessageMediaKindVenue:
		if media.Venue == nil {
			return nil
		}
		venue := *media.Venue
		media.Venue = &venue
		if venue.Geo.AccessHash == 0 {
			media.Venue.Geo.AccessHash, _ = randomGeoAccessHash()
		}
	case domain.MessageMediaKindContact:
		if media.Contact == nil {
			return nil
		}
		contact := *media.Contact
		media.Contact = &contact
	default:
		return nil
	}
	return &media
}

func (r *Router) BotAPISendEphemeral(ctx context.Context, input domain.BotAPIEphemeralSendInput) (domain.EphemeralMessage, error) {
	if r == nil || r.deps.Ephemeral == nil || input.BotUserID <= 0 || input.ReceiverUserID <= 0 {
		return domain.EphemeralMessage{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(input.ChatID)
	if !ok || peer.Type != domain.PeerTypeChannel {
		return domain.EphemeralMessage{}, errors.New("CHAT_ID_INVALID")
	}
	if err := domain.ValidateReplyMarkup(input.ReplyMarkup); err != nil {
		return domain.EphemeralMessage{}, replyMarkupErr(err)
	}
	if err := r.validateReplyMarkupForPeer(ctx, input.BotUserID, peer, input.ReplyMarkup); err != nil {
		return domain.EphemeralMessage{}, err
	}
	baseContent := domain.EphemeralContent{
		Message:     input.Text,
		Entities:    r.augmentBotAPIAutoEntities(input.Text, append([]domain.MessageEntity(nil), input.Entities...)),
		ReplyMarkup: input.ReplyMarkup,
	}
	if !utf8.ValidString(baseContent.Message) || utf8.RuneCountInString(baseContent.Message) > domain.MaxMessageTextLength || len(baseContent.Entities) > domain.MaxMessageEntityCount ||
		!validEphemeralEntityBounds(baseContent.Message, baseContent.Entities) {
		return domain.EphemeralMessage{}, errors.New("ENTITY_BOUNDS_INVALID")
	}
	message, _, err := r.deps.Ephemeral.SendFromBotLazy(ctx, domain.SendBotEphemeralRequest{
		BotUserID: input.BotUserID, ReceiverUserID: input.ReceiverUserID, Peer: peer,
		TopMessageID: input.TopMessageID, ReplyToEphemeralID: input.ReplyToEphemeralID,
		ActionMessageID: input.ReplyToEphemeralID, CallbackQueryID: input.CallbackQueryID,
	}, func(buildCtx context.Context) (domain.EphemeralContent, error) {
		content := baseContent
		if input.DirectMedia != nil {
			content.Media = input.DirectMedia
			if content.Media.Geo != nil && content.Media.Geo.AccessHash == 0 {
				content.Media.Geo.AccessHash, _ = randomGeoAccessHash()
			}
			if content.Media.Venue != nil && content.Media.Venue.Geo.AccessHash == 0 {
				content.Media.Venue.Geo.AccessHash, _ = randomGeoAccessHash()
			}
		} else if input.Kind != "message" {
			media, err := r.botAPIFileMedia(buildCtx, input.BotUserID, input.Kind, input.File, input.SecondaryFile)
			if err != nil {
				return domain.EphemeralContent{}, err
			}
			content.Media = media
		}
		return content, nil
	})
	if err != nil {
		return domain.EphemeralMessage{}, ephemeralBotAPIError(err)
	}
	r.publishEphemeralPush(ctx, store.EphemeralPush{
		Kind: store.EphemeralPushNew, TargetUserID: message.ReceiverUserID,
		TargetBusinessAuthKey: message.OriginDevice.BusinessAuthKeyID, Message: message,
	})
	return message, nil
}

func (r *Router) BotAPIEditEphemeral(ctx context.Context, input domain.BotAPIEphemeralEditInput) (bool, error) {
	if r == nil || r.deps.Ephemeral == nil || input.BotUserID <= 0 || input.ReceiverUserID <= 0 || input.MessageID <= 0 {
		return false, errors.New("MESSAGE_ID_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(input.ChatID)
	if !ok || peer.Type != domain.PeerTypeChannel {
		return false, errors.New("CHAT_ID_INVALID")
	}
	fields := input.Fields
	if fields.SetReplyMarkup {
		if err := domain.ValidateReplyMarkup(fields.ReplyMarkup); err != nil {
			return false, replyMarkupErr(err)
		}
		if err := r.validateReplyMarkupForPeer(ctx, input.BotUserID, peer, fields.ReplyMarkup); err != nil {
			return false, err
		}
	}
	if fields.SetMessage {
		fields.Entities = r.augmentBotAPIAutoEntities(fields.Message, fields.Entities)
	}
	if fields.SetMessage && (!utf8.ValidString(fields.Message) || !validEphemeralEntityBounds(fields.Message, fields.Entities) || utf8.RuneCountInString(fields.Message) > domain.MaxMessageTextLength) {
		return false, errors.New("ENTITY_BOUNDS_INVALID")
	}
	message, err := r.deps.Ephemeral.EditFieldsFromBotLazy(ctx, input.BotUserID, input.ReceiverUserID, peer, input.MessageID, input.Mode, func(buildCtx context.Context) (domain.EditEphemeralFields, error) {
		built := fields
		if input.MediaKind != "" {
			media, err := r.botAPIFileMedia(buildCtx, input.BotUserID, input.MediaKind, input.File, input.SecondaryFile)
			if err != nil {
				return domain.EditEphemeralFields{}, err
			}
			built.SetMedia = true
			built.Media = media
		}
		return built, nil
	})
	if err != nil {
		return false, ephemeralBotAPIError(err)
	}
	r.publishEphemeralPush(ctx, store.EphemeralPush{
		Kind: store.EphemeralPushEdit, TargetUserID: message.ReceiverUserID,
		TargetBusinessAuthKey: message.OriginDevice.BusinessAuthKeyID, Message: message,
	})
	return true, nil
}

func (r *Router) BotAPIDeleteEphemeral(ctx context.Context, botUserID, chatID, receiverUserID int64, messageID int) (bool, error) {
	peer, ok := botAPIPeerFromChatID(chatID)
	if r == nil || r.deps.Ephemeral == nil || !ok || peer.Type != domain.PeerTypeChannel {
		return false, errors.New("CHAT_ID_INVALID")
	}
	message, deleted, err := r.deps.Ephemeral.Delete(ctx, botUserID, receiverUserID, peer, messageID)
	if err != nil {
		return false, ephemeralBotAPIError(err)
	}
	if deleted {
		r.publishEphemeralPush(ctx, store.EphemeralPush{
			Kind: store.EphemeralPushDelete, TargetUserID: receiverUserID,
			TargetBusinessAuthKey: message.OriginDevice.BusinessAuthKeyID, Message: message,
		})
	}
	return true, nil
}

func ephemeralBotAPIError(err error) error {
	switch {
	case errors.Is(err, domain.ErrEphemeralNotFound), errors.Is(err, domain.ErrEphemeralExpired), errors.Is(err, domain.ErrEphemeralDeleted):
		return errors.New("EPHEMERAL_MESSAGE_ID_INVALID")
	case errors.Is(err, domain.ErrEphemeralReplyExpired):
		return errors.New("EPHEMERAL_ACTION_EXPIRED")
	case errors.Is(err, domain.ErrEphemeralPeerInvalid):
		return errors.New("CHAT_ID_INVALID")
	case errors.Is(err, domain.ErrEphemeralReceiverInvalid):
		return errors.New("USER_ID_INVALID")
	case errors.Is(err, domain.ErrEphemeralForbidden), errors.Is(err, domain.ErrEphemeralDeviceMismatch):
		return errors.New("CHAT_WRITE_FORBIDDEN")
	case errors.Is(err, domain.ErrEphemeralVersionConflict):
		return errors.New("MESSAGE_NOT_MODIFIED")
	default:
		return err
	}
}

// botAPIFileMedia builds the media of a Bot API file send (ordinary or
// ephemeral): photos through the photo pipeline, everything else as a
// document with the attributes of its kind.
func (r *Router) botAPIFileMedia(ctx context.Context, botID int64, kind string, file, secondary domain.BotAPIFileInput) (*domain.MessageMedia, error) {
	if kind == "live_photo" {
		photo, err := r.botAPIMedia(ctx, botID, "photo", file.LocationKey, file.RemoteURL, file.FileName, file.MimeType, file.Bytes)
		if err != nil {
			return nil, err
		}
		video, err := r.botAPIDocumentMedia(ctx, botID, "video", secondary)
		if err != nil {
			return nil, err
		}
		photo.LivePhotoVideo = video.Document
		return photo, nil
	}
	if kind == "photo" {
		return r.botAPIMedia(ctx, botID, kind, file.LocationKey, file.RemoteURL, file.FileName, file.MimeType, file.Bytes)
	}
	return r.botAPIDocumentMedia(ctx, botID, kind, file)
}

func (r *Router) botAPIDocumentMedia(ctx context.Context, botID int64, kind string, file domain.BotAPIFileInput) (*domain.MessageMedia, error) {
	ctx = domain.WithContentUploader(ctx, botID)
	if r.deps.Files == nil {
		return nil, errors.New("MEDIA_INVALID")
	}
	file = botAPIProbeUpload(kind, file)
	attrs, forceFile, ok := botAPIDocumentKindAttributes(kind, file)
	if !ok {
		return nil, errors.New("MEDIA_INVALID")
	}
	var document domain.Document
	var err error
	switch {
	case len(file.Bytes) > 0:
		// The official Bot API sends videos through TDLib, which always sets
		// nosound_video, so a silent sendVideo stays a video; sendAnimation
		// already carries the animated attribute.
		document, err = r.deps.Files.CreateDocumentFromBytes(ctx, file.Bytes, domain.DocumentSpec{
			MimeType: file.MimeType, Attributes: attrs, ForceFile: forceFile, NosoundVideo: kind == "video",
			ThumbBytes: botAPIDocumentThumbnail(kind, file),
		})
	case file.RemoteURL != "":
		document, err = r.deps.Files.CreateDocumentFromURL(ctx, file.RemoteURL)
		document.Attributes = mergeDocumentAttributes(document.Attributes, attrs)
	case file.LocationKey != "":
		id, valid := botAPIDocumentID(file.LocationKey)
		if !valid {
			return nil, errors.New("FILE_ID_INVALID")
		}
		var found bool
		document, found, err = r.deps.Files.GetDocument(ctx, id)
		if err == nil && !found {
			err = errors.New("FILE_ID_INVALID")
		}
	default:
		err = errors.New("FILE_ID_INVALID")
	}
	if err != nil {
		return nil, botAPIMediaErr(err)
	}
	if !botAPIDocumentMatchesKind(document, kind) {
		return nil, errors.New("MEDIA_INVALID")
	}
	media := messageMediaFromDocument(document, false, 0)
	if err := r.botAPIApplyVideoCover(ctx, botID, kind, file, media); err != nil {
		return nil, err
	}
	return media, nil
}

func botAPIDocumentKindAttributes(kind string, file domain.BotAPIFileInput) ([]domain.DocumentAttribute, bool, bool) {
	filename := botAPIDocumentAttributes(file.FileName)
	w, h, duration := file.Width, file.Height, file.Duration
	if w <= 0 {
		w = 1
	}
	if h <= 0 {
		h = 1
	}
	if duration <= 0 {
		duration = 1
	}
	switch kind {
	case "document":
		return filename, true, true
	case "animation":
		return append(filename,
			domain.DocumentAttribute{Kind: domain.DocAttrAnimated},
			domain.DocumentAttribute{Kind: domain.DocAttrVideo, W: w, H: h, Duration: float64(duration), NoSound: true}), false, true
	case "audio":
		return append(filename, domain.DocumentAttribute{Kind: domain.DocAttrAudio, AudioDuration: duration, Title: file.Title, Performer: file.Performer}), false, true
	case "sticker":
		return append(filename, domain.DocumentAttribute{Kind: domain.DocAttrSticker, W: w, H: h, Alt: file.Emoji}), false, true
	case "video":
		// supports_streaming: the server default is streamable; an explicit
		// false from the bot is kept, as MTProto keeps the client's flag.
		streaming := !file.SupportsStreamingSet || file.SupportsStreaming
		return append(filename, domain.DocumentAttribute{Kind: domain.DocAttrVideo, W: w, H: h, Duration: float64(duration), SupportsStreaming: streaming}), false, true
	case "video_note":
		return append(filename, domain.DocumentAttribute{Kind: domain.DocAttrVideo, W: w, H: h, Duration: float64(duration), RoundMessage: true, SupportsStreaming: true}), false, true
	case "voice":
		return append(filename, domain.DocumentAttribute{Kind: domain.DocAttrAudio, AudioDuration: duration, Voice: true}), false, true
	default:
		return nil, false, false
	}
}

func mergeDocumentAttributes(base, additional []domain.DocumentAttribute) []domain.DocumentAttribute {
	out := append([]domain.DocumentAttribute(nil), base...)
	seen := make(map[domain.DocumentAttributeKind]struct{}, len(base)+len(additional))
	for _, attribute := range base {
		seen[attribute.Kind] = struct{}{}
	}
	for _, attribute := range additional {
		if _, exists := seen[attribute.Kind]; exists {
			continue
		}
		seen[attribute.Kind] = struct{}{}
		out = append(out, attribute)
	}
	return out
}

func botAPIDocumentMatchesKind(document domain.Document, kind string) bool {
	has := func(target domain.DocumentAttributeKind, predicate func(domain.DocumentAttribute) bool) bool {
		for _, attribute := range document.Attributes {
			if attribute.Kind == target && (predicate == nil || predicate(attribute)) {
				return true
			}
		}
		return false
	}
	switch kind {
	case "document":
		return document.ID > 0
	case "animation":
		return has(domain.DocAttrAnimated, nil)
	case "audio":
		return has(domain.DocAttrAudio, func(a domain.DocumentAttribute) bool { return !a.Voice })
	case "sticker":
		return document.IsSticker()
	case "video":
		return has(domain.DocAttrVideo, func(a domain.DocumentAttribute) bool { return !a.RoundMessage })
	case "video_note":
		return has(domain.DocAttrVideo, func(a domain.DocumentAttribute) bool { return a.RoundMessage })
	case "voice":
		return has(domain.DocAttrAudio, func(a domain.DocumentAttribute) bool { return a.Voice })
	default:
		return false
	}
}

func botAPIPeerFromChatID(chatID int64) (domain.Peer, bool) {
	switch {
	case chatID > 0:
		return domain.Peer{Type: domain.PeerTypeUser, ID: chatID}, true
	case chatID < -botAPIChannelChatIDBase:
		channelID := -botAPIChannelChatIDBase - chatID
		if channelID > 0 {
			return domain.Peer{Type: domain.PeerTypeChannel, ID: channelID}, true
		}
	}
	return domain.Peer{}, false
}

func (r *Router) botAPISendChannelMessage(ctx context.Context, botID, channelID int64, text string, entities []domain.MessageEntity, media *domain.MessageMedia, richMessage *domain.MessageRichMessage, replyMarkup *domain.MessageReplyMarkup, silent, noForwards bool, reply *domain.MessageReply) (domain.Message, error) {
	return r.botAPISendChannelOutgoing(ctx, botID, channelID, botAPIOutgoing{text: text, entities: entities, media: media, rich: richMessage}, replyMarkup, silent, noForwards, reply)
}

func (r *Router) botAPISendChannelOutgoing(ctx context.Context, botID, channelID int64, out botAPIOutgoing, replyMarkup *domain.MessageReplyMarkup, silent, noForwards bool, reply *domain.MessageReply) (domain.Message, error) {
	if r.deps.Channels == nil {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	mentionUserIDs := r.mentionUserIDsFromDomain(ctx, botID, out.text, out.entities)
	res, err := r.deps.Channels.SendMessage(ctx, botID, domain.SendChannelMessageRequest{
		UserID:              botID,
		ChannelID:           channelID,
		RandomID:            randomNonZeroInt64(),
		Message:             out.text,
		Entities:            append([]domain.MessageEntity(nil), out.entities...),
		Media:               out.media,
		RichMessage:         out.rich,
		Forward:             out.forward,
		GroupedID:           out.groupedID,
		MentionUserIDs:      mentionUserIDs,
		SkipRecipientLookup: true,
		PostAuthor:          r.channelPostAuthorName(ctx, botID),
		Silent:              silent,
		NoForwards:          noForwards,
		ReplyTo:             reply,
		ReplyMarkup:         replyMarkup,
		Date:                int(time.Now().Unix()),
	})
	if err != nil {
		if mapped, ok := r.botAPIChannelAccessErr(ctx, channelID, err); ok {
			return domain.Message{}, mapped
		}
		return domain.Message{}, botAPIChannelSendErr(err)
	}
	if !res.Duplicate {
		r.enqueueChannelMessageFanout(ctx, botID, res, nil)
		r.pushChannelDiscussionUpdate(ctx, botID, res.Discussion)
		r.maybeEnqueueWebPageResolve(botID, domain.Peer{Type: domain.PeerTypeChannel, ID: channelID}, res.Message.ID, res.Message.Media)
	}
	return botAPIMessageFromChannel(botID, res.Message), nil
}

func botAPIMessageFromChannel(botID int64, msg domain.ChannelMessage) domain.Message {
	from := botAPIChannelMessageSender(msg)
	return domain.Message{
		ID:          msg.ID,
		RandomID:    msg.RandomID,
		OwnerUserID: botID,
		Peer:        domain.Peer{Type: domain.PeerTypeChannel, ID: msg.ChannelID},
		From:        from,
		Date:        msg.Date,
		EditDate:    msg.EditDate,
		Out:         msg.SenderUserID == botID,
		Silent:      msg.Silent,
		NoForwards:  msg.NoForwards,
		Body:        msg.Body,
		Entities:    append([]domain.MessageEntity(nil), msg.Entities...),
		ReplyTo:     msg.ReplyTo,
		Forward:     msg.Forward,
		Reactions:   msg.Reactions,
		Pts:         msg.Pts,
		TTLPeriod:   msg.TTLPeriod,
		ExpiresAt:   msg.ExpiresAt,
		Media:       msg.Media,
		MediaUnread: msg.MediaUnread,
		ViaBotID:    msg.ViaBotID,
		GroupedID:   msg.GroupedID,
		ReplyMarkup: msg.ReplyMarkup,
		RichMessage: msg.RichMessage,
		Pinned:      msg.Pinned,
		PostAuthor:  msg.PostAuthor,
		// wave2-updates: service actions reach the bot as Message fields.
		ChannelAction: msg.Action,
		// wave4-content: direct messages topic and suggested post state.
		SavedPeer:     msg.SavedPeer,
		SuggestedPost: msg.SuggestedPost,
		// wave5-guest: who called the guest bot that posted it.
		GuestCallerUserID: msg.GuestBotCaller(),
	}
}

func botAPIChannelSendErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrChannelInvalid),
		errors.Is(err, domain.ErrChannelPrivate),
		errors.Is(err, domain.ErrChannelUserBanned):
		return errors.New("CHAT_ID_INVALID")
	case errors.Is(err, domain.ErrChannelWriteForbidden):
		return errors.New("CHAT_WRITE_FORBIDDEN")
	case errors.Is(err, domain.ErrForumTopicClosed): // wave4-misc
		return domain.ErrForumTopicClosed
	case errors.Is(err, domain.ErrChannelAdminRequired):
		return errors.New("CHAT_ADMIN_REQUIRED")
	case errors.Is(err, domain.ErrReplyMessageIDInvalid):
		return errors.New("REPLY_MESSAGE_ID_INVALID")
	default:
		return channelInvalidErr(err)
	}
}

// botAPIMedia builds photo media from an upload, a URL or a photo file_id;
// every other kind is a document (botAPIDocumentMedia).
func (r *Router) botAPIMedia(ctx context.Context, botID int64, kind, locationKey, remoteURL, fileName, mimeType string, fileBytes []byte) (*domain.MessageMedia, error) {
	ctx = domain.WithContentUploader(ctx, botID)
	switch kind {
	case "photo":
		var photo domain.Photo
		var err error
		switch {
		case len(fileBytes) > 0:
			photo, err = r.deps.Files.CreatePhotoFromBytes(ctx, fileBytes)
		case remoteURL != "":
			photo, err = r.deps.Files.CreatePhotoFromURL(ctx, remoteURL)
		case locationKey != "":
			id, ok := botAPIPhotoID(locationKey)
			if !ok {
				return nil, errors.New("FILE_ID_INVALID")
			}
			var found bool
			photo, found, err = r.deps.Files.GetPhoto(ctx, id)
			if err == nil && !found {
				err = errors.New("FILE_ID_INVALID")
			}
		default:
			err = errors.New("FILE_ID_INVALID")
		}
		if err != nil {
			return nil, botAPIMediaErr(err)
		}
		return &domain.MessageMedia{Kind: domain.MessageMediaKindPhoto, Photo: &photo}, nil
	default:
		return nil, errors.New("MEDIA_INVALID")
	}
}

func botAPIPhotoID(locationKey string) (int64, bool) {
	if !strings.HasPrefix(locationKey, "photo:") {
		return 0, false
	}
	rest := strings.TrimPrefix(locationKey, "photo:")
	idText, _, ok := strings.Cut(rest, ":")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(idText, 10, 64)
	return id, err == nil && id > 0
}

func botAPIDocumentID(locationKey string) (int64, bool) {
	if !strings.HasPrefix(locationKey, "doc:") {
		return 0, false
	}
	rest := strings.TrimPrefix(locationKey, "doc:")
	idText, _, _ := strings.Cut(rest, ":")
	id, err := strconv.ParseInt(idText, 10, 64)
	return id, err == nil && id > 0
}

func botAPIDocumentAttributes(fileName string) []domain.DocumentAttribute {
	fileName = strings.TrimSpace(fileName)
	if fileName == "" {
		return nil
	}
	return []domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: fileName}}
}

func botAPIMediaErr(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(strings.ToUpper(err.Error()), "FILE_ID_INVALID") {
		return err
	}
	return errors.New("MEDIA_INVALID")
}

// BotAPIEditMessageText edits a bot-owned text message through the normal
// durable edit state machine. Positive chat_id is a private user chat,
// -1000000000000-channel_id a supergroup or channel (the same channel edit
// path as the rich and caption edits).
func (r *Router) BotAPIEditMessageText(ctx context.Context, botID, chatID int64, messageID int, text string, entities []domain.MessageEntity, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup, disableWebPagePreview bool) (domain.Message, error) {
	if conn, ok := domain.BotAPIBusinessConnectionFrom(ctx); ok { // wave4-business
		return r.businessEditText(ctx, botID, conn, chatID, messageID, text, entities, setReplyMarkup, replyMarkup)
	}
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	if text == "" {
		return domain.Message{}, errors.New("MESSAGE_EMPTY")
	}
	if utf8.RuneCountInString(text) > domain.MaxMessageTextLength {
		return domain.Message{}, errors.New("MESSAGE_TOO_LONG")
	}
	if setReplyMarkup {
		if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
			return domain.Message{}, replyMarkupErr(err)
		}
		if err := r.validateReplyMarkupForPeer(ctx, botID, peer, replyMarkup); err != nil {
			return domain.Message{}, err
		}
	}
	entities = r.augmentBotAPIAutoEntities(text, entities)
	entities, err := r.gateCustomEmojiDomainEntities(ctx, botID, peer, entities)
	if err != nil {
		return domain.Message{}, err
	}
	if peer.Type == domain.PeerTypeChannel {
		return r.botAPIEditChannelMessageText(ctx, botID, peer.ID, messageID, text, entities, setReplyMarkup, replyMarkup)
	}
	if r.deps.Messages == nil {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	// Private ids are per-box: the message must belong to this chat
	// ("message to edit not found" otherwise), never to another user's chat.
	if _, err := r.botAPISentMessage(ctx, botID, peer, messageID); err != nil {
		return domain.Message{}, err
	}
	res, err := r.deps.Messages.EditMessage(ctx, botID, domain.EditMessageRequest{
		OwnerUserID:    botID,
		Peer:           peer,
		ID:             messageID,
		Message:        text,
		Entities:       append([]domain.MessageEntity(nil), entities...),
		EditDate:       int(time.Now().Unix()),
		SetReplyMarkup: setReplyMarkup,
		ReplyMarkup:    replyMarkup,
		// An explicit plain-text edit replaces a previous rich payload. Keeping
		// both would create a state that neither Bot API nor TDesktop permits.
		SetRichMessage: true,
	})
	if err != nil {
		return domain.Message{}, messageEditErr(err)
	}
	r.enqueueBotAPIPrivateEditUpdatesAsync(ctx, res)
	self := res.Self()
	if self.Message.ID == 0 {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	return self.Message, nil
}

// BotAPIEditRichMessage replaces message content with one rich payload while
// preserving the existing durable edit/pts/outbox semantics.
func (r *Router) BotAPIEditRichMessage(ctx context.Context, botID, chatID int64, messageID int, input domain.BotAPIRichMessageInput, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
		return domain.Message{}, replyMarkupErr(err)
	}
	if err := r.validateReplyMarkupForPeer(ctx, botID, peer, replyMarkup); err != nil {
		return domain.Message{}, err
	}
	wire, err := tgInputRichMessageFromBotAPI(input)
	if err != nil {
		return domain.Message{}, err
	}
	richMessage, err := r.domainRichMessageFromInput(ctx, wire)
	if err != nil {
		return domain.Message{}, err
	}
	if richMessage.IsZero() {
		return domain.Message{}, richMessageInvalidErr()
	}
	if peer.Type == domain.PeerTypeChannel {
		if r.deps.Channels == nil {
			return domain.Message{}, errors.New("CHAT_ID_INVALID")
		}
		res, err := r.deps.Channels.EditMessage(ctx, botID, domain.EditChannelMessageRequest{
			UserID: botID, ChannelID: peer.ID, ID: messageID, Message: "",
			SetReplyMarkup: setReplyMarkup, ReplyMarkup: replyMarkup,
			SetRichMessage: true, RichMessage: richMessage, EditDate: int(time.Now().Unix()),
		})
		if err != nil {
			return domain.Message{}, r.botAPIChannelEditErr(ctx, peer.ID, err)
		}
		r.enqueueChannelEditMessageFanout(ctx, botID, res)
		return botAPIMessageFromChannel(botID, res.Message), nil
	}
	if r.deps.Messages == nil {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	if _, err := r.botAPISentMessage(ctx, botID, peer, messageID); err != nil {
		return domain.Message{}, err
	}
	res, err := r.deps.Messages.EditMessage(ctx, botID, domain.EditMessageRequest{
		OwnerUserID: botID, Peer: peer, ID: messageID, Message: "", EditDate: int(time.Now().Unix()),
		SetReplyMarkup: setReplyMarkup, ReplyMarkup: replyMarkup,
		SetRichMessage: true, RichMessage: richMessage,
	})
	if err != nil {
		return domain.Message{}, err
	}
	r.enqueueBotAPIPrivateEditUpdatesAsync(ctx, res)
	self := res.Self()
	if self.Message.ID == 0 {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	return self.Message, nil
}

func (r *Router) BotAPIEditInlineMessageText(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, text string, entities []domain.MessageEntity, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup, disableWebPagePreview bool) (bool, error) {
	if r == nil || botID == 0 || !r.userIsBot(ctx, botID) {
		return false, errors.New("BOT_INVALID")
	}
	if text == "" {
		return false, errors.New("MESSAGE_EMPTY")
	}
	if utf8.RuneCountInString(text) > domain.MaxMessageTextLength {
		return false, errors.New("MESSAGE_TOO_LONG")
	}
	if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
		return false, replyMarkupErr(err)
	}
	if setReplyMarkup {
		if err := r.prepareTelegramLoginMarkup(ctx, botID, replyMarkup); err != nil {
			return false, replyMarkupErr(err)
		}
	}
	req := &tg.MessagesEditInlineBotMessageRequest{
		ID:        tgInputBotInlineMessageID(inlineMessageID),
		NoWebpage: disableWebPagePreview,
	}
	req.SetMessage(text)
	// inline 消息同样由服务端补自动实体，否则 /buy 在 inline 结果里不蓝显。
	entities, err := r.gateCustomEmojiDomainEntities(ctx, botID, domain.Peer{}, r.augmentBotAPIAutoEntities(text, entities))
	if err != nil {
		return false, err
	}
	if len(entities) > 0 {
		req.SetEntities(tgMessageEntities(entities))
	}
	if setReplyMarkup {
		wire := tgReplyMarkup(replyMarkup)
		if wire == nil {
			wire = &tg.ReplyInlineMarkup{}
		}
		req.SetReplyMarkup(wire)
	}
	return r.onMessagesEditInlineBotMessage(WithUserID(ctx, botID), req)
}

func (r *Router) BotAPIEditInlineRichMessage(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, input domain.BotAPIRichMessageInput, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (bool, error) {
	if r == nil || botID == 0 || !r.userIsBot(ctx, botID) {
		return false, errors.New("BOT_INVALID")
	}
	if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
		return false, replyMarkupErr(err)
	}
	if setReplyMarkup {
		if err := r.prepareTelegramLoginMarkup(ctx, botID, replyMarkup); err != nil {
			return false, replyMarkupErr(err)
		}
	}
	wire, err := tgInputRichMessageFromBotAPI(input)
	if err != nil {
		return false, err
	}
	req := &tg.MessagesEditInlineBotMessageRequest{ID: tgInputBotInlineMessageID(inlineMessageID)}
	req.SetRichMessage(wire)
	if setReplyMarkup {
		markup := tgReplyMarkup(replyMarkup)
		if markup == nil {
			markup = &tg.ReplyInlineMarkup{}
		}
		req.SetReplyMarkup(markup)
	}
	return r.onMessagesEditInlineBotMessage(WithUserID(ctx, botID), req)
}

// BotAPIAnswerCallbackQuery bridges Bot API answerCallbackQuery to the same
// process-local callback registry used by messages.setBotCallbackAnswer.
// BotAPIAnswerPreCheckoutQuery answers the Bot API answerPreCheckoutQuery. The
// payment is held open for at most 10 seconds waiting for exactly this call, so an
// answer that arrives late is rejected rather than silently applied.
func (r *Router) BotAPIAnswerPreCheckoutQuery(ctx context.Context, botID int64, queryIDRaw string, ok bool, errorMessage string) (bool, error) {
	if r == nil || r.preCheckouts == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	queryID, err := strconv.ParseInt(strings.TrimSpace(queryIDRaw), 10, 64)
	if err != nil || queryID == 0 {
		return false, errors.New("QUERY_ID_INVALID")
	}
	errorMessage = strings.TrimSpace(errorMessage)
	if !ok && utf8.RuneCountInString(errorMessage) > preCheckoutErrorMaxLen {
		return false, errors.New("MESSAGE_TOO_LONG")
	}
	if !r.preCheckouts.resolve(botID, queryID, domain.BotPreCheckoutAnswer{OK: ok, Error: errorMessage}) {
		return false, errors.New("QUERY_ID_INVALID")
	}
	return true, nil
}

func (r *Router) BotAPIAnswerCallbackQuery(ctx context.Context, botID int64, callbackQueryID, text, url string, showAlert bool, cacheTime int) (bool, error) {
	if r == nil || r.callbacks == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	queryID, err := strconv.ParseInt(callbackQueryID, 10, 64)
	if err != nil || queryID == 0 {
		return false, errors.New("QUERY_ID_INVALID")
	}
	if utf8.RuneCountInString(text) > domain.MaxBotCallbackAnswerLen {
		return false, errors.New("MESSAGE_TOO_LONG")
	}
	if cacheTime < 0 {
		cacheTime = 0
	}
	resolved, resolveErr := r.callbacks.resolveContext(ctx, botID, queryID, domain.BotCallbackAnswer{
		Alert:     showAlert,
		Message:   text,
		URL:       url,
		CacheTime: cacheTime,
	})
	if resolveErr != nil {
		return false, resolveErr
	}
	if !resolved {
		return false, errors.New("QUERY_ID_INVALID")
	}
	return true, nil
}

// BotAPIGetFile exposes the existing upload.getFile blob location space to the
// HTTP file endpoint after the bot token has authenticated the request.
func (r *Router) BotAPIGetFile(ctx context.Context, botID int64, locationKey string, offset int64, limit int) (domain.FileChunk, bool, error) {
	if r == nil || r.deps.Files == nil || botID == 0 {
		return domain.FileChunk{}, false, nil
	}
	if limit <= 0 || limit > maxUploadGetFileChunkLimit {
		limit = maxUploadGetFileChunkLimit
	}
	if offset < 0 {
		offset = 0
	}
	return r.deps.Files.GetFile(ctx, domain.FileDownloadRequest{
		LocationKey: locationKey,
		Offset:      offset,
		Limit:       limit,
	})
}
