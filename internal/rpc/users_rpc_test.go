package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func TestUsersGetUsersUsesSingleBatchLookupAndPreservesInputOrder(t *testing.T) {
	const (
		currentID = int64(1000000001)
		peerID    = int64(1000000002)
	)
	users := &countingMapUsersService{mapUsersService: mapUsersService{users: map[int64]domain.User{
		currentID: {ID: currentID, AccessHash: 101, FirstName: "Alice"},
		peerID:    {ID: peerID, AccessHash: 202, FirstName: "Bob"},
	}}}
	r := New(Config{}, Deps{Users: users}, zaptest.NewLogger(t), clock.System)

	got, err := r.onUsersGetUsers(WithUserID(context.Background(), currentID), []tg.InputUserClass{
		&tg.InputUserSelf{},
		&tg.InputUser{UserID: peerID, AccessHash: 202},
		&tg.InputUser{UserID: peerID, AccessHash: 999},
		&tg.InputUser{UserID: peerID},
		&tg.InputUser{UserID: currentID, AccessHash: 101},
		&tg.InputUserSelf{},
	})
	if err != nil {
		t.Fatalf("get users: %v", err)
	}
	if users.selfCalls != 1 || users.byIDsCalls != 1 || users.byIDCalls != 0 {
		t.Fatalf("lookups self=%d byIDs=%d byID=%d, want one Self, one ByIDs and no ByID", users.selfCalls, users.byIDsCalls, users.byIDCalls)
	}
	if len(users.lastByIDs) != 2 || users.lastByIDs[0] != peerID || users.lastByIDs[1] != currentID {
		t.Fatalf("ByIDs ids = %+v, want [%d %d]", users.lastByIDs, peerID, currentID)
	}
	if len(got) != 5 {
		t.Fatalf("users = %+v, want bad access_hash skipped and duplicate inputs preserved", got)
	}
	// 显式自己 ID（InputUser{UserID: currentID}，index 3）也必须带 self 标志——
	// 否则 self=false 的自己 user 会污染 DrKLO 账号缓存（Saved Messages 变身）。
	wantIDs := []int64{currentID, peerID, peerID, currentID, currentID}
	wantSelf := []bool{true, false, false, true, true}
	for i, item := range got {
		user, ok := item.(*tg.User)
		if !ok {
			t.Fatalf("user[%d] = %T, want *tg.User", i, item)
		}
		if user.ID != wantIDs[i] || user.Self != wantSelf[i] {
			t.Fatalf("user[%d] = id %d self %v, want id %d self %v", i, user.ID, user.Self, wantIDs[i], wantSelf[i])
		}
	}
}

