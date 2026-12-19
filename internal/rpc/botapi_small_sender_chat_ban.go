package rpc

import (
	"context"
	"errors"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave3-small: banning channels as message senders in a supergroup or
// channel, as Telegram does: channels.editBanned with an InputPeerChannel
// participant and Bot API banChatSenderChat / unbanChatSenderChat. A banned
// channel cannot be used as send_as there, drops out of channels.getSendAs,
// shows in the kicked list of channels.getParticipants and in the admin log.

type senderChatBanService interface {
	SetSenderChatBanned(ctx context.Context, userID int64, req domain.SetChannelSenderChatBanRequest) (domain.SetChannelSenderChatBanResult, error)
	SenderChatBanned(ctx context.Context, channelID, senderChatID int64) (bool, error)
	ListBannedSenderChats(ctx context.Context, userID, channelID int64, limit int) ([]domain.ChannelBannedSenderChat, error)
	SenderChatChannels(ctx context.Context, ids []int64) ([]domain.Channel, error)
}

// senderChatChats draws banned sender channels as min chats.
func (r *Router) senderChatChats(ctx context.Context, userID int64, ids []int64) []tg.ChatClass {
	svc, ok := r.senderChatBans()
	if !ok || len(ids) == 0 {
		return nil
	}
	channels, err := svc.SenderChatChannels(ctx, ids)
	if err != nil {
		return nil
	}
	out := make([]tg.ChatClass, 0, len(channels))
	for _, ch := range channels {
		out = append(out, tgChannelChatMin(userID, ch))
	}
	return out
}

func (r *Router) senderChatBans() (senderChatBanService, bool) {
	svc, ok := r.deps.Channels.(senderChatBanService)
	return svc, ok
}

// senderChatBannedIn reports whether channel senderChatID is banned from
// sending in channelID.
func (r *Router) senderChatBannedIn(ctx context.Context, channelID, senderChatID int64) bool {
	svc, ok := r.senderChatBans()
	if !ok || channelID == 0 || senderChatID == 0 || channelID == senderChatID {
		return false
	}
	banned, err := svc.SenderChatBanned(ctx, channelID, senderChatID)
	return err == nil && banned
}

// setSenderChatBanned is the one write path for MTProto and the Bot API.
func (r *Router) setSenderChatBanned(ctx context.Context, userID, channelID, senderChatID int64, banned bool) (domain.SetChannelSenderChatBanResult, error) {
	svc, ok := r.senderChatBans()
	if !ok {
		return domain.SetChannelSenderChatBanResult{}, domain.ErrChannelInvalid
	}
	res, err := svc.SetSenderChatBanned(ctx, userID, domain.SetChannelSenderChatBanRequest{
		ChannelID:    channelID,
		SenderChatID: senderChatID,
		Banned:       banned,
		Date:         int(r.clock.Now().Unix()),
	})
	if err != nil {
		return res, err
	}
	if res.Changed {
		r.invalidateRPCProjectionForChannel(channelID)
	}
	return res, nil
}

// onChannelsEditBannedSenderChat is channels.editBanned on a channel
// participant: banned when view_messages is banned, otherwise unbanned.
func (r *Router) onChannelsEditBannedSenderChat(ctx context.Context, userID, channelID int64, input tg.InputPeerClass, rights tg.ChatBannedRights) (tg.UpdatesClass, error) {
	// The admin knows the sender channel from its messages in the chat, not
	// as a member: check the access hash against the channel row.
	ref, ok := input.(*tg.InputPeerChannel)
	if !ok || ref.ChannelID == 0 {
		return nil, peerIDInvalidErr()
	}
	sender := domain.Peer{Type: domain.PeerTypeChannel, ID: ref.ChannelID}
	if svc, ok := r.senderChatBans(); ok {
		channels, err := svc.SenderChatChannels(ctx, []int64{ref.ChannelID})
		if err != nil || len(channels) != 1 || channels[0].AccessHash != ref.AccessHash {
			return nil, peerIDInvalidErr()
		}
	}
	if sender.ID == channelID {
		return nil, tgerr400("PARTICIPANT_ID_INVALID")
	}
	res, err := r.setSenderChatBanned(ctx, userID, channelID, sender.ID, rights.ViewMessages)
	if err != nil {
		if errors.Is(err, domain.ErrChannelInvalid) {
			return nil, peerIDInvalidErr()
		}
		return nil, channelAdminErr(err)
	}
	return &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateChannel{ChannelID: channelID}},
		Chats:   []tg.ChatClass{tgChannelChatMin(userID, res.Channel)},
		Date:    int(r.clock.Now().Unix()),
	}, nil
}

// bannedSenderChatParticipants adds the banned sender channels to a
// channels.getParticipants kicked list (first page only, as they are few).
func (r *Router) bannedSenderChatParticipants(ctx context.Context, userID, channelID int64, offset int, out *tg.ChannelsChannelParticipants) {
	svc, ok := r.senderChatBans()
	if !ok || out == nil {
		return
	}
	bans, err := svc.ListBannedSenderChats(ctx, userID, channelID, 0)
	if err != nil || len(bans) == 0 {
		return
	}
	out.Count += len(bans)
	if offset > 0 {
		return
	}
	ids := make([]int64, 0, len(bans))
	for _, ban := range bans {
		out.Participants = append(out.Participants, tgChannelParticipantForUpdate(userID, domain.BannedSenderChatMember(ban)))
		ids = append(ids, ban.SenderChatID)
	}
	out.Chats = appendUniqueTGChats(out.Chats, r.senderChatChats(ctx, userID, ids)...)
}

// adminLogSenderChats are the chats of sender channels named in admin log
// events, so clients can draw them.
func (r *Router) adminLogSenderChats(ctx context.Context, userID int64, events []domain.ChannelAdminLogEvent) []tg.ChatClass {
	var ids []int64
	seen := map[int64]bool{}
	for _, event := range events {
		for _, member := range []*domain.ChannelMember{event.PrevParticipant, event.NewParticipant} {
			if member != nil && member.SenderChatID != 0 && !seen[member.SenderChatID] {
				seen[member.SenderChatID] = true
				ids = append(ids, member.SenderChatID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return r.senderChatChats(ctx, userID, ids)
}

// botAPISenderChatBanSet implements banChatSenderChat / unbanChatSenderChat.
func (r *Router) botAPISenderChatBanSet(ctx context.Context, botID, chatID, senderChatID int64, banned bool, privateErr string) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIAdminChannel(ctx, botID, chatID, privateErr)
	if err != nil {
		return false, err
	}
	sender, ok := botAPIPeerFromChatID(senderChatID)
	if !ok || sender.Type != domain.PeerTypeChannel || sender.ID == view.Channel.ID {
		return false, errors.New("PARTICIPANT_ID_INVALID")
	}
	if !domain.CanBanChannelMembers(view.Self) {
		return false, errors.New("CHAT_ADMIN_REQUIRED")
	}
	if _, err := r.setSenderChatBanned(ctx, botID, view.Channel.ID, sender.ID, banned); err != nil {
		if errors.Is(err, domain.ErrChannelInvalid) {
			return false, errors.New("PARTICIPANT_ID_INVALID")
		}
		if errors.Is(err, domain.ErrChannelAdminRequired) {
			return false, errors.New("CHAT_ADMIN_REQUIRED")
		}
		return false, err
	}
	return true, nil
}
