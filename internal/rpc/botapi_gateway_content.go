package rpc

import (
	"context"
	"errors"
	"strings"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave4-content: approveSuggestedPost, declineSuggestedPost and
// savePreparedKeyboardButton.

// BotAPIApproveSuggestedPost approves a suggested post of a channel direct
// messages chat, the way an administrator with can_post_messages does in a
// client (messages.toggleSuggestedPostApproval).
func (r *Router) BotAPIApproveSuggestedPost(ctx context.Context, botID, chatID int64, messageID, sendDate int) error {
	inputPeer, err := r.botAPISuggestedPostPeer(ctx, botID, chatID, messageID)
	if err != nil {
		return err
	}
	req := &tg.MessagesToggleSuggestedPostApprovalRequest{Peer: inputPeer, MsgID: messageID}
	if sendDate != 0 {
		now := int(r.clock.Now().Unix())
		if sendDate > now+domain.SuggestedPostMaxSendDelay {
			return errors.New("SCHEDULE_DATE_INVALID")
		}
		if sendDate > now {
			req.SetScheduleDate(sendDate)
		}
	}
	if _, err := r.onMessagesToggleSuggestedPostApproval(WithUserID(ctx, botID), req); err != nil {
		return botAPIMsgsRPCErr(err)
	}
	return nil
}

// BotAPIDeclineSuggestedPost declines a suggested post with an optional
// comment of up to 128 characters.
func (r *Router) BotAPIDeclineSuggestedPost(ctx context.Context, botID, chatID int64, messageID int, comment string) error {
	inputPeer, err := r.botAPISuggestedPostPeer(ctx, botID, chatID, messageID)
	if err != nil {
		return err
	}
	req := &tg.MessagesToggleSuggestedPostApprovalRequest{Peer: inputPeer, MsgID: messageID, Reject: true}
	if comment = strings.TrimSpace(comment); comment != "" {
		req.SetRejectComment(comment)
	}
	if _, err := r.onMessagesToggleSuggestedPostApproval(WithUserID(ctx, botID), req); err != nil {
		return botAPIMsgsRPCErr(err)
	}
	return nil
}

// botAPISuggestedPostPeer resolves the direct messages chat of a suggested
// post. A chat the bot can't see, or one that is not a direct messages chat,
// is "chat not found".
func (r *Router) botAPISuggestedPostPeer(ctx context.Context, botID, chatID int64, messageID int) (tg.InputPeerClass, error) {
	if r == nil || botID == 0 || r.deps.Channels == nil {
		return nil, errors.New("BOT_INVALID")
	}
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		return nil, errors.New("MESSAGE_ID_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok || peer.Type != domain.PeerTypeChannel {
		return nil, errors.New("CHAT_ID_INVALID")
	}
	view, err := r.deps.Channels.ResolveChannel(ctx, botID, peer.ID)
	if err != nil || view.Channel.ID == 0 {
		return nil, errors.New("CHAT_ID_INVALID")
	}
	if !view.Channel.Monoforum {
		return nil, errors.New("SUGGESTED_POST_INVALID")
	}
	return &tg.InputPeerChannel{ChannelID: view.Channel.ID, AccessHash: view.Channel.AccessHash}, nil
}

// BotAPISavePreparedKeyboardButton stores a request_users / request_chat
// button for the user, which a Mini App of the bot shows with
// WebApp.requestChat (MTProto bots.requestWebViewButton).
func (r *Router) BotAPISavePreparedKeyboardButton(ctx context.Context, botID, userID int64, button domain.MarkupButton) (string, error) {
	if r == nil || botID == 0 || r.deps.Bots == nil {
		return "", errors.New("BOT_INVALID")
	}
	if button.Type != domain.MarkupButtonRequestPeer || button.ButtonID == 0 || strings.TrimSpace(button.Text) == "" {
		return "", errors.New("BUTTON_TYPE_INVALID")
	}
	switch button.RequestPeerType {
	case "user", "chat", "broadcast", domain.RequestPeerTypeCreateBot: // wave5-managed
	default:
		return "", errors.New("BUTTON_TYPE_INVALID")
	}
	if r.deps.Users != nil {
		if _, found, err := r.deps.Users.ByID(ctx, botID, userID); err != nil || !found {
			return "", errors.New("USER_ID_INVALID")
		}
	}
	maxQuantity := button.MaxQuantity
	if maxQuantity <= 0 {
		maxQuantity = 1
	}
	saved, err := r.deps.Bots.SaveRequestedWebViewButton(ctx, domain.BotRequestedWebViewButton{
		BotUserID: botID, UserID: userID, ButtonID: button.ButtonID, Text: strings.TrimSpace(button.Text),
		PeerType: button.RequestPeerType, MaxQuantity: maxQuantity, PeerFilter: button.RequestPeerFilter,
		NameRequested: button.NameRequested, UsernameRequested: button.UsernameRequested, PhotoRequested: button.PhotoRequested,
	})
	if err != nil || saved.WebAppReqID == "" {
		return "", errors.New("BUTTON_DATA_INVALID")
	}
	return saved.WebAppReqID, nil
}
