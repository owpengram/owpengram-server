package rpc

import (
	"context"
	"sync"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/proto"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type recordedUserPush struct {
	userID           int64
	excludeSessionID int64
	msg              tg.UpdatesClass
}

// pushRecordingSessions keeps every PushToUser* call (captureSessions keeps
// only the last one).
type pushRecordingSessions struct {
	*captureSessions
	mu     sync.Mutex
	pushes []recordedUserPush
}

func (s *pushRecordingSessions) PushToUserExceptAuthKeySession(ctx context.Context, userID int64, excludeAuthKeyID [8]byte, excludeSessionID int64, t proto.MessageType, msg tg.UpdatesClass) (int, error) {
	s.mu.Lock()
	s.pushes = append(s.pushes, recordedUserPush{userID: userID, excludeSessionID: excludeSessionID, msg: msg})
	s.mu.Unlock()
	return s.captureSessions.PushToUserExceptAuthKeySession(ctx, userID, excludeAuthKeyID, excludeSessionID, t, msg)
}

// editChannelMessageFor returns the updateEditChannelMessage for channelID
// pushed to userID, with the exclude-session id of that push.
func (s *pushRecordingSessions) editChannelMessageFor(userID, channelID int64) (*tg.Message, int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, push := range s.pushes {
		if push.userID != userID {
			continue
		}
		updates, ok := push.msg.(*tg.Updates)
		if !ok {
			continue
		}
		for _, update := range updates.Updates {
			edit, ok := update.(*tg.UpdateEditChannelMessage)
			if !ok {
				continue
			}
			msg, ok := edit.Message.(*tg.Message)
			if !ok {
				continue
			}
			if peer, ok := msg.PeerID.(*tg.PeerChannel); ok && peer.ChannelID == channelID {
				return msg, push.excludeSessionID, true
			}
		}
	}
	return nil, 0, false
}

// TestEditBroadcastPostEditsDiscussionCopy: editing a channel post edits its
// automatic copy in the linked discussion group too (stored text/entities/edit
// date) and pushes updateEditChannelMessage for the group to its members,
// including the editor's own device (its RPC result covers only the post).
func TestEditBroadcastPostEditsDiscussionCopy(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, _ := userStore.Create(ctx, domain.User{AccessHash: 71, Phone: "15550007101", FirstName: "Owner"})
	member, _ := userStore.Create(ctx, domain.User{AccessHash: 72, Phone: "15550007102", FirstName: "Member"})
	channelStore := memory.NewChannelStore()
	channelService := appchannels.NewService(channelStore)
	sessions := &pushRecordingSessions{captureSessions: &captureSessions{}}
	r := New(Config{}, Deps{
		Users:    appusers.NewService(userStore),
		Channels: channelService,
		Sessions: sessions,
	}, zaptest.NewLogger(t), clock.System)
	broadcast, err := channelService.CreateChannel(ctx, owner.ID, domain.CreateChannelRequest{Title: "Edit Source", Broadcast: true, Date: 1700007101})
	if err != nil {
		t.Fatalf("create broadcast: %v", err)
	}
	group, err := channelService.CreateMegagroupFromCreateChat(ctx, owner.ID, domain.CreateChannelRequest{
		Title: "Edit Discussion", MemberUserIDs: []int64{member.ID}, Date: 1700007102,
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	if ok, err := r.onChannelsSetDiscussionGroup(WithUserID(ctx, owner.ID), &tg.ChannelsSetDiscussionGroupRequest{
		Broadcast: &tg.InputChannel{ChannelID: broadcast.Channel.ID, AccessHash: broadcast.Channel.AccessHash},
		Group:     &tg.InputChannel{ChannelID: group.Channel.ID, AccessHash: group.Channel.AccessHash},
	}); err != nil || !ok {
		t.Fatalf("set discussion group = %v, %v", ok, err)
	}
	inputBroadcast := &tg.InputPeerChannel{ChannelID: broadcast.Channel.ID, AccessHash: broadcast.Channel.AccessHash}
	sent, err := r.onMessagesSendMessage(WithUserID(ctx, owner.ID), &tg.MessagesSendMessageRequest{
		Peer: inputBroadcast, Message: "Merry Christmas", RandomID: 7101001,
	})
	if err != nil {
		t.Fatalf("send post: %v", err)
	}
	var postID int
	for _, update := range sent.(*tg.Updates).Updates {
		if msg, ok := update.(*tg.UpdateNewChannelMessage); ok {
			postID = msg.Message.(*tg.Message).ID
		}
	}
	if postID == 0 {
		t.Fatalf("send post updates = %#v, want a new channel message", sent)
	}
	discussion, err := channelService.GetDiscussionMessage(ctx, owner.ID, broadcast.Channel.ID, postID)
	if err != nil || len(discussion.Messages) == 0 {
		t.Fatalf("discussion message = %+v err %v", discussion, err)
	}
	copyID := discussion.Messages[0].ID

	editedText := "Merry Christmas\n\nJoin the chat"
	edit := &tg.MessagesEditMessageRequest{Peer: inputBroadcast, ID: postID}
	edit.SetMessage(editedText)
	edit.SetEntities([]tg.MessageEntityClass{&tg.MessageEntityTextURL{Offset: 17, Length: 13, URL: "https://example.org/chat"}})
	// The editing device has a live session: the post fan-out excludes it.
	editCtx := WithSessionID(WithUserID(ctx, owner.ID), 4242)
	if _, err := r.onMessagesEditMessage(editCtx, edit); err != nil {
		t.Fatalf("edit post: %v", err)
	}

	history, err := channelService.GetHistory(ctx, member.ID, domain.ChannelHistoryFilter{ChannelID: group.Channel.ID, Limit: 20})
	if err != nil {
		t.Fatalf("group history: %v", err)
	}
	var stored *domain.ChannelMessage
	for i := range history.Messages {
		if history.Messages[i].ID == copyID {
			stored = &history.Messages[i]
		}
	}
	if stored == nil {
		t.Fatalf("discussion copy %d missing from group history", copyID)
	}
	if stored.Body != editedText || len(stored.Entities) != 1 || stored.Entities[0].URL != "https://example.org/chat" || stored.EditDate == 0 {
		t.Fatalf("discussion copy after edit = body %q entities %+v edit_date %d, want the edited post", stored.Body, stored.Entities, stored.EditDate)
	}

	for _, userID := range []int64{member.ID, owner.ID} {
		msg, excludeSession, ok := sessions.editChannelMessageFor(userID, group.Channel.ID)
		if !ok {
			t.Fatalf("user %d got no updateEditChannelMessage for the discussion group", userID)
		}
		if msg.ID != copyID || msg.Message != editedText || msg.EditDate == 0 {
			t.Fatalf("user %d discussion edit = id %d %q edit_date %d, want copy %d with edited text", userID, msg.ID, msg.Message, msg.EditDate, copyID)
		}
		if excludeSession != 0 {
			t.Fatalf("discussion copy push excluded session %d, want no exclusion (editor needs it too)", excludeSession)
		}
	}
}
