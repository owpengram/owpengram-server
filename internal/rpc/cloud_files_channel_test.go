package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type staticCloudFilesService struct {
	posts []domain.CloudFilesPost
}

func (s staticCloudFilesService) CloudFilesPosts(context.Context) ([]domain.CloudFilesPost, bool) {
	return append([]domain.CloudFilesPost(nil), s.posts...), len(s.posts) > 0
}

func newCloudFilesTestRouter(t *testing.T, posts []domain.CloudFilesPost) (*Router, context.Context) {
	t.Helper()
	ctx := context.Background()
	users := memory.NewUserStore()
	viewer, err := users.Create(ctx, domain.User{AccessHash: 11, Phone: "15550001001", FirstName: "Viewer"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	r := New(Config{}, Deps{
		Account:    newForumNotifyTestAccount(),
		Users:      appusers.NewService(users),
		Channels:   appchannels.NewService(memory.NewChannelStore()),
		CloudFiles: staticCloudFilesService{posts: posts},
	}, zaptest.NewLogger(t), clock.System)
	return r, WithUserID(ctx, viewer.ID)
}

func cloudFilesTestPosts() []domain.CloudFilesPost {
	return []domain.CloudFilesPost{
		{ID: 2949, Date: 1765843200, Text: `{"version":1,"dictionaries":[]}`},
		{ID: 4001, Date: 1765843200, Document: &domain.Document{
			ID:            901,
			AccessHash:    902,
			FileReference: []byte{1, 2, 3},
			Date:          1765843200,
			MimeType:      "application/zip",
			Size:          4321,
			DCID:          2,
			Attributes:    []domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: "uk_UA"}},
		}},
	}
}

func TestCloudFilesChannelResolveAndGetMessages(t *testing.T) {
	r, ctx := newCloudFilesTestRouter(t, cloudFilesTestPosts())

	for _, username := range []string{"tdhbcfiles", "TdhbcFiles"} {
		result, method := dispatchExactLayerRPCTest(t, r, ctx, tlprofile.Profile236, &tg.ContactsResolveUsernameRequest{Username: username})
		if method != "contacts.resolveUsername" {
			t.Fatalf("method = %q", method)
		}
		resolved, ok := dispatchCanonicalValue(result).(*tg.ContactsResolvedPeer)
		if !ok {
			t.Fatalf("resolve %q = %T", username, dispatchCanonicalValue(result))
		}
		peer, ok := resolved.Peer.(*tg.PeerChannel)
		if !ok || peer.ChannelID != domain.CloudFilesChannelID || len(resolved.Chats) != 1 {
			t.Fatalf("resolve %q = %+v", username, resolved)
		}
		channel, ok := resolved.Chats[0].(*tg.Channel)
		if !ok || channel.ID != domain.CloudFilesChannelID || !channel.Broadcast || !channel.Left || channel.Min {
			t.Fatalf("channel = %#v", resolved.Chats[0])
		}
		if hash, ok := channel.GetAccessHash(); !ok || hash != domain.CloudFilesChannelAccessHash {
			t.Fatalf("access hash = %d, %v", hash, ok)
		}
		if name, _ := channel.GetUsername(); name != domain.CloudFilesChannelUsername {
			t.Fatalf("username = %q", name)
		}
	}

	result, method := dispatchExactLayerRPCTest(t, r, ctx, tlprofile.Profile236, &tg.ChannelsGetMessagesRequest{
		Channel: &tg.InputChannel{ChannelID: domain.CloudFilesChannelID, AccessHash: domain.CloudFilesChannelAccessHash},
		ID: []tg.InputMessageClass{
			&tg.InputMessageID{ID: 4001},
			&tg.InputMessageID{ID: 2949},
			&tg.InputMessageID{ID: 3223},
		},
	})
	if method != "channels.getMessages" {
		t.Fatalf("method = %q", method)
	}
	messages, ok := dispatchCanonicalValue(result).(*tg.MessagesMessages)
	if !ok || len(messages.Messages) != 3 || len(messages.Chats) != 1 {
		t.Fatalf("getMessages = %#v", dispatchCanonicalValue(result))
	}
	file, ok := messages.Messages[0].(*tg.Message)
	if !ok || file.ID != 4001 || !file.Post {
		t.Fatalf("file post = %#v", messages.Messages[0])
	}
	if peer, ok := file.PeerID.(*tg.PeerChannel); !ok || peer.ChannelID != domain.CloudFilesChannelID {
		t.Fatalf("file post peer = %#v", file.PeerID)
	}
	media, ok := file.Media.(*tg.MessageMediaDocument)
	if !ok {
		t.Fatalf("file post media = %#v", file.Media)
	}
	doc, ok := media.Document.(*tg.Document)
	if !ok || doc.ID != 901 || doc.AccessHash != 902 || doc.Size != 4321 || doc.DCID != 2 {
		t.Fatalf("document = %#v", media.Document)
	}
	var fileName string
	for _, attr := range doc.Attributes {
		if a, ok := attr.(*tg.DocumentAttributeFilename); ok {
			fileName = a.FileName
		}
	}
	if fileName != "uk_UA" {
		t.Fatalf("file name = %q", fileName)
	}
	text, ok := messages.Messages[1].(*tg.Message)
	if !ok || text.ID != 2949 || text.Message != `{"version":1,"dictionaries":[]}` || text.Media != nil {
		t.Fatalf("manifest post = %#v", messages.Messages[1])
	}
	if empty, ok := messages.Messages[2].(*tg.MessageEmpty); !ok || empty.ID != 3223 {
		t.Fatalf("absent post = %#v", messages.Messages[2])
	}
}

func TestCloudFilesChannelOffOrForeignFallsThrough(t *testing.T) {
	r, ctx := newCloudFilesTestRouter(t, nil)
	if _, err := r.onContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: "tdhbcfiles"}); !tgerr.Is(err, "USERNAME_NOT_OCCUPIED") {
		t.Fatalf("resolve without posts err = %v, want USERNAME_NOT_OCCUPIED", err)
	}
	if _, err := r.onChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
		Channel: &tg.InputChannel{ChannelID: domain.CloudFilesChannelID, AccessHash: domain.CloudFilesChannelAccessHash},
		ID:      []tg.InputMessageClass{&tg.InputMessageID{ID: 2949}},
	}); err == nil {
		t.Fatal("getMessages without posts answered from the cloud files channel")
	}

	r, ctx = newCloudFilesTestRouter(t, cloudFilesTestPosts())
	if _, err := r.onChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
		Channel: &tg.InputChannel{ChannelID: domain.CloudFilesChannelID, AccessHash: domain.CloudFilesChannelAccessHash + 1},
		ID:      []tg.InputMessageClass{&tg.InputMessageID{ID: 2949}},
	}); err == nil {
		t.Fatal("getMessages with a wrong access hash answered from the cloud files channel")
	}
}