func TestUsersGetUsersInputUserFromMessage(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 101, Phone: "15550001001", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	sender, err := userStore.Create(ctx, domain.User{AccessHash: 202, Phone: "15550001002", FirstName: "Sender"})
	if err != nil {
		t.Fatalf("create sender: %v", err)
	}
	mentioned, err := userStore.Create(ctx, domain.User{AccessHash: 303, Phone: "15550001003", FirstName: "Mentioned"})
	if err != nil {
		t.Fatalf("create mentioned: %v", err)
	}
	fwdAuthor, err := userStore.Create(ctx, domain.User{AccessHash: 404, Phone: "15550001004", FirstName: "FwdAuthor"})
	if err != nil {
		t.Fatalf("create fwdAuthor: %v", err)
	}
	joinedUser, err := userStore.Create(ctx, domain.User{AccessHash: 505, Phone: "15550001005", FirstName: "Joined"})
	if err != nil {
		t.Fatalf("create joinedUser: %v", err)
	}
	inviter, err := userStore.Create(ctx, domain.User{AccessHash: 606, Phone: "15550001006", FirstName: "Inviter"})
	if err != nil {
		t.Fatalf("create inviter: %v", err)
	}
	stranger, err := userStore.Create(ctx, domain.User{AccessHash: 707, Phone: "15550001007", FirstName: "Stranger"})
	if err != nil {
		t.Fatalf("create stranger: %v", err)
	}
	outsider, err := userStore.Create(ctx, domain.User{AccessHash: 808, Phone: "15550001008", FirstName: "Outsider"})
	if err != nil {
		t.Fatalf("create outsider: %v", err)
	}

	channelStore := memory.NewChannelStore()
	dialogStore := memory.NewDialogStore()
	msgStore := memory.NewMessageStore(dialogStore)
	r := New(Config{}, Deps{
		Users:    appusers.NewService(userStore),
		Channels: appchannels.NewService(channelStore),
		Messages: appmessages.NewService(msgStore, dialogStore),
	}, zaptest.NewLogger(t), clock.System)

	group, err := channelStore.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID,
		Title:         "Private Group",
		Megagroup:     true,
		Date:          100,
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	if _, err := channelStore.InviteToChannel(ctx, group.Channel.ID, owner.ID, []int64{sender.ID}, 101); err != nil {
		t.Fatalf("add sender: %v", err)
	}

	senderMsg, err := channelStore.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		ChannelID: group.Channel.ID,
		UserID:    sender.ID,
		RandomID:  1,
		Message:   "hello from sender",
		Date:      102,
	})
	if err != nil {
		t.Fatalf("send sender msg: %v", err)
	}

	mentionMsg, err := channelStore.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		ChannelID: group.Channel.ID,
		UserID:    owner.ID,
		RandomID:  2,
		Message:   "hi @user",
		Entities: []domain.MessageEntity{
			{Type: domain.MessageEntityMentionName, Offset: 3, Length: 5, UserID: mentioned.ID},
		},
		Date: 103,
	})
	if err != nil {
		t.Fatalf("send mention msg: %v", err)
	}

	hiddenFwdMsg, err := channelStore.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		ChannelID: group.Channel.ID,
		UserID:    owner.ID,
		RandomID:  3,
		Message:   "hidden forward",
		Forward: &domain.MessageForward{
			FromName: "Hidden Name",
			Date:     90,
		},
		Date: 104,
	})
	if err != nil {
		t.Fatalf("send hidden fwd msg: %v", err)
	}

	visibleFwdMsg, err := channelStore.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		ChannelID: group.Channel.ID,
		UserID:    owner.ID,
		RandomID:  4,
		Message:   "visible forward",
		Forward: &domain.MessageForward{
			From: domain.Peer{Type: domain.PeerTypeUser, ID: fwdAuthor.ID},
			Date: 91,
		},
		Date: 105,
	})
	if err != nil {
		t.Fatalf("send visible fwd msg: %v", err)
	}

	addMemberRes, err := channelStore.InviteToChannel(ctx, group.Channel.ID, owner.ID, []int64{joinedUser.ID, inviter.ID}, 106)
	if err != nil {
		t.Fatalf("add joinedUser and inviter: %v", err)
	}
	if _, err := channelStore.EditChannelAdmin(ctx, domain.EditChannelAdminRequest{
		ChannelID: group.Channel.ID,
		UserID:    owner.ID,
		MemberID:  inviter.ID,
		AdminRights: domain.ChannelAdminRights{
			InviteUsers: true,
			ChangeInfo:  true,
		},
		Date: 106,
	}); err != nil {
		t.Fatalf("promote inviter: %v", err)
	}
	invite, err := channelStore.ExportInvite(ctx, domain.ExportChannelInviteRequest{
		ChannelID: group.Channel.ID,
		UserID:    inviter.ID,
		Date:      106,
	})
	if err != nil {
		t.Fatalf("export invite: %v", err)
	}
	joinByLinkRes, err := channelStore.ImportInvite(ctx, domain.ImportChannelInviteRequest{
		UserID: outsider.ID,
		Hash:   invite.Invite.Hash,
		Date:   107,
	})
	if err != nil {
		t.Fatalf("join by link: %v", err)
	}
	editTitleRes, err := channelStore.EditChannelTitle(ctx, domain.EditChannelTitleRequest{
		ChannelID: group.Channel.ID,
		UserID:    inviter.ID,
		Title:     "Renamed Group",
		Date:      107,
	})
	if err != nil {
		t.Fatalf("edit channel title: %v", err)
	}

	// Broadcast post must not expose the admin's SenderUserID.
	broadcast, err := channelStore.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID,
		Title:         "Public Broadcast",
		Broadcast:     true,
		Date:          108,
	})
	if err != nil {
		t.Fatalf("create broadcast: %v", err)
	}
	broadcast.Channel, err = channelStore.SetChannelUsernameAdmin(ctx, broadcast.Channel.ID, "pubcast")
	if err != nil {
		t.Fatalf("set broadcast username: %v", err)
	}
	postMsg, err := channelStore.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		ChannelID: broadcast.Channel.ID,
		UserID:    owner.ID,
		RandomID:  5,
		Message:   "channel post",
		Date:      109,
	})
	if err != nil {
		t.Fatalf("send post: %v", err)
	}

	// Private DM message referencing a forwarded user.
	dmRes, err := msgStore.SendPrivateText(ctx, domain.SendPrivateTextRequest{
		SenderUserID:    sender.ID,
		RecipientUserID: owner.ID,
		RandomID:        6,
		Message:         "dm with forward",
		Forward: &domain.MessageForward{
			From: domain.Peer{Type: domain.PeerTypeUser, ID: fwdAuthor.ID},
			Date: 95,
		},
		Date: 110,
	})
	if err != nil {
		t.Fatalf("send dm: %v", err)
	}

	groupPeer := &tg.InputPeerChannel{ChannelID: group.Channel.ID, AccessHash: group.Channel.AccessHash}
	broadcastPeer := &tg.InputPeerChannel{ChannelID: broadcast.Channel.ID, AccessHash: broadcast.Channel.AccessHash}
	dmPeer := &tg.InputPeerUser{UserID: sender.ID, AccessHash: sender.AccessHash}

	t.Run("resolves sender, mention, forward, action, and dm refs", func(t *testing.T) {
		got, err := r.onUsersGetUsers(WithUserID(ctx, owner.ID), []tg.InputUserClass{
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: senderMsg.Message.ID, UserID: sender.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: mentionMsg.Message.ID, UserID: mentioned.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: visibleFwdMsg.Message.ID, UserID: fwdAuthor.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: addMemberRes.Message.ID, UserID: joinedUser.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: joinByLinkRes.Message.ID, UserID: inviter.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: editTitleRes.Message.ID, UserID: inviter.ID},
			&tg.InputUserFromMessage{Peer: dmPeer, MsgID: dmRes.RecipientMessage.ID, UserID: fwdAuthor.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: mentionMsg.Message.ID, UserID: owner.ID},
		})
		if err != nil {
			t.Fatalf("onUsersGetUsers: %v", err)
		}
		wantIDs := []int64{sender.ID, mentioned.ID, fwdAuthor.ID, joinedUser.ID, inviter.ID, inviter.ID, fwdAuthor.ID, owner.ID}
		wantSelf := []bool{false, false, false, false, false, false, false, true}
		if len(got) != len(wantIDs) {
			t.Fatalf("got %d users (%+v), want %d", len(got), got, len(wantIDs))
		}
		for i, item := range got {
			u, ok := item.(*tg.User)
			if !ok {
				t.Fatalf("user[%d] = %T, want *tg.User", i, item)
			}
			if u.ID != wantIDs[i] || u.Self != wantSelf[i] {
				t.Fatalf("user[%d] = id %d self %v, want id %d self %v", i, u.ID, u.Self, wantIDs[i], wantSelf[i])
			}
		}
	})

	t.Run("rejects unassociated, unauthorized, hidden, and broadcast sender refs", func(t *testing.T) {
		got, err := r.onUsersGetUsers(WithUserID(ctx, owner.ID), []tg.InputUserClass{
			// Unreferenced user in a readable message.
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: senderMsg.Message.ID, UserID: stranger.ID},
			// Hidden forward author must not match another user.
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: hiddenFwdMsg.Message.ID, UserID: fwdAuthor.ID},
			// Wrong access_hash on DM peer.
			&tg.InputUserFromMessage{Peer: &tg.InputPeerUser{UserID: sender.ID, AccessHash: 999999}, MsgID: dmRes.RecipientMessage.ID, UserID: fwdAuthor.ID},
			// Wrong access_hash on channel peer.
			&tg.InputUserFromMessage{Peer: &tg.InputPeerChannel{ChannelID: group.Channel.ID, AccessHash: 999999}, MsgID: senderMsg.Message.ID, UserID: sender.ID},
		})
		if err != nil {
			t.Fatalf("onUsersGetUsers: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("got %+v, want empty result for unauthorized/unassociated refs", got)
		}

		// Non-member cannot read private group message; subscriber cannot deanonymize broadcast post author.
		gotStranger, err := r.onUsersGetUsers(WithUserID(ctx, stranger.ID), []tg.InputUserClass{
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: senderMsg.Message.ID, UserID: sender.ID},
			&tg.InputUserFromMessage{Peer: broadcastPeer, MsgID: postMsg.Message.ID, UserID: owner.ID},
		})
		if err != nil {
			t.Fatalf("stranger onUsersGetUsers: %v", err)
		}
		if len(gotStranger) != 0 {
			t.Fatalf("stranger got %+v, want empty result", gotStranger)
		}
	})

	t.Run("skips invalid peer, missing msg_id, typed nil, and unauthorized session without panic", func(t *testing.T) {
		inputs := []tg.InputUserClass{
			(*tg.InputUserFromMessage)(nil),
			&tg.InputUserFromMessage{},
			&tg.InputUserFromMessage{Peer: (*tg.InputPeerUser)(nil), MsgID: 1, UserID: sender.ID},
			&tg.InputUserFromMessage{Peer: &tg.InputPeerEmpty{}, MsgID: 1, UserID: sender.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: 0, UserID: sender.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: -1, UserID: sender.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: domain.MaxMessageBoxID + 1, UserID: sender.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: 999999, UserID: sender.ID},
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: senderMsg.Message.ID, UserID: 0},
			&tg.InputUserFromMessage{Peer: &tg.InputPeerChannel{ChannelID: 999999, AccessHash: 1}, MsgID: 1, UserID: sender.ID},
			&tg.InputUserSelf{},
		}
		got, err := r.onUsersGetUsers(WithUserID(ctx, owner.ID), inputs)
		if err != nil {
			t.Fatalf("onUsersGetUsers: %v", err)
		}
		if len(got) != 1 || got[0].(*tg.User).ID != owner.ID {
			t.Fatalf("got %+v, want only self user", got)
		}

		// Unauthorized context must return empty without resolving anything.
		unauth, err := r.onUsersGetUsers(ctx, []tg.InputUserClass{
			&tg.InputUserFromMessage{Peer: groupPeer, MsgID: senderMsg.Message.ID, UserID: sender.ID},
		})
		if err != nil {
			t.Fatalf("unauth onUsersGetUsers: %v", err)
		}
		if len(unauth) != 0 {
			t.Fatalf("unauth got %+v, want empty", unauth)
		}
	})
}
