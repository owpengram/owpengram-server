package domain

import (
	"errors"
	"sync/atomic"
)

// Premium (two-tier) limit errors. Each maps to the Telegram rpc_error that
// official clients turn into their "limit reached" sheet.
var (
	// ErrChannelsTooMuch: the acting user is already a member of as many
	// channels/supergroups as their tier allows (CHANNELS_TOO_MUCH).
	ErrChannelsTooMuch = errors.New("channels too much")
	// ErrUserChannelsTooMuch: a user being added to a channel/supergroup by
	// someone else is already at their limit (USER_CHANNELS_TOO_MUCH).
	ErrUserChannelsTooMuch = errors.New("user channels too much")
	// ErrDialogFiltersTooMuch: the user already has as many chat folders as
	// their tier allows (DIALOG_FILTERS_TOO_MUCH).
	ErrDialogFiltersTooMuch = errors.New("dialog filters too much")
	// ErrFilterIncludeTooMuch: a chat folder would hold more chats than the
	// user's tier allows (FILTER_INCLUDE_TOO_MUCH).
	ErrFilterIncludeTooMuch = errors.New("filter include too much")
)

// UploadPartBytes is the wire size of one upload chunk (512 KB), the unit
// the upload_max_fileparts_* app config keys are declared in. Must equal
// internal/app/files.MaxUploadPartBytes.
const UploadPartBytes = 524288

// UploadMaxParts is the protocol's part-count ceiling (files.MaxUploadParts).
const UploadMaxParts = 8000

// Hard upper bounds for the configurable limits. Config validation refuses
// larger values because the rest of the server (input vectors, list pages,
// store caps) is sized for them.
const (
	MaxUploadFileBytesCap      = int64(UploadPartBytes) * UploadMaxParts
	MaxChannelsJoinedCap       = 100000
	MaxSavedGifsCap            = 1000
	MaxFavedStickersCap        = 200
	MaxCaptionLengthCap        = MaxMessageTextLength
	MaxAboutLengthCap          = 255
	MaxPinnedDialogsCap        = 100
	MaxPinnedFolderDialogsCap  = 200
	MaxDialogFilterChatsCap    = MaxDialogFolderPeers
	MaxDialogFiltersCountCap   = MaxDialogFolders
	MaxPinnedSavedDialogsCap   = MaxPinnedSavedDialogs
	MaxPublicChannelsLimitCap  = MaxAdminedPublicChannels
	defaultUploadMaxFileBytes  = 256 << 20
	premiumUploadMaxFileBytes  = 1 << 30
	defaultChannelsJoined      = 500
	premiumChannelsJoined      = 1000
	defaultPublicChannels      = 5
	premiumPublicChannels      = 20
	defaultDialogFilters       = 10
	premiumDialogFilters       = 30
	defaultDialogFiltersChats  = 100
	premiumDialogFiltersChats  = 200
	defaultCaptionLength       = 1024
	premiumCaptionLength       = 4096
	defaultSavedGifs           = 200
	premiumSavedGifs           = 400
	defaultFavedStickers       = 5
	premiumFavedStickers       = 10
	defaultDialogsPinned       = 5
	premiumDialogsPinned       = 10
	defaultDialogsFolderPinned = 100
	premiumDialogsFolderPinned = 200
	defaultSavedDialogsPinned  = 5
	premiumSavedDialogsPinned  = 100
	defaultAboutLength         = 70
	premiumAboutLength         = 140
)

// PremiumLimitPair is one two-tier limit: the value for accounts without
// Premium and the value with it.
type PremiumLimitPair struct {
	Default int
	Premium int
}

// For returns the limit that applies to an account with (premium=true) or
// without Premium.
func (p PremiumLimitPair) For(premium bool) int {
	if premium && p.Premium > p.Default {
		return p.Premium
	}
	return p.Default
}

// Max is the larger of the two tiers: the most items any account may hold,
// used for list pages so an account whose Premium expired still sees
// everything it saved while it had Premium.
func (p PremiumLimitPair) Max() int {
	if p.Premium > p.Default {
		return p.Premium
	}
	return p.Default
}

