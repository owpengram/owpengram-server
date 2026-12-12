package rpc

import (
	"context"
	"encoding/json"
	"math"

	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Telegram "advanced chat management" (globalPrivacySettings):
//
//   - archive_and_mute_new_noncontact_peers: a new private chat started by a
//     non-contact goes to the Archive (folder 1) and is muted. Only Premium
//     users may turn it on, unless app config autoarchive_setting_available
//     is true (AUTOARCHIVE_NOT_AVAILABLE otherwise).
//   - keep_archived_unmuted: when off, an archived chat that is not muted
//     returns to the main list when it gets a new message.
//   - keep_archived_folders: when on, an unmuted archived chat that is always
//     included in or pinned to a chat folder stays archived. Ignored when
//     keep_archived_unmuted is on.
//
// Muted archived chats always stay archived. Applied to incoming private
// messages; the folder/mute change reaches clients as durable
// updateFolderPeers / updateNotifySettings.

const autoarchiveSettingAvailableKey = "autoarchive_setting_available"

func autoarchiveNotAvailableErr() error { return tgerr400("AUTOARCHIVE_NOT_AVAILABLE") }

// autoarchiveSettingAvailable reads autoarchive_setting_available from the
// app config the user gets (false when missing or unreadable).
func (r *Router) autoarchiveSettingAvailable(ctx context.Context, userID int64) bool {
	if r.deps.Help == nil {
		return false
	}
	cfg, _, err := r.deps.Help.GetAppConfig(ctx, userID, 0)
	if err != nil || len(cfg.JSON) == 0 {
		return false
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return false
	}
	var available bool
	if raw, ok := values[autoarchiveSettingAvailableKey]; ok && json.Unmarshal(raw, &available) == nil {
		return available
	}
	return false
}

// archiveAndMuteAllowed reports whether userID may use
// archive_and_mute_new_noncontact_peers.
func (r *Router) archiveAndMuteAllowed(ctx context.Context, userID int64) bool {
	return r.userIsPremium(ctx, userID) || r.autoarchiveSettingAvailable(ctx, userID)
}

// applyIncomingPrivateArchivePolicyAsync runs the archive rules for the
// recipient of a freshly sent private message off the sender's RPC path.
func (r *Router) applyIncomingPrivateArchivePolicyAsync(ctx context.Context, res domain.SendPrivateTextResult) {
	if r == nil || res.Duplicate || res.RecipientMessage.ID <= 0 || res.RecipientMessage.Out {
		return
	}
	if r.deps.Dialogs == nil {
		return
	}
	if r.archivePolicyQueue == nil {
		r.applyIncomingPrivateArchivePolicy(ctx, res)
		return
	}
	r.archivePolicyQueue.Enqueue(ctx, func(jobCtx context.Context) {
		r.applyIncomingPrivateArchivePolicy(jobCtx, res)
	})
}

func (r *Router) applyIncomingPrivateArchivePolicy(ctx context.Context, res domain.SendPrivateTextResult) {
	recipientID := res.RecipientMessage.OwnerUserID
	peer := res.RecipientMessage.Peer
	if recipientID == 0 || peer.Type != domain.PeerTypeUser || peer.ID == 0 || peer.ID == recipientID {
		return
	}
	settings, err := r.cachedAccountSettings(ctx, recipientID)
	if err != nil {
		return
	}
	gp := settings.GlobalPrivacy
	if !gp.ArchiveAndMuteNewNoncontactPeers && gp.KeepArchivedUnmuted {
		return // nothing can move
	}
	list, err := r.deps.Dialogs.GetPeerDialogs(ctx, recipientID, []domain.Peer{peer})
	if err != nil {
		r.log.Warn("archive policy: load dialog", zap.Int64("user_id", recipientID), zap.Error(err))
		return
	}
	var dialog domain.Dialog
	found := false
	for _, d := range list.Dialogs {
		if d.Peer == peer {
			dialog, found = d, true
			break
		}
	}
	if !found {
		return
	}
	if dialog.FolderID != domain.DialogArchiveFolderID {
		if gp.ArchiveAndMuteNewNoncontactPeers && r.isNewNoncontactPrivateChat(ctx, recipientID, peer, res.RecipientMessage.ID) &&
			r.archiveAndMuteAllowed(ctx, recipientID) {
			r.archiveAndMuteNewChat(ctx, recipientID, peer)
		}
		return
	}
	if gp.KeepArchivedUnmuted || r.dialogMutedForArchive(ctx, recipientID, peer) {
		return
	}
	if gp.KeepArchivedFolders && r.peerKeptByDialogFolder(ctx, recipientID, peer) {
		return
	}
	r.moveDialogToFolder(ctx, recipientID, peer, domain.DialogMainFolderID)
}

// isNewNoncontactPrivateChat: the message is the first one the recipient has
// in this chat and the sender isn't in the recipient's contacts (service
// account and bots excluded).
func (r *Router) isNewNoncontactPrivateChat(ctx context.Context, recipientID int64, peer domain.Peer, messageID int) bool {
	if peer.ID == domain.OfficialSystemUserID || r.deps.Messages == nil || r.deps.Users == nil {
		return false
	}
	sender, found, err := r.deps.Users.ByID(ctx, recipientID, peer.ID)
	if err != nil || !found || sender.Contact || sender.Bot || sender.Deleted {
		return false
	}
	earlier, err := r.deps.Messages.GetHistory(ctx, recipientID, domain.MessageFilter{
		HasPeer:   true,
		Peer:      peer,
		MaxID:     messageID,
		CountOnly: true,
	})
	if err != nil {
		return false
	}
	return earlier.Count == 0
}

func (r *Router) dialogMutedForArchive(ctx context.Context, userID int64, peer domain.Peer) bool {
	svc, ok := r.accountNotifySvc()
	if !ok {
		return false
	}
	now := int(r.clock.Now().Unix())
	settings, err := svc.PeerNotifySettings(ctx, userID, []domain.Peer{peer})
	if err != nil {
		return true // fail closed: never unarchive on an unknown mute state
	}
	if s, ok := settings[peer]; ok && s.MuteUntil != nil {
		return *s.MuteUntil > now
	}
	def, err := svc.GetNotifySettings(ctx, userID, domain.NotifyScope{Kind: domain.NotifyScopeUsers})
	if err != nil {
		return true
	}
	return def.MuteUntil != nil && *def.MuteUntil > now
}

// peerKeptByDialogFolder reports whether peer is always included in or pinned
// to one of the user's chat folders (keep_archived_folders).
func (r *Router) peerKeptByDialogFolder(ctx context.Context, userID int64, peer domain.Peer) bool {
	folders, err := r.deps.Dialogs.GetDialogFolders(ctx, userID)
	if err != nil {
		return true // fail closed: keep it archived
	}
	for _, folder := range folders.Folders {
		for _, p := range folder.IncludePeers {
			if p.Peer == peer {
				return true
			}
		}
		for _, p := range folder.PinnedPeers {
			if p.Peer == peer {
				return true
			}
		}
	}
	return false
}

func (r *Router) moveDialogToFolder(ctx context.Context, userID int64, peer domain.Peer, folderID int) bool {
	updates := []domain.FolderPeerUpdate{{Peer: peer, FolderID: folderID}}
	if err := r.deps.Dialogs.EditPeerFolders(ctx, userID, updates); err != nil {
		r.log.Warn("archive policy: edit peer folder", zap.Int64("user_id", userID), zap.Error(err))
		return false
	}
	event := domain.UpdateEvent{
		Type:        domain.UpdateEventFolderPeers,
		FolderPeers: updates,
		PtsCount:    1,
		Date:        int(r.clock.Now().Unix()),
	}
	if r.deps.Updates != nil {
		var zeroAuthKeyID [8]byte
		recorded, _, err := r.deps.Updates.RecordFolderPeers(ctx, zeroAuthKeyID, userID, updates, zeroAuthKeyID, 0)
		if err != nil {
			r.log.Warn("archive policy: record folder peers", zap.Int64("user_id", userID), zap.Error(err))
			return true
		}
		event = recorded
	}
	if out := tgUpdateForOutboxEvent(event); out != nil {
		r.pushUserUpdatesIfNoReliableDispatch(ctx, userID, out)
	}
	return true
}

func (r *Router) archiveAndMuteNewChat(ctx context.Context, userID int64, peer domain.Peer) {
	if !r.moveDialogToFolder(ctx, userID, peer, domain.DialogArchiveFolderID) {
		return
	}
	svc, ok := r.accountNotifySvc()
	if !ok {
		return
	}
	scope := domain.NotifyScope{Kind: domain.NotifyScopePeer, Peer: peer}
	settings, err := svc.GetNotifySettings(ctx, userID, scope)
	if err != nil {
		return
	}
	forever := math.MaxInt32
	settings.MuteUntil = &forever
	if err := svc.SaveNotifySettings(ctx, userID, scope, settings); err != nil {
		r.log.Warn("archive policy: mute new chat", zap.Int64("user_id", userID), zap.Error(err))
		return
	}
	r.notifySettings.Delete(userID)
	if r.deps.Updates != nil {
		var zeroAuthKeyID [8]byte
		event, _, err := r.deps.Updates.RecordNotifySettings(ctx, zeroAuthKeyID, userID, peer, 0, settings, zeroAuthKeyID, 0)
		if err != nil {
			r.log.Warn("archive policy: record notify settings", zap.Int64("user_id", userID), zap.Error(err))
			return
		}
		if out := tgUpdateForOutboxEvent(event); out != nil {
			r.pushUserUpdatesIfNoReliableDispatch(ctx, userID, out)
		}
		return
	}
	r.pushUserUpdates(ctx, userID, &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateNotifySettings{
			Peer:           tgNotifyPeer(scope),
			NotifySettings: *tgScopeNotifySettings(scope, &settings),
		}},
		Users: []tg.UserClass{},
		Chats: []tg.ChatClass{},
		Date:  int(r.clock.Now().Unix()),
	})
}
