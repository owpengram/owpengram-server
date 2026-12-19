package rpc

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave4-misc: deleteMessageReaction, deleteAllMessageReactions,
// setChatMemberTag, verifyUser/verifyChat and their removal. Each write goes
// through the MTProto handler or service a client would use, with the bot as
// the current user, so the stores check the rights and members' clients get
// the same updates.

// botAPIMaxMemberTagLength is setChatMemberTag's tag limit (0-16 characters).
const botAPIMaxMemberTagLength = 16

// botAPIReactionChat loads a supergroup for the reaction moderation methods:
// they work in groups and supergroups only and need can_delete_messages.
func (r *Router) botAPIReactionChat(ctx context.Context, botID, chatID int64) (domain.ChannelView, error) {
	view, err := r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrOnlySupergroups)
	if err != nil {
		return domain.ChannelView{}, err
	}
	if view.Channel.Broadcast && !view.Channel.Megagroup {
		return domain.ChannelView{}, errors.New(botAPIErrOnlySupergroups)
	}
	self := view.Self
	if self.Role != domain.ChannelRoleCreator && (self.Role != domain.ChannelRoleAdmin || !self.AdminRights.DeleteMessages) {
		return domain.ChannelView{}, errors.New("CHAT_ADMIN_REQUIRED")
	}
	return view, nil
}

// botAPIReactionActor checks user_id / actor_chat_id (a Bot API chat id):
// one of them names the reaction's author. Reactions here are always set by
// users, so a chat actor has none to remove (ok=false, no error).
func (r *Router) botAPIReactionActor(ctx context.Context, botID, userID, actorChatID int64) (int64, bool, error) {
	switch {
	case userID > 0:
		if _, err := r.botAPIChatUser(ctx, botID, userID); err != nil {
			return 0, false, err
		}
		return userID, true, nil
	case actorChatID != 0:
		if _, ok := botAPIPeerFromChatID(actorChatID); !ok {
			return 0, false, errors.New("CHAT_ID_INVALID")
		}
		return 0, false, nil
	default:
		return 0, false, errors.New("USER_ID_INVALID")
	}
}

// BotAPIDeleteMessageReaction implements deleteMessageReaction.
func (r *Router) BotAPIDeleteMessageReaction(ctx context.Context, botID, chatID int64, messageID int, userID, actorChatID int64) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIReactionChat(ctx, botID, chatID)
	if err != nil {
		return false, err
	}
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		return false, errors.New("MESSAGE_ID_INVALID")
	}
	userID, ok, err := r.botAPIReactionActor(ctx, botID, userID, actorChatID)
	if err != nil || !ok {
		return err == nil, err
	}
	_, err = r.onMessagesDeleteParticipantReaction(botAPIAdminContext(ctx, botID), &tg.MessagesDeleteParticipantReactionRequest{
		Peer:        botAPIInputPeerChannel(view.Channel.ID),
		MsgID:       messageID,
		Participant: &tg.InputPeerUser{UserID: userID},
	})
	if err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// BotAPIDeleteAllMessageReactions implements deleteAllMessageReactions: up
// to 10000 recent reactions of one user (one store batch at a time).
func (r *Router) BotAPIDeleteAllMessageReactions(ctx context.Context, botID, chatID, userID, actorChatID int64) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIReactionChat(ctx, botID, chatID)
	if err != nil {
		return false, err
	}
	userID, ok, err := r.botAPIReactionActor(ctx, botID, userID, actorChatID)
	if err != nil || !ok {
		return err == nil, err
	}
	if _, err := r.onMessagesDeleteParticipantReactions(botAPIAdminContext(ctx, botID), &tg.MessagesDeleteParticipantReactionsRequest{
		Peer:        botAPIInputPeerChannel(view.Channel.ID),
		Participant: &tg.InputPeerUser{UserID: userID},
	}); err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// BotAPISetChatMemberTag implements setChatMemberTag: the tag (rank) of a
