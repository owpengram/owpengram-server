package domain

import "errors"

// wave3-paidmedia: paid media. A channel owner (messages.sendMedia with
// inputMediaPaidMedia) or a bot (Bot API sendPaidMedia) posts photos and
// videos behind a Stars price. Everyone sees a blurred preview; the media
// itself is shown only to whoever may see it (see MessagePaidMedia.Unlocked).

// MessageMediaKindPaidMedia is messageMediaPaidMedia.
const MessageMediaKindPaidMedia MessageMediaKind = "paid_media"

const (
	// PaidMediaMaxStars is the highest price of a paid post (Bot API
	// sendPaidMedia star_count 1-25000, app config stars_paid_post_amount_max).
	PaidMediaMaxStars int64 = 25000
	// PaidMediaMaxItems is how many photos and videos one paid post holds.
	PaidMediaMaxItems = 10
	// PaidMediaMaxPayload is the byte limit of a bot's paid media payload.
	PaidMediaMaxPayload = 128
)

// MessagePaidMedia is the paid part of a message: its price, its photos and
// videos and who is paid for it. Forwards keep the whole value, so ID stays
// the identity of the purchase: buying any copy unlocks every copy, and the
// Stars always go to the original seller.
type MessagePaidMedia struct {
	ID    int64          `json:"id"`
	Stars int64          `json:"stars"`
	Items []MessageMedia `json:"items"`
	// PayeeType/PayeeID is the seller: the bot (user) that sent the media
	// with sendPaidMedia, or the channel it was posted to.
	PayeeType PeerType `json:"payee_type"`
	PayeeID   int64    `json:"payee_id"`
	// Payload is a bot's own label for the media (sendPaidMedia payload).
	// Only the bot ever sees it: it is never projected to users.
	Payload string `json:"payload,omitempty"`
	// Unlocked is set on a per-viewer copy when that viewer may see the
	// media: the paying bot, an admin of the paying channel, or a buyer whose
	// purchase was not refunded. It is never stored, so a snapshot read back
	// from anywhere is locked until a viewer check says otherwise.
	Unlocked bool `json:"-"`
}

// Payee returns the seller as a peer.
func (p *MessagePaidMedia) Payee() Peer {
	if p == nil {
		return Peer{}
	}
	return Peer{Type: p.PayeeType, ID: p.PayeeID}
}

// Valid checks the stored shape and the Telegram limits.
func (p *MessagePaidMedia) Valid() bool {
	if p == nil || p.ID == 0 || p.Stars <= 0 || p.Stars > PaidMediaMaxStars ||
		len(p.Items) == 0 || len(p.Items) > PaidMediaMaxItems || len(p.Payload) > PaidMediaMaxPayload || p.PayeeID <= 0 {
		return false
	}
	if p.PayeeType != PeerTypeUser && p.PayeeType != PeerTypeChannel {
		return false
	}
	for i := range p.Items {
		if !PaidMediaItemAllowed(&p.Items[i]) {
			return false
		}
	}
	return true
}

// PaidMediaItemAllowed reports whether media may be part of paid media: a
// photo (a live photo too) or a video. Round videos, GIFs, stickers and other
// files are not.
func PaidMediaItemAllowed(m *MessageMedia) bool {
	if m == nil {
		return false
	}
	switch m.Kind {
	case MessageMediaKindPhoto:
		return m.Photo != nil && m.TTLSeconds == 0
	case MessageMediaKindDocument:
		if m.Document == nil || m.TTLSeconds != 0 || m.Round || m.Voice {
			return false
		}
		if m.Document.IsGif() || m.Document.IsStickerLike() {
			return false
		}
		for _, attr := range m.Document.Attributes {
			if attr.Kind == DocAttrVideo && !attr.RoundMessage {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// PaidMediaOf returns the paid part of media, or nil.
func PaidMediaOf(m *MessageMedia) *MessagePaidMedia {
	if m == nil || m.Kind != MessageMediaKindPaidMedia || m.PaidMedia == nil {
		return nil
	}
	return m.PaidMedia
}

// WithPaidMediaUnlocked returns a copy of m whose paid part is unlocked. m
// itself is never changed: message snapshots are shared by caches and other
// viewers.
func WithPaidMediaUnlocked(m *MessageMedia) *MessageMedia {
	paid := PaidMediaOf(m)
	if paid == nil || paid.Unlocked {
		return m
	}
	out := *m
	unlocked := *paid
	unlocked.Unlocked = true
	out.PaidMedia = &unlocked
	return &out
}

// PaidMediaPurchase is one bought paid media: who paid how much for which
// media, from which message, under which charge id.
type PaidMediaPurchase struct {
	ChargeID string
	UserID   int64
	MediaID  int64
	Payee    Peer
	Amount   int64
	Payload  string
	// Peer and MsgID are the message the user bought from (their own view:
	// a private chat box id or a channel message id).
	Peer  Peer
	MsgID int
	Date  int
	// Media is the bought media itself (kept for the bot's transaction list).
	Media *MessagePaidMedia
}

// ErrPaidMediaAlreadyPurchased means the user already owns the media.
var ErrPaidMediaAlreadyPurchased = errors.New("paid media already purchased")

// BotAPIUpdatePurchasedPaidMedia is Update.purchased_paid_media.
const BotAPIUpdatePurchasedPaidMedia BotAPIUpdateKind = "purchased_paid_media"

// BotAPIPaidMediaPurchased is PaidMediaPurchased: the buyer is the event's
// ActorUserID.
type BotAPIPaidMediaPurchased struct {
	Payload string `json:"paid_media_payload"`
}

// BotAPIPaidMediaItem is one InputPaidMedia of Bot API sendPaidMedia: a
// photo, a video, or a live photo (File the photo, Secondary its video).
type BotAPIPaidMediaItem struct {
	Kind      string // "photo", "video" or "live_photo"
	File      BotAPIFileInput
	Secondary BotAPIFileInput
}

// BotAPIPaidMediaInput is a parsed sendPaidMedia request.
type BotAPIPaidMediaInput struct {
	StarCount   int64
	Items       []BotAPIPaidMediaItem
	Payload     string
	Caption     string
	Entities    []MessageEntity
	InvertMedia bool
}