// PremiumLimits holds every two-tier (free / Premium) limit this server
// enforces, with the numbers configured for it (TELESRV_*_LIMIT_DEFAULT /
// _PREMIUM, see internal/config). The same values are advertised to clients
// in help.getAppConfig (AppConfigValues), so a client never shows a limit
// the server does not enforce.
//
// Every limit only gates new actions: when Premium expires the account keeps
// what it already has and is just blocked from adding more.
type PremiumLimits struct {
	// UploadMaxFileBytes caps one uploaded file (sum of its parts).
	// App config upload_max_fileparts_* = ceil(bytes / UploadPartBytes).
	UploadMaxFileBytes struct{ Default, Premium int64 }
	// Channels caps how many channels/supergroups an account is a member of
	// (channels_limit_*). CHANNELS_TOO_MUCH / USER_CHANNELS_TOO_MUCH.
	Channels PremiumLimitPair
	// PublicChannels caps how many public channels/supergroups an account
	// owns (channels_public_limit_*). CHANNELS_ADMIN_PUBLIC_TOO_MUCH.
	PublicChannels PremiumLimitPair
	// DialogFilters caps the number of chat folders (dialog_filters_limit_*).
	// DIALOG_FILTERS_TOO_MUCH.
	DialogFilters PremiumLimitPair
	// DialogFiltersChats caps pinned+included chats in one folder, and
	// separately its excluded chats (dialog_filters_chats_limit_*).
	// FILTER_INCLUDE_TOO_MUCH.
	DialogFiltersChats PremiumLimitPair
	// CaptionLength caps a media caption in characters
	// (caption_length_limit_*). MEDIA_CAPTION_TOO_LONG. Bots get Default.
	CaptionLength PremiumLimitPair
	// SavedGifs caps saved GIFs (saved_gifs_limit_*); saving one more at the
	// limit replaces the oldest.
	SavedGifs PremiumLimitPair
	// FavedStickers caps favourite stickers (stickers_faved_limit_*); faving
	// one more at the limit replaces the oldest.
	FavedStickers PremiumLimitPair
	// DialogsPinned caps pinned chats in the main list
	// (dialogs_pinned_limit_*). PINNED_DIALOGS_TOO_MUCH.
	DialogsPinned PremiumLimitPair
	// DialogsFolderPinned caps pinned chats in the archive
	// (dialogs_folder_pinned_limit_*). PINNED_DIALOGS_TOO_MUCH.
	DialogsFolderPinned PremiumLimitPair
	// SavedDialogsPinned caps pinned Saved Messages chats
	// (saved_dialogs_pinned_limit_*). PINNED_TOO_MUCH.
	SavedDialogsPinned PremiumLimitPair
	// AboutLength caps the profile bio in characters
	// (about_length_limit_*). ABOUT_TOO_LONG.
	AboutLength PremiumLimitPair
}

// DefaultPremiumLimits returns the code defaults (the values used when no
// TELESRV_*_LIMIT_* key is set).
func DefaultPremiumLimits() PremiumLimits {
	var l PremiumLimits
	l.UploadMaxFileBytes.Default = defaultUploadMaxFileBytes
	l.UploadMaxFileBytes.Premium = premiumUploadMaxFileBytes
	l.Channels = PremiumLimitPair{defaultChannelsJoined, premiumChannelsJoined}
	l.PublicChannels = PremiumLimitPair{defaultPublicChannels, premiumPublicChannels}
	l.DialogFilters = PremiumLimitPair{defaultDialogFilters, premiumDialogFilters}
	l.DialogFiltersChats = PremiumLimitPair{defaultDialogFiltersChats, premiumDialogFiltersChats}
	l.CaptionLength = PremiumLimitPair{defaultCaptionLength, premiumCaptionLength}
	l.SavedGifs = PremiumLimitPair{defaultSavedGifs, premiumSavedGifs}
	l.FavedStickers = PremiumLimitPair{defaultFavedStickers, premiumFavedStickers}
	l.DialogsPinned = PremiumLimitPair{defaultDialogsPinned, premiumDialogsPinned}
	l.DialogsFolderPinned = PremiumLimitPair{defaultDialogsFolderPinned, premiumDialogsFolderPinned}
	l.SavedDialogsPinned = PremiumLimitPair{defaultSavedDialogsPinned, premiumSavedDialogsPinned}
	l.AboutLength = PremiumLimitPair{defaultAboutLength, premiumAboutLength}
	return l
}

