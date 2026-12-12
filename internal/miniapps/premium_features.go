package miniapps

import (
	"fmt"

	"telesrv/internal/branding"
	"telesrv/internal/premiumtext"
)

// apiPremiumLimits is the "limits" object of GET premium/state: each limit
// without Premium ("free") and with it ("premium").
type apiPremiumLimits struct {
	UploadMaxBytes apiLimitPair `json:"upload_max_bytes"`
	Channels       apiLimitPair `json:"channels"`
	Folders        apiLimitPair `json:"folders"`
	PinnedChats    apiLimitPair `json:"pinned_chats"`
	ArchivePins    apiLimitPair `json:"archive_pinned_chats"`
	SavedPins      apiLimitPair `json:"saved_pinned_chats"`
	FolderChats    apiLimitPair `json:"chats_per_folder"`
	PublicLinks    apiLimitPair `json:"public_links"`
	Caption        apiLimitPair `json:"caption_length"`
	Bio            apiLimitPair `json:"bio_length"`
	SavedGifs      apiLimitPair `json:"saved_gifs"`
	FavedStickers  apiLimitPair `json:"faved_stickers"`
	Reactions      apiLimitPair `json:"reactions_per_message"`
	AITones        apiLimitPair `json:"ai_tones"`
}

type apiLimitPair struct {
	Free    int64 `json:"free"`
	Premium int64 `json:"premium"`
}

// apiPremiumFeature is one row of the mini app's Premium feature list. The
// page draws the icon for ID; the text is composed here so every number in
// it comes from the server's configuration.
type apiPremiumFeature struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

func pair[T int | int64](free, premium T) apiLimitPair {
	return apiLimitPair{Free: int64(free), Premium: int64(premium)}
}

func premiumLimitsJSON(limits premiumtext.Limits) apiPremiumLimits {
	l := limits.Normalized()
	return apiPremiumLimits{
		UploadMaxBytes: pair(l.UploadMaxFileBytes.Default, l.UploadMaxFileBytes.Premium),
		Channels:       pair(l.Channels.Default, l.Channels.Premium),
		Folders:        pair(l.DialogFilters.Default, l.DialogFilters.Premium),
		PinnedChats:    pair(l.DialogsPinned.Default, l.DialogsPinned.Premium),
		ArchivePins:    pair(l.DialogsFolderPinned.Default, l.DialogsFolderPinned.Premium),
		SavedPins:      pair(l.SavedDialogsPinned.Default, l.SavedDialogsPinned.Premium),
		FolderChats:    pair(l.DialogFiltersChats.Default, l.DialogFiltersChats.Premium),
		PublicLinks:    pair(l.PublicChannels.Default, l.PublicChannels.Premium),
		Caption:        pair(l.CaptionLength.Default, l.CaptionLength.Premium),
		Bio:            pair(l.AboutLength.Default, l.AboutLength.Premium),
		SavedGifs:      pair(l.SavedGifs.Default, l.SavedGifs.Premium),
		FavedStickers:  pair(l.FavedStickers.Default, l.FavedStickers.Premium),
		Reactions:      pair(l.Reactions.Default, l.Reactions.Premium),
		AITones:        pair(l.AITones.Default, l.AITones.Premium),
	}
}

// premiumFeatures is the truthful, short Premium feature list. Only what
// this server really delivers is listed; numbers read "Premium (free)".
func premiumFeatures(limits premiumtext.Limits) []apiPremiumFeature {
	l := limits.Normalized()
	product := branding.ProductName()
	reactions := "reactions"
	if l.Reactions.Premium == 1 {
		reactions = "reaction"
	}
	return []apiPremiumFeature{
		{ID: "double_limits", Title: "Doubled Limits", Text: fmt.Sprintf(
			"Join %d channels (free: %d), make %d folders (%d) of %d chats each (%d), pin %d chats (%d), keep %d public links (%d), %d saved GIFs (%d) and %d favorite stickers (%d).",
			l.Channels.Premium, l.Channels.Default, l.DialogFilters.Premium, l.DialogFilters.Default, l.DialogFiltersChats.Premium, l.DialogFiltersChats.Default, l.DialogsPinned.Premium, l.DialogsPinned.Default,
			l.PublicChannels.Premium, l.PublicChannels.Default, l.SavedGifs.Premium, l.SavedGifs.Default, l.FavedStickers.Premium, l.FavedStickers.Default)},
		{ID: "more_upload", Title: "Larger Uploads", Text: fmt.Sprintf(
			"Send files of up to %s each (free: %s).",
			premiumtext.FormatBytes(l.UploadMaxFileBytes.Premium), premiumtext.FormatBytes(l.UploadMaxFileBytes.Default))},
		{ID: "longer_texts", Title: "Longer Texts", Text: fmt.Sprintf(
			"A bio of up to %d characters (free: %d) and captions of up to %d (free: %d).",
			l.AboutLength.Premium, l.AboutLength.Default, l.CaptionLength.Premium, l.CaptionLength.Default)},
		{ID: "emoji_status", Title: "Emoji Status", Text: "Show an emoji next to your name."},
		{ID: "peer_colors", Title: "Profile Colors", Text: "Pick a color and a pattern for your name and profile."},
		{ID: "profile_badge", Title: "Premium Badge", Text: "A badge next to your name shows you support " + product + "."},
		{ID: "ai_compose", Title: "AI Tools", Text: fmt.Sprintf(
			"Rewrite and restyle your messages with AI, only with Premium. Save up to %d writing tones (free: %d).",
			l.AITones.Premium, l.AITones.Default)},
		{ID: "business", Title: product + " Business", Text: "Greeting and away messages, quick replies, opening hours and a location for your account."},
		{ID: "saved_tags", Title: "Message Tags", Text: "Tag messages in Saved Messages to find them faster."},
		{ID: "infinite_reactions", Title: "More Reactions", Text: fmt.Sprintf(
			"Put up to %d %s on a message (free: %d).", l.Reactions.Premium, reactions, l.Reactions.Default)},
		{ID: "voice_to_text", Title: "Voice-to-Text", Text: "Unlimited transcripts of voice messages. Without Premium you get a weekly trial."},
		{ID: "translations", Title: "Translation", Text: "Translate whole chats. Single messages are free for everyone."},
		{ID: "stories", Title: "Stories", Text: "Priority order, stealth mode, permanent view history and higher posting limits."},
		{ID: "support", Title: "Support the Server", Text: "Premium helps keep this " + product + " server running."},
	}
}
