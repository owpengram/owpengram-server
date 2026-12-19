package rpc

import (
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave3-small: a banned sender channel cannot be used as send_as, leaves
// channels.getSendAs, shows in the kicked list and in the admin log.
func TestSenderChatBan(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	member := f.addMember(t, "15550009501")
	if _, err := f.users.SetPremiumUntil(f.ctx, member.ID, int(time.Now().Add(24*time.Hour).Unix())); err != nil {
		t.Fatal(err)
	}
	own, err := f.channels.CreateChannel(f.ctx, member.ID, domain.CreateChannelRequest{Title: "Member's channel", Broadcast: true, Date: 40})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	ownID := own.Channel.ID
	memberCtx := WithUserID(f.ctx, member.ID)
	to := domain.Peer{Type: domain.PeerTypeChannel, ID: f.channel.ID}
	asOwn := &tg.InputPeerChannel{ChannelID: ownID, AccessHash: own.Channel.AccessHash}
	if _, err := f.router.sendAsPeerFromInput(memberCtx, member.ID, to, asOwn); err != nil {
		t.Fatalf("send_as before ban: %v", err)
	}

	// Bot API: needs the ban right; a private chat or a non-channel sender fail.
	_, err = f.router.BotAPIBanChatSenderChat(f.ctx, f.bot.ID, f.chatID(), -botAPIChannelChatIDBase-ownID, 0)
	wantBotAPIErr(t, "ban without rights", err, "CHAT_ADMIN_REQUIRED")
	f.promoteBot(t, allBotAdminRights())
	_, err = f.router.BotAPIBanChatSenderChat(f.ctx, f.bot.ID, f.chatID(), member.ID, 0)
	wantBotAPIErr(t, "ban a user as sender chat", err, "PARTICIPANT_ID_INVALID")
	if ok, err := f.router.BotAPIBanChatSenderChat(f.ctx, f.bot.ID, f.chatID(), -botAPIChannelChatIDBase-ownID, 0); err != nil || !ok {
		t.Fatalf("ban = %v, %v", ok, err)
	}
	// Banning again is still a success, as in Telegram.
	if ok, err := f.router.BotAPIBanChatSenderChat(f.ctx, f.bot.ID, f.chatID(), -botAPIChannelChatIDBase-ownID, 0); err != nil || !ok {
		t.Fatalf("second ban = %v, %v", ok, err)
	}
	_, err = f.router.sendAsPeerFromInput(memberCtx, member.ID, to, asOwn)
	wantTGError(t, err, "SEND_AS_PEER_INVALID")

	ownerCtx := WithUserID(f.ctx, f.owner.ID)
	inputChannel := &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}
	out, err := f.router.onChannelsGetParticipants(ownerCtx, &tg.ChannelsGetParticipantsRequest{
		Channel: inputChannel, Filter: &tg.ChannelParticipantsKicked{}, Limit: 50,
	})
	if err != nil {
		t.Fatalf("getParticipants: %v", err)
	}
	list := out.(*tg.ChannelsChannelParticipants)
	found := false
	for _, p := range list.Participants {
		if banned, ok := p.(*tg.ChannelParticipantBanned); ok {
			if peer, ok := banned.Peer.(*tg.PeerChannel); ok && peer.ChannelID == ownID && banned.KickedBy == f.bot.ID && banned.BannedRights.ViewMessages {
				found = true
			}
		}
	}
	if !found || list.Count < 1 {
		t.Fatalf("kicked list = %+v", list)
	}
	chatFound := false
	for _, c := range list.Chats {
		if ch, ok := c.(*tg.Channel); ok && ch.ID == ownID {
			chatFound = true
		}
	}
	if !chatFound {
		t.Fatalf("kicked list chats = %+v", list.Chats)
	}

	// MTProto unban by the owner; the admin log has the ban and the unban.
	if _, err := f.router.onChannelsEditBanned(ownerCtx, &tg.ChannelsEditBannedRequest{
		Channel:      inputChannel,
		Participant:  &tg.InputPeerChannel{ChannelID: ownID, AccessHash: own.Channel.AccessHash},
		BannedRights: tg.ChatBannedRights{},
	}); err != nil {
		t.Fatalf("editBanned unban: %v", err)
	}
	if _, err := f.router.sendAsPeerFromInput(memberCtx, member.ID, to, asOwn); err != nil {
		t.Fatalf("send_as after unban: %v", err)
	}
	logs, err := f.router.onChannelsGetAdminLog(ownerCtx, &tg.ChannelsGetAdminLogRequest{Channel: inputChannel, Limit: 20})
	if err != nil {
		t.Fatalf("admin log: %v", err)
	}
	bans := 0
	for _, event := range logs.Events {
		if action, ok := event.Action.(*tg.ChannelAdminLogEventActionParticipantToggleBan); ok {
			if banned, ok := action.NewParticipant.(*tg.ChannelParticipantBanned); ok {
				if peer, ok := banned.Peer.(*tg.PeerChannel); ok && peer.ChannelID == ownID {
					bans++
				}
			}
			if left, ok := action.NewParticipant.(*tg.ChannelParticipantLeft); ok {
				if peer, ok := left.Peer.(*tg.PeerChannel); ok && peer.ChannelID == ownID {
					bans++
				}
			}
		}
	}
	if bans != 2 {
		t.Fatalf("admin log ban events = %d, events = %+v", bans, logs.Events)
	}

	// A member without the ban right cannot ban via MTProto.
	_, err = f.router.onChannelsEditBanned(memberCtx, &tg.ChannelsEditBannedRequest{
		Channel:      inputChannel,
		Participant:  &tg.InputPeerChannel{ChannelID: ownID, AccessHash: own.Channel.AccessHash},
		BannedRights: tg.ChatBannedRights{ViewMessages: true},
	})
	wantTGError(t, err, "CHAT_ADMIN_REQUIRED")
}
