package domain

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"io"
	"strconv"
	"unicode/utf8"
)

// wave4-content: widgets (Bot API 10.4), checklists, suggested posts and
// prepared keyboard buttons.

// Widget limits, as Telegram documents them (Bot API sendWidget and the
// client's widget-sandbox tgw-format: 32 KB of HTML, 4 KB after zlib at
// level 9, state of at most 1024 bytes, query data of 1-64 bytes, an answer of
// at most 1024 bytes).
const (
	WidgetMaxHTMLBytes    = 32768
	WidgetMaxPackedBytes  = 4096
	WidgetMaxDataBytes    = 1024
	WidgetMaxQueryData    = 64
	WidgetMaxAnswerBytes  = 1024
	WidgetMinWidth        = 200
	WidgetMaxWidth        = 10000
	WidgetMinHeight       = 50
	WidgetMaxHeight       = 600
	WidgetDefaultCacheSec = 30
	WidgetMinCacheSec     = 5
	WidgetMaxCacheSec     = 3600
)

// Widget errors with Telegram's names.
var (
	ErrWidgetTooLarge    = errors.New("INPUT_MEDIA_WIDGET_TOO_LARGE")
	ErrWidgetHTMLInvalid = errors.New("INPUT_MEDIA_WIDGET_HTML_INVALID")
)

// PackWidgetHTML checks a widget's HTML source (valid UTF-8, no NUL bytes, at
// most 32 KB) and packs it the way clients read messageMediaWidget.payload: a
// zlib stream (RFC 1950) at the best compression, at most 4 KB.
func PackWidgetHTML(html string) ([]byte, error) {
	if html == "" || !utf8.ValidString(html) || bytes.IndexByte([]byte(html), 0) >= 0 {
		return nil, ErrWidgetHTMLInvalid
	}
	if len(html) > WidgetMaxHTMLBytes {
		return nil, ErrWidgetTooLarge
	}
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write([]byte(html)); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > WidgetMaxPackedBytes {
		return nil, ErrWidgetTooLarge
	}
	return buf.Bytes(), nil
}

// WidgetPayloadPacked reports whether payload is a zlib or gzip stream, the
// forms clients inflate. Widgets stored before the server packed them carry
// the raw HTML instead.
func WidgetPayloadPacked(payload []byte) bool {
	if len(payload) < 2 {
		return false
	}
	if payload[0] == 0x1f && payload[1] == 0x8b {
		return true
	}
	return payload[0]&0x0f == 8 && (uint16(payload[0])<<8|uint16(payload[1]))%31 == 0
}

// WidgetClientPayload is the payload as clients must receive it: packed
// payloads as they are, a legacy raw HTML payload packed on the fly.
func WidgetClientPayload(payload []byte) []byte {
	if len(payload) == 0 || WidgetPayloadPacked(payload) {
		return payload
	}
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if err != nil {
		return payload
	}
	_, _ = zw.Write(payload)
	if zw.Close() != nil {
		return payload
	}
	return buf.Bytes()
}

// WidgetHTML is the HTML source of a stored payload (Bot API Widget.html).
func WidgetHTML(payload []byte) string {
	if !WidgetPayloadPacked(payload) {
		return string(payload)
	}
	var (
		reader io.ReadCloser
		err    error
	)
	if payload[0] == 0x1f {
		reader, err = gzip.NewReader(bytes.NewReader(payload))
	} else {
		reader, err = zlib.NewReader(bytes.NewReader(payload))
	}
	if err != nil {
		return string(payload)
	}
	defer reader.Close()
	html, err := io.ReadAll(io.LimitReader(reader, 4*WidgetMaxHTMLBytes))
	if err != nil {
		return string(payload)
	}
	return string(html)
}

// ValidWidgetData checks a public_data / chat_data value: at most 1024 bytes
// of UTF-8 text without NUL bytes.
func ValidWidgetData(data string) bool {
	return len(data) <= WidgetMaxDataBytes && utf8.ValidString(data) && bytes.IndexByte([]byte(data), 0) < 0
}

// ClampWidgetSize applies the Bot API's clamping: zero means "not fixed",
// any other width is clamped to 200..1024 and height to 50..600.
func ClampWidgetSize(width, height int) (int, int) {
	if width > 0 {
		width = min(max(width, WidgetMinWidth), WidgetMaxWidth)
	} else {
		width = 0
	}
	if height > 0 {
		height = min(max(height, WidgetMinHeight), WidgetMaxHeight)
	} else {
		height = 0
	}
	return width, height
}