// UploadFileBytes returns the per-file upload size limit for the tier.
func (l PremiumLimits) UploadFileBytes(premium bool) int64 {
	if premium && l.UploadMaxFileBytes.Premium > l.UploadMaxFileBytes.Default {
		return l.UploadMaxFileBytes.Premium
	}
	return l.UploadMaxFileBytes.Default
}

// UploadFileParts returns the per-file upload limit for the tier in 512 KB
// parts, rounded up (a partial last part still takes a slot), at least 1.
func (l PremiumLimits) UploadFileParts(premium bool) int {
	return UploadFilePartsForBytes(l.UploadFileBytes(premium))
}

// UploadFilePartsForBytes converts a byte limit to whole 512 KB parts.
func UploadFilePartsForBytes(bytes int64) int {
	parts := (bytes + UploadPartBytes - 1) / UploadPartBytes
	if parts < 1 {
		return 1
	}
	return int(parts)
}

// PinnedDialogs returns the pinned-chat limit for a dialog folder (main list
// or archive).
func (l PremiumLimits) PinnedDialogs(folderID int, premium bool) int {
	if folderID == DialogArchiveFolderID {
		return l.DialogsFolderPinned.For(premium)
	}
	return l.DialogsPinned.For(premium)
}

// AppConfigLimit is one numeric app config key derived from PremiumLimits.
type AppConfigLimit struct {
	Key   string
	Value int64
}

// AppConfigValues lists the help.getAppConfig keys that advertise these
// limits, in a stable order.
func (l PremiumLimits) AppConfigValues() []AppConfigLimit {
	pair := func(prefix string, p PremiumLimitPair) []AppConfigLimit {
		return []AppConfigLimit{
			{Key: prefix + "_default", Value: int64(p.Default)},
			{Key: prefix + "_premium", Value: int64(p.Premium)},
		}
	}
	out := make([]AppConfigLimit, 0, 24)
	out = append(out,
		AppConfigLimit{Key: "upload_max_fileparts_default", Value: int64(l.UploadFileParts(false))},
		AppConfigLimit{Key: "upload_max_fileparts_premium", Value: int64(l.UploadFileParts(true))},
	)
	out = append(out, pair("channels_limit", l.Channels)...)
	out = append(out, pair("channels_public_limit", l.PublicChannels)...)
	out = append(out, pair("dialog_filters_limit", l.DialogFilters)...)
	out = append(out, pair("dialog_filters_chats_limit", l.DialogFiltersChats)...)
	out = append(out, pair("caption_length_limit", l.CaptionLength)...)
	out = append(out, pair("saved_gifs_limit", l.SavedGifs)...)
	out = append(out, pair("stickers_faved_limit", l.FavedStickers)...)
	out = append(out, pair("dialogs_pinned_limit", l.DialogsPinned)...)
	out = append(out, pair("dialogs_folder_pinned_limit", l.DialogsFolderPinned)...)
	out = append(out, pair("saved_dialogs_pinned_limit", l.SavedDialogsPinned)...)
	out = append(out, pair("about_length_limit", l.AboutLength)...)
	return out
}

var currentPremiumLimits atomic.Pointer[PremiumLimits]

// CurrentPremiumLimits returns the effective limits of this server: the
// values installed by SetPremiumLimits at startup (from TELESRV_*_LIMIT_*),
// or DefaultPremiumLimits when nothing was installed (tests, tools). This is
// the one accessor every enforcement point and client-facing text reads.
func CurrentPremiumLimits() PremiumLimits {
	if l := currentPremiumLimits.Load(); l != nil {
		return *l
	}
	return DefaultPremiumLimits()
}

// SetPremiumLimits installs the server's effective limits. Called once at
// startup, before any service handles a request.
func SetPremiumLimits(l PremiumLimits) {
	currentPremiumLimits.Store(&l)
}

// ResetPremiumLimits drops installed limits so CurrentPremiumLimits returns
// the defaults again (tests).
func ResetPremiumLimits() {
	currentPremiumLimits.Store(nil)
}

// BotCaptionLengthLimit is the media caption limit for bots (Bot API and
// MTProto bots alike): bots never have Premium, so they get the free tier,
// 1024 characters by default as on Telegram.
func BotCaptionLengthLimit() int {
	return CurrentPremiumLimits().CaptionLength.Default
}
