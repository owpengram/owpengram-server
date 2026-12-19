package domain

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// Bot API wave 3 "stickers": sticker sets created and edited by bots
// (createNewStickerSet and friends) and the MTProto stickers.* methods that
// edit single stickers (changeSticker, replaceSticker, setStickerSetThumb).

var (
	// ErrStickerMaskCoordsNotSupported: mask coordinates on a sticker that
	// is not in a mask set (STICKER_MASK_COORDS_NOT_SUPPORTED).
	ErrStickerMaskCoordsNotSupported = errors.New("sticker mask coords not supported")
	// ErrStickerThumbInvalid: a set thumbnail of the wrong kind or format
	// (STICKER_THUMB_PNG_NOPNG / STICKER_THUMB_TGS_NOTGS).
	ErrStickerThumbInvalid = errors.New("sticker set thumbnail invalid")
	// ErrStickerThumbTGSInvalid: an animated set thumbnail that is not TGS.
	ErrStickerThumbTGSInvalid = errors.New("sticker set thumbnail tgs invalid")
	// Sticker file checks (uploadStickerFile, InputSticker), Telegram's
	// STICKER_* upload errors.
	ErrStickerPNGNoPNG      = errors.New("sticker file is not png or webp")
	ErrStickerPNGDimensions = errors.New("sticker image dimensions invalid")
	ErrStickerTGSNoTGS      = errors.New("sticker file is not tgs")
	ErrStickerVideoNoWebM   = errors.New("sticker file is not webm")
	ErrStickerVideoLong     = errors.New("sticker video too long")
	ErrStickerVideoBig      = errors.New("sticker video too big")
	ErrStickerFileTooBig    = errors.New("sticker file too big")
)

// Telegram's sticker set limits (core.telegram.org/stickers): 120 stickers in
// a regular or mask set, 200 in a custom emoji set; a bot's
// createNewStickerSet takes 1-50 initial stickers.
const (
	MaxCustomEmojiSetItems          = 200
	MaxBotStickerSetInitialItems    = 50
	MaxBotStickerSetShortNameLen    = 64
	MaxStickerEmojis                = 20
	MaxBotStickerKeywordsTotalLen   = 64
	StickerSetThumbSide             = 100
	CustomEmojiStickerSide          = 100
	StickerCanvasSide               = 512
	MaxStaticStickerFileSize        = 512 << 10
	MaxAnimatedStickerFileSize      = 64 << 10
	MaxVideoStickerFileSize         = 256 << 10
	MaxStaticStickerThumbFileSize   = 128 << 10
	MaxAnimatedStickerThumbFileSize = 32 << 10
	MaxStickerDurationSeconds       = 3
)

// MaxStickerSetItemsFor is the number of stickers a set of this kind holds.
func MaxStickerSetItemsFor(kind StickerSetKind, emojis bool) int {
	if kind == StickerSetKindEmoji || emojis {
		return MaxCustomEmojiSetItems
	}
	return MaxStickerSetItems
}