// regular member of a supergroup, which needs can_manage_tags. An empty tag
// removes it.
func (r *Router) BotAPISetChatMemberTag(ctx context.Context, botID, chatID, userID int64, tag string) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	target, err := r.botAPILoadChatTarget(ctx, botID, chatID, userID, botAPIErrOnlySupergroups)
	if err != nil {
		return false, err
	}
	if target.view.Channel.Broadcast && !target.view.Channel.Megagroup {
		return false, errors.New(botAPIErrOnlySupergroups)
	}
	if utf8.RuneCountInString(tag) > botAPIMaxMemberTagLength {
		return false, errors.New("ADMIN_RANK_INVALID")
	}
	if botAPITextHasEmoji(tag) {
		return false, errors.New("ADMIN_RANK_EMOJI_NOT_ALLOWED")
	}
	if !target.found || target.member.Status != domain.ChannelMemberActive {
		return false, errors.New("USER_NOT_PARTICIPANT")
	}
	if target.member.Role == domain.ChannelRoleCreator || target.member.Role == domain.ChannelRoleAdmin {
		// Administrators have a custom title instead
		// (setChatAdministratorCustomTitle).
		return false, errors.New(botAPIErrUserAdminInvalid)
	}
	self := target.view.Self
	if self.Role != domain.ChannelRoleCreator && (self.Role != domain.ChannelRoleAdmin || !self.AdminRights.ManageRanks) {
		return false, errors.New("CHAT_ADMIN_REQUIRED")
	}
	if _, err := r.onMessagesEditChatParticipantRank(botAPIAdminContext(ctx, botID), &tg.MessagesEditChatParticipantRankRequest{
		Peer:        botAPIInputPeerChannel(target.view.Channel.ID),
		Participant: &tg.InputPeerUser{UserID: userID},
		Rank:        tag,
	}); err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// botAPITextHasEmoji reports pictographic characters (and the emoji
// presentation selector), which member tags may not contain.
func botAPITextHasEmoji(s string) bool {
	for _, c := range s {
		switch {
		case c == 0xFE0F || c == 0x200D || c == 0x20E3:
			return true
		case c >= 0x1F000 && c <= 0x1FAFF, c >= 0x2600 && c <= 0x27BF, c >= 0x2B00 && c <= 0x2BFF:
			return true
		case unicode.Is(unicode.So, c) && c > 0xFF:
			return true
		}
	}
	return false
}

// BotAPISetVerification implements verifyUser / verifyChat (verify) and
// removeUserVerification / removeChatVerification: the bot's own
// third-party mark (bots.setCustomVerification). Only a bot the operator made
// a verifier may call them (BOT_VERIFIER_FORBIDDEN otherwise), and only a
// verifier allowed to may pass a custom description.
func (r *Router) BotAPISetVerification(ctx context.Context, botID, chatID int64, verify bool, description string) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return false, errors.New("CHAT_ID_INVALID")
	}
	switch peer.Type {
	case domain.PeerTypeUser:
		if _, err := r.botAPIChatUser(ctx, botID, peer.ID); err != nil {
			if verify || err.Error() != botAPIErrUserNotFound {
				return false, err
			}
		}
	case domain.PeerTypeChannel:
		view, err := r.botAPIChatChannel(ctx, botID, peer.ID, false)
		if err != nil {
			if verify {
				return false, err
			}
		} else if view.Channel.Monoforum {
			// Channel direct messages chats can't be verified.
			return false, errors.New("CHAT_ID_INVALID")
		}
	default:
		return false, errors.New("CHAT_ID_INVALID")
	}
	if r.deps.BotVerifications == nil {
		return false, botAPIRPCErr(botVerifierForbiddenErr())
	}
	req := domain.SetCustomVerificationRequest{
		VerifierBotID:     botID,
		Peer:              peer,
		Enabled:           verify,
		CustomDescription: strings.TrimSpace(description),
		CallerUserID:      botID,
	}
	if !verify {
		req.CustomDescription = ""
	}
	if err := req.Validate(); err != nil {
		return false, botAPIRPCErr(setCustomVerificationErr(err))
	}
	if _, err := r.deps.BotVerifications.SetCustomVerification(ctx, req); err != nil {
		return false, botAPIRPCErr(setCustomVerificationErr(err))
	}
	return true, nil
}
