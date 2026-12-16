package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
)

// The cloud files channel (domain.CloudFilesChannelID, @tdhbcfiles) is how
// Telegram Desktop gets its optional emoji sets and spellchecker dictionaries:
// MTP::ResolveChannel resolves the username, then channels.getMessages asks
// for one post id and the client downloads the post's document through
// upload.getFile (mtproto/dedicated_file_loader.cpp); the dictionaries
// manifest is the text of a post. Only those two requests are answered here,
// from the startup seed; the channel is not a row in the channels table.

func (r *Router) cloudFilesPosts(ctx context.Context) ([]domain.CloudFilesPost, bool) {
	if r.deps.CloudFiles == nil {
		return nil, false
	}
	posts, ok := r.deps.CloudFiles.CloudFilesPosts(ctx)
	return posts, ok && len(posts) > 0
}

func cloudFilesChannel() domain.Channel {
	return domain.Channel{
		ID:         domain.CloudFilesChannelID,
		AccessHash: domain.CloudFilesChannelAccessHash,
		Title:      branding.ProductName() + " " + domain.CloudFilesChannelTitle,
		Username:   domain.CloudFilesChannelUsername,
		Broadcast:  true,
		Verified:   true,
		Date:       cloudFilesChannelDate,
	}
}

// cloudFilesChannelDate is the channel's fixed creation date.
const cloudFilesChannelDate = 1765843200

func tgCloudFilesChat(viewerUserID int64) tg.ChatClass {
	return tgChannel(viewerUserID, cloudFilesChannel(), &domain.ChannelMember{
		ChannelID: domain.CloudFilesChannelID,
		UserID:    viewerUserID,
		Role:      domain.ChannelRoleMember,
		Status:    domain.ChannelMemberLeft,
	})
}

// cloudFilesResolvedPeer answers contacts.resolveUsername for the channel's
// handle while the channel has posts.
func (r *Router) cloudFilesResolvedPeer(ctx context.Context, viewerUserID int64, username string) (*tg.ContactsResolvedPeer, bool) {
	if !domain.IsCloudFilesChannelUsername(username) {
		return nil, false
	}
	if _, ok := r.cloudFilesPosts(ctx); !ok {
		return nil, false
	}
	return &tg.ContactsResolvedPeer{
		Peer:  &tg.PeerChannel{ChannelID: domain.CloudFilesChannelID},
		Chats: []tg.ChatClass{tgCloudFilesChat(viewerUserID)},
		Users: []tg.UserClass{},
	}, true
}

// cloudFilesGetMessages answers channels.getMessages addressed to the
// channel. Ids without a post come back as messageEmpty, as for any channel.
func (r *Router) cloudFilesGetMessages(ctx context.Context, viewerUserID int64, req *tg.ChannelsGetMessagesRequest) (tg.MessagesMessagesClass, bool) {
	ref, ok := inputChannelRef(req.Channel)
	if !ok || ref.ID != domain.CloudFilesChannelID ||
		(ref.CheckAccessHash && ref.AccessHash != domain.CloudFilesChannelAccessHash) {
		return nil, false
	}
	posts, ok := r.cloudFilesPosts(ctx)
	if !ok {
		return nil, false
	}
	byID := make(map[int]domain.CloudFilesPost, len(posts))
	for _, post := range posts {
		byID[post.ID] = post
	}
	messages := make([]tg.MessageClass, 0, len(req.ID))
	for _, input := range req.ID {
		id, ok := input.(*tg.InputMessageID)
		if !ok {
			continue
		}
		if post, found := byID[id.ID]; found {
			messages = append(messages, tgCloudFilesMessage(post))
		} else {
			messages = append(messages, &tg.MessageEmpty{ID: id.ID})
		}
	}
	return &tg.MessagesMessages{
		Messages: messages,
		Chats:    []tg.ChatClass{tgCloudFilesChat(viewerUserID)},
		Users:    []tg.UserClass{},
	}, true
}

func tgCloudFilesMessage(post domain.CloudFilesPost) *tg.Message {
	msg := &tg.Message{
		Post:    true,
		ID:      post.ID,
		PeerID:  &tg.PeerChannel{ChannelID: domain.CloudFilesChannelID},
		Date:    post.Date,
		Message: post.Text,
	}
	if post.Document != nil {
		msg.Media = &tg.MessageMediaDocument{Document: tgDocument(*post.Document)}
	}
	return msg
}