// ClampWidgetCacheTime is the period clients poll a shared widget's public
// data with: the bot's cache_time clamped to 5..3600, 30 without one.
func ClampWidgetCacheTime(seconds int) int {
	if seconds <= 0 {
		return WidgetDefaultCacheSec
	}
	return min(max(seconds, WidgetMinCacheSec), WidgetMaxCacheSec)
}

// BotAPIWidgetInput is a parsed sendWidget request.
type BotAPIWidgetInput struct {
	HTML         string
	Width        int
	Height       int
	PublicData   *string
	ChatData     *string
	Caption      string
	Entities     []MessageEntity
	InvertMedia  bool
	AllowQueries bool
	Shared       bool
}

// BotAPISharedWidgetInput is a parsed sendSharedWidget request.
type BotAPISharedWidgetInput struct {
	WidgetID    int64
	ChatData    *string
	Caption     string
	Entities    []MessageEntity
	InvertMedia bool
}

// BotAPIWidgetDataEdit is editMessageWidgetData: nil leaves a field as is,
// an empty string clears it.
type BotAPIWidgetDataEdit struct {
	ChatID     int64
	MessageID  int
	Inline     *BotInlineMessageID
	PublicData *string
	ChatData   *string
}

// Bot API update kinds of widget queries.
const (
	BotAPIUpdateWidgetQuery       BotAPIUpdateKind = "widget_query"
	BotAPIUpdateSharedWidgetQuery BotAPIUpdateKind = "shared_widget_query"
)

// BotAPIWidgetWallet is WidgetQueryWallet.
type BotAPIWidgetWallet struct {
	Address   string `json:"address"`
	Amount    int64  `json:"amount"`
	PublicKey []byte `json:"public_key,omitempty"`
	StateInit []byte `json:"state_init,omitempty"`
}

// BotAPIWidgetQuery is the payload of widget_query and shared_widget_query.
// The sender is the event's ActorUserID; a query from a message the bot sent
// has the event's Chat and MessageID (the bot's own view).
type BotAPIWidgetQuery struct {
	QueryID         int64               `json:"query_id"`
	MessageID       int                 `json:"message_id,omitempty"`
	InlineMessageID *BotInlineMessageID `json:"inline_message_id,omitempty"`
	ChatInstance    int64               `json:"chat_instance,omitempty"`
	ChatType        string              `json:"chat_type,omitempty"`
	// Type is "data", "sign_data" or "sent_transaction".
	Type     string              `json:"type"`
	Wallet   *BotAPIWidgetWallet `json:"wallet,omitempty"`
	SignData string              `json:"sign_data,omitempty"`
	MsgHash  string              `json:"msg_hash,omitempty"`
	Data     []byte              `json:"data"`
	WidgetID int64               `json:"widget_id,omitempty"`
}

// WidgetIDString is the Bot API form of a shared widget id.
func WidgetIDString(id int64) string {
	return strconv.FormatInt(id, 10)
}

// ParseWidgetIDString reads a Bot API widget_id.
func ParseWidgetIDString(raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	return id, err == nil && id > 0
}

// MaxChecklistTitle and the other limits are the Bot API's InputChecklist
// limits.
const (
	MaxChecklistTitle    = 255
	MaxChecklistTaskText = 100
	MaxChecklistTasks    = 30
)

// BotAPIChecklistTarget is the business message a checklist method acts on.
type BotAPIChecklistTarget struct {
	BusinessConnectionID string
	ChatID               int64
	MessageID            int
}

// Suggested post Bot API limits.
const (
	// SuggestedPostMaxDeclineComment is declineSuggestedPost.comment's limit.
	SuggestedPostMaxDeclineComment = 128
	// SuggestedPostMaxSendDelay is approveSuggestedPost.send_date's limit.
	SuggestedPostMaxSendDelay = 2678400
	// SuggestedPostMinSendDelay is how far ahead a suggested send_date must
	// be at least (Bot API: 300 seconds).
	SuggestedPostMinSendDelay = 300
	// SuggestedPostMinStars / SuggestedPostMaxStars bound a Stars price.
	SuggestedPostMinStars int64 = 5
	SuggestedPostMaxStars int64 = 100_000
)

// BotAPIDirectMessagesTopicID is the Bot API topic id of a channel direct
// messages chat: the id of the user the topic is with.
func BotAPIDirectMessagesTopicID(savedPeer Peer) int64 {
	if savedPeer.Type != PeerTypeUser {
		return 0
	}
	return savedPeer.ID
}
