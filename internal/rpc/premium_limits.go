package rpc

import (
	"context"
	"unicode/utf8"

	"telesrv/internal/domain"
)

// This file holds the rpc-side checks of the two-tier (free / Premium)
// limits in domain.CurrentPremiumLimits. Each check looks up Premium only
// when the free-tier limit is exceeded, so the common path costs nothing.

// premiumLimitExceeded reports whether value is above the limit of pair that
// applies to userID, looking Premium up only past the free tier.
func (r *Router) premiumLimitExceeded(ctx context.Context, userID int64, pair domain.PremiumLimitPair, value int) bool {
	if value <= pair.Default {
		return false
	}
	if value > pair.Max() {
		return true
	}
	return !r.userIsPremium(ctx, userID)
}

// checkMediaCaptionLength enforces caption_length_limit_* on a media
// caption: MEDIA_CAPTION_TOO_LONG above the sender's tier. Bots never have
// Premium, so they get the free tier (Telegram's 1024 for bots).
func (r *Router) checkMediaCaptionLength(ctx context.Context, userID int64, caption string) error {
	limits := domain.CurrentPremiumLimits().CaptionLength
	n := utf8.RuneCountInString(caption)
	if n <= limits.Default {
		return nil
	}
	if r.premiumLimitExceeded(ctx, userID, limits, n) {
		return mediaCaptionTooLongErr()
	}
	return nil
}

// checkDialogFilterLimits enforces dialog_filters_limit_* (number of
// folders; DIALOG_FILTERS_TOO_MUCH when creating one more) and
// dialog_filters_chats_limit_* (pinned+included chats, and excluded chats,
// in one folder; FILTER_INCLUDE_TOO_MUCH) on messages.updateDialogFilter.
// Only growth is refused: a folder already above the limit (Premium
// expired) can still be edited as long as it does not get bigger, and
// existing folders stay editable whatever their number.
func (r *Router) checkDialogFilterLimits(ctx context.Context, userID int64, folder domain.DialogFolder) error {
	if r.deps.Dialogs == nil {
		return nil
	}
	limits := domain.CurrentPremiumLimits()
	list, err := r.deps.Dialogs.GetDialogFolders(ctx, userID)
	if err != nil {
		return internalErr()
	}
	var existing *domain.DialogFolder
	custom := 0
	for i := range list.Folders {
		if list.Folders[i].ID < domain.DialogCustomFolderMinID {
			continue
		}
		custom++
		if list.Folders[i].ID == folder.ID {
			existing = &list.Folders[i]
		}
	}
	if existing == nil && r.premiumLimitExceeded(ctx, userID, limits.DialogFilters, custom+1) {
		return dialogFiltersTooMuchErr()
	}
	included := len(folder.PinnedPeers) + len(folder.IncludePeers)
	excluded := len(folder.ExcludePeers)
	prevIncluded, prevExcluded := 0, 0
	if existing != nil {
		prevIncluded = len(existing.PinnedPeers) + len(existing.IncludePeers)
		prevExcluded = len(existing.ExcludePeers)
	}
	if included > prevIncluded && r.premiumLimitExceeded(ctx, userID, limits.DialogFiltersChats, included) {
		return filterIncludeTooMuchErr()
	}
	if excluded > prevExcluded && r.premiumLimitExceeded(ctx, userID, limits.DialogFiltersChats, excluded) {
		return filterIncludeTooMuchErr()
	}
	return nil
}

// checkSavedDialogPinLimit enforces saved_dialogs_pinned_limit_* when
// pinning one more Saved Messages chat (PINNED_TOO_MUCH). Re-pinning an
// already pinned chat is free; the store keeps its own hard cap.
func (r *Router) checkSavedDialogPinLimit(ctx context.Context, userID int64, peer domain.Peer) error {
	limits := domain.CurrentPremiumLimits().SavedDialogsPinned
	if limits.Default >= domain.MaxPinnedSavedDialogs {
		return nil
	}
	list, err := r.deps.Messages.GetPinnedSavedDialogs(ctx, userID)
	if err != nil {
		return internalErr()
	}
	for _, dialog := range list.Dialogs {
		if dialog.Peer == peer {
			return nil
		}
	}
	if r.premiumLimitExceeded(ctx, userID, limits, len(list.Dialogs)+1) {
		return savedPinnedTooMuchErr()
	}
	return nil
}

// checkEditedCaptionLength enforces caption_length_limit_* on
// messages.editMessage. Text messages keep the plain 4096 text limit; the
// caption limit applies when the edit carries new media or the edited
// (or scheduled) message already has media. The message is only looked up
// when the new text is over the editor's caption limit.
func (r *Router) checkEditedCaptionLength(ctx context.Context, userID int64, peer domain.Peer, id int, message string, newMedia, scheduled bool) error {
	limits := domain.CurrentPremiumLimits().CaptionLength
	n := utf8.RuneCountInString(message)
	if n <= limits.Default || !r.premiumLimitExceeded(ctx, userID, limits, n) {
		return nil
	}
	if newMedia || r.editedMessageHasMedia(ctx, userID, peer, id, scheduled) {
		return mediaCaptionTooLongErr()
	}
	return nil
}

// editedMessageHasMedia reports whether the message an edit targets carries
// captioned media (a photo or a file; a link preview is not a caption). Lookup failures report false and leave the error to the edit path.
func (r *Router) editedMessageHasMedia(ctx context.Context, userID int64, peer domain.Peer, id int, scheduled bool) bool {
	if id <= 0 || r.deps.Messages == nil && r.deps.Channels == nil {
		return false
	}
	if scheduled {
		scheduledSvc, ok := r.deps.Messages.(scheduledMessagesService)
		if r.deps.Messages == nil || !ok {
			return false
		}
		list, err := scheduledSvc.GetScheduledMessages(ctx, userID, domain.ScheduledMessageFilter{
			OwnerUserID: userID,
			Peer:        peer,
			IDs:         []int{id},
			Limit:       1,
		})
		if err != nil {
			return false
		}
		for _, msg := range list.Messages {
			if msg.ID == id {
				return mediaHasCaption(msg.Media)
			}
		}
		return false
	}
	switch peer.Type {
	case domain.PeerTypeChannel:
		if r.deps.Channels == nil {
			return false
		}
		history, err := r.deps.Channels.GetHistory(ctx, userID, domain.ChannelHistoryFilter{
			ChannelID: peer.ID,
			Limit:     1,
			MaxID:     id,
			MinID:     id - 1,
		})
		if err != nil || len(history.Messages) != 1 || history.Messages[0].ID != id {
			return false
		}
		return mediaHasCaption(history.Messages[0].Media)
	case domain.PeerTypeUser:
		if r.deps.Messages == nil {
			return false
		}
		msg, ok, err := r.lookupOwnerMessage(ctx, userID, id)
		if err != nil || !ok || msg.Peer != peer {
			return false
		}
		return mediaHasCaption(msg.Media)
	}
	return false
}

// mediaHasCaption reports whether a message with this media shows its text
// as a media caption: photos and files (video, audio, GIF, document).
func mediaHasCaption(media *domain.MessageMedia) bool {
	return media != nil && (media.Kind == domain.MessageMediaKindPhoto || media.Kind == domain.MessageMediaKindDocument)
}