// MaskCoords is where a mask sticker is placed on a face (MTProto
// maskCoords, Bot API MaskPosition). N: 0 forehead, 1 eyes, 2 mouth, 3 chin.
type MaskCoords struct {
	N    int     `json:"n"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

// StickerSetEditor is who edits a sticker set. A user (BotID 0) edits the
// sets they own. A bot edits only the sets it created; when UserID is also
// set, the set must belong to that user as well (Bot API addStickerToSet,
// replaceStickerInSet and setStickerSetThumbnail name the owner).
type StickerSetEditor struct {
	UserID int64
	BotID  int64
}

// StickerChange is stickers.changeSticker / setStickerEmojiList /
// setStickerKeywords / setStickerMaskPosition: only the Set* parts change.
type StickerChange struct {
	SetEmojis     bool
	Emojis        []string
	SetKeywords   bool
	Keywords      string
	SetMaskCoords bool
	MaskCoords    *MaskCoords
}

// StickerSetThumbInput is stickers.setStickerSetThumb. A regular or mask set
// takes a thumbnail file (DocumentID/AccessHash); a custom emoji set takes the
// id of one of its custom emoji (CustomEmojiID). All zero drops the thumbnail:
// the first sticker is the set's icon again.
type StickerSetThumbInput struct {
	DocumentID    int64
	AccessHash    int64
	CustomEmojiID int64
}

// Bot API sticker formats (InputSticker.format, uploadStickerFile
// sticker_format, setStickerSetThumbnail format).
const (
	StickerFormatStatic   = "static"
	StickerFormatAnimated = "animated"
	StickerFormatVideo    = "video"
)

// Bot API sticker types (createNewStickerSet sticker_type).
const (
	StickerTypeRegular     = "regular"
	StickerTypeMask        = "mask"
	StickerTypeCustomEmoji = "custom_emoji"
)

// StickerFileInput is a file a bot wants to use as a sticker or as a set
// thumbnail: either new bytes or an existing document. It is checked against
// Telegram's sticker requirements for Format and StickerType; a PNG becomes a
// WebP like on Telegram.
type StickerFileInput struct {
	Data       []byte
	FileName   string
	MimeType   string
	DocumentID int64
	Format     string
	// StickerType is regular, mask or custom_emoji; custom emoji are 100x100.
	StickerType string
	// Thumbnail checks the set thumbnail rules: 100x100, at most 128 KB for
	// an image and 32 KB for an animation or a video.
	Thumbnail bool
}

// StickerSetKindForType maps a Bot API sticker_type to the set kind.
func StickerSetKindForType(stickerType string) (StickerSetKind, bool) {
	switch stickerType {
	case "", StickerTypeRegular:
		return StickerSetKindStickers, true
	case StickerTypeMask:
		return StickerSetKindMasks, true
	case StickerTypeCustomEmoji:
		return StickerSetKindEmoji, true
	default:
		return "", false
	}
}

// StickerTypeForSet is the Bot API sticker_type of a set.
func StickerTypeForSet(set StickerSet) string {
	switch {
	case set.Kind == StickerSetKindEmoji || set.Emojis:
		return StickerTypeCustomEmoji
	case set.Kind == StickerSetKindMasks || set.Masks:
		return StickerTypeMask
	default:
		return StickerTypeRegular
	}
}

// ValidBotStickerSetShortName applies Telegram's rule for a set a bot
// creates: 1-64 English letters, digits and underscores, starting with a
// letter, no consecutive underscores, ending in "_by_<bot username>" (the
// username is case-insensitive).
func ValidBotStickerSetShortName(name, botUsername string) bool {
	botUsername = strings.ToLower(strings.TrimSpace(botUsername))
	if botUsername == "" || len(name) == 0 || len(name) > MaxBotStickerSetShortNameLen {
		return false
	}
	suffix := "_by_" + botUsername
	lower := strings.ToLower(name)
	if !strings.HasSuffix(lower, suffix) {
		return false
	}
	prefix := lower[:len(lower)-len(suffix)]
	if prefix == "" || prefix[0] < 'a' || prefix[0] > 'z' || strings.HasSuffix(prefix, "_") {
		return false
	}
	for i := 0; i < len(lower); i++ {
		ch := lower[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9':
		case ch == '_':
			if i < len(prefix) && i > 0 && lower[i-1] == '_' {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// SplitStickerEmojis splits the emoji string of an MTProto
// inputStickerSetItem ("😀😁") into single emoji. Zero-width joiner
// sequences, variation selectors, skin tones, keycaps, tag sequences and
// regional indicator pairs stay one emoji. It returns nil when the text holds
// anything that is not an emoji.
func SplitStickerEmojis(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	runes := []rune(raw)
	var out []string
	for i := 0; i < len(runes); {
		start := i
		r := runes[i]
		switch {
		case isRegionalIndicator(r):
			i++
			if i < len(runes) && isRegionalIndicator(runes[i]) {
				i++
			}
		case r == '#' || r == '*' || (r >= '0' && r <= '9'):
			i++
			for i < len(runes) && (runes[i] == 0xFE0F || runes[i] == 0xFE0E) {
				i++
			}
			if i >= len(runes) || runes[i] != 0x20E3 {
				return nil
			}
			i++
		case isEmojiBase(r):
			i++
			for {
				for i < len(runes) && isEmojiModifierRune(runes[i]) {
					i++
				}
				if i+1 < len(runes) && runes[i] == 0x200D && isEmojiBase(runes[i+1]) {
					i += 2
					continue
				}
				break
			}
		default:
			return nil
		}
		out = append(out, string(runes[start:i]))
	}
	return out
}

// ValidStickerEmoji reports whether text is exactly one emoji.
func ValidStickerEmoji(text string) bool {
	parts := SplitStickerEmojis(text)
	return len(parts) == 1 && parts[0] == strings.TrimSpace(text) && utf8.RuneCountInString(text) <= 32
}

func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

func isEmojiModifierRune(r rune) bool {
	switch {
	case r == 0xFE0F || r == 0xFE0E || r == 0x20E3:
		return true
	case r >= 0x1F3FB && r <= 0x1F3FF: // skin tones
		return true
	case r >= 0xE0020 && r <= 0xE007F: // tag sequences (subdivision flags)
		return true
	}
	return false
}

func isEmojiBase(r rune) bool {
	switch {
	case r == 0x00A9 || r == 0x00AE || r == 0x203C || r == 0x2049 || r == 0x2122 || r == 0x2139:
		return true
	case r >= 0x2194 && r <= 0x21AA:
		return true
	case r == 0x231A || r == 0x231B || r == 0x2328 || r == 0x23CF || (r >= 0x23E9 && r <= 0x23FA):
		return true
	case r == 0x24C2 || r == 0x25AA || r == 0x25AB || r == 0x25B6 || r == 0x25C0 || (r >= 0x25FB && r <= 0x25FE):
		return true
	case r >= 0x2600 && r <= 0x27BF:
		return true
	case r == 0x2934 || r == 0x2935 || (r >= 0x2B05 && r <= 0x2B07) || r == 0x2B1B || r == 0x2B1C || r == 0x2B50 || r == 0x2B55:
		return true
	case r == 0x3030 || r == 0x303D || r == 0x3297 || r == 0x3299:
		return true
	case r >= 0x1F000 && r <= 0x1FAFF:
		return !isRegionalIndicator(r) && !(r >= 0x1F3FB && r <= 0x1F3FF)
	}
	return false
}

// BotAPIInputSticker is a Bot API InputSticker.
type BotAPIInputSticker struct {
	File         BotAPIFileInput
	Format       string
	Emojis       []string
	Keywords     []string
	MaskPosition *MaskCoords
}

// BotAPINewStickerSet is a Bot API createNewStickerSet call.
type BotAPINewStickerSet struct {
	UserID          int64
	Name            string
	Title           string
	StickerType     string
	NeedsRepainting bool
	Stickers        []BotAPIInputSticker
}
