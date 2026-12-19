package rpc

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// Bot API invite links and join requests (wave2-chat), through the same
// messages.exportChatInvite / editExportedChatInvite / hideChatJoinRequest
// handlers a human administrator's client calls.

// Telegram's ChatInviteLink limits (Client.cpp process_create_chat_invite_link_query).
const (
	botAPIMaxInviteLinkName  = 32
	botAPIMaxInviteMemberCap = 99999
)

// botAPIInviteChannel loads the chat of an invite-link method.
func (r *Router) botAPIInviteChannel(ctx context.Context, botID, chatID int64) (domain.ChannelView, error) {
	if r == nil || botID == 0 {
		return domain.ChannelView{}, errors.New("BOT_INVALID")
	}
	return r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrPrivateInvite)
}

func (r *Router) botAPIInviteLinkFrom(ctx context.Context, botID int64, invite tg.ExportedChatInviteClass) (domain.BotAPIChatInviteLink, error) {
	exported, ok := invite.(*tg.ChatInviteExported)
	if !ok || exported == nil {
		return domain.BotAPIChatInviteLink{}, errors.New("INVITE_HASH_INVALID")
	}
	out := domain.BotAPIChatInviteLink{
		Link:                    exported.Link,
		Name:                    exported.Title,
		ExpireDate:              exported.ExpireDate,
		MemberLimit:             exported.UsageLimit,
		PendingJoinRequestCount: exported.Requested,
		CreatesJoinRequest:      exported.RequestNeeded,
		IsPrimary:               exported.Permanent,
		IsRevoked:               exported.Revoked,
	}
	if pricing, ok := exported.GetSubscriptionPricing(); ok { // wave3-money
		out.SubscriptionPeriod, out.SubscriptionPrice = pricing.Period, pricing.Amount
	}
	if exported.AdminID != 0 && r.deps.Users != nil {
		if user, found, err := r.deps.Users.ByID(ctx, botID, exported.AdminID); err == nil && found {
			out.Creator = user
		}
	}
	if out.Creator.ID == 0 {
		out.Creator = domain.User{ID: exported.AdminID}
	}
	return out, nil
}

// BotAPIExportChatInviteLink implements exportChatInviteLink: a new primary
// link replaces (revokes) the previous one.
func (r *Router) BotAPIExportChatInviteLink(ctx context.Context, botID, chatID int64) (string, error) {
	view, err := r.botAPIInviteChannel(ctx, botID, chatID)
	if err != nil {
		return "", err
	}
	req := &tg.MessagesExportChatInviteRequest{Peer: botAPIInputPeerChannel(view.Channel.ID)}
	req.SetLegacyRevokePermanent(true)
	invite, err := r.onMessagesExportChatInvite(botAPIAdminContext(ctx, botID), req)
	if err != nil {
		return "", botAPIRPCErr(err)
	}
	link, err := r.botAPIInviteLinkFrom(ctx, botID, invite)
	if err != nil {
		return "", err
	}
	return link.Link, nil
}

func botAPIValidateInviteInput(input domain.BotAPIChatInviteLinkInput) error {
	if utf8.RuneCountInString(input.Name) > botAPIMaxInviteLinkName {
		return errors.New("BOTAPI_INVITE_NAME_TOO_LONG")
	}
	if input.ExpireDate < 0 {
		return errors.New("EXPIRE_DATE_INVALID")
	}
	if input.MemberLimit < 0 || input.MemberLimit > botAPIMaxInviteMemberCap {
		return errors.New("USAGE_LIMIT_INVALID")
	}
	if input.CreatesJoinRequest && input.MemberLimit > 0 {
		return errors.New("BOTAPI_INVITE_LIMIT_WITH_REQUEST")
	}
	return nil
}

// BotAPICreateChatInviteLink implements createChatInviteLink.
func (r *Router) BotAPICreateChatInviteLink(ctx context.Context, botID, chatID int64, input domain.BotAPIChatInviteLinkInput) (domain.BotAPIChatInviteLink, error) {
	view, err := r.botAPIInviteChannel(ctx, botID, chatID)
	if err != nil {
		return domain.BotAPIChatInviteLink{}, err
	}
	if err := botAPIValidateInviteInput(input); err != nil {
		return domain.BotAPIChatInviteLink{}, err
	}
	req := &tg.MessagesExportChatInviteRequest{Peer: botAPIInputPeerChannel(view.Channel.ID)}
	if input.Name != "" {
		req.SetTitle(input.Name)
	}
	if input.ExpireDate > 0 {
		req.SetExpireDate(input.ExpireDate)
	}
	if input.MemberLimit > 0 {
		req.SetUsageLimit(input.MemberLimit)
	}
	req.SetRequestNeeded(input.CreatesJoinRequest)
	invite, err := r.onMessagesExportChatInvite(botAPIAdminContext(ctx, botID), req)
	if err != nil {
		return domain.BotAPIChatInviteLink{}, botAPIRPCErr(err)
	}
	return r.botAPIInviteLinkFrom(ctx, botID, invite)
}

// BotAPIEditChatInviteLink implements editChatInviteLink. Omitted fields are
// cleared, as in TDLib editChatInviteLink (every field is sent).
func (r *Router) BotAPIEditChatInviteLink(ctx context.Context, botID, chatID int64, link string, input domain.BotAPIChatInviteLinkInput) (domain.BotAPIChatInviteLink, error) {
	view, err := r.botAPIInviteChannel(ctx, botID, chatID)
	if err != nil {
		return domain.BotAPIChatInviteLink{}, err
	}
	if err := botAPIValidateInviteInput(input); err != nil {
		return domain.BotAPIChatInviteLink{}, err
	}
	req := &tg.MessagesEditExportedChatInviteRequest{Peer: botAPIInputPeerChannel(view.Channel.ID), Link: link}
	req.SetTitle(input.Name)
	req.SetExpireDate(input.ExpireDate)
	req.SetUsageLimit(input.MemberLimit)
	req.SetRequestNeeded(input.CreatesJoinRequest)
	return r.botAPIEditInvite(ctx, botID, req)
}

// BotAPIRevokeChatInviteLink implements revokeChatInviteLink. Revoking the
// primary link makes a new one; the result is the revoked link.
func (r *Router) BotAPIRevokeChatInviteLink(ctx context.Context, botID, chatID int64, link string) (domain.BotAPIChatInviteLink, error) {
	view, err := r.botAPIInviteChannel(ctx, botID, chatID)
	if err != nil {
		return domain.BotAPIChatInviteLink{}, err
	}
	req := &tg.MessagesEditExportedChatInviteRequest{Peer: botAPIInputPeerChannel(view.Channel.ID), Link: link}
	req.SetRevoked(true)
	return r.botAPIEditInvite(ctx, botID, req)
}

func (r *Router) botAPIEditInvite(ctx context.Context, botID int64, req *tg.MessagesEditExportedChatInviteRequest) (domain.BotAPIChatInviteLink, error) {
	res, err := r.onMessagesEditExportedChatInvite(botAPIAdminContext(ctx, botID), req)
	if err != nil {
		return domain.BotAPIChatInviteLink{}, botAPIRPCErr(err)
	}
	switch out := res.(type) {
	case *tg.MessagesExportedChatInvite:
		return r.botAPIInviteLinkFrom(ctx, botID, out.Invite)
	case *tg.MessagesExportedChatInviteReplaced:
		return r.botAPIInviteLinkFrom(ctx, botID, out.Invite)
	default:
		return domain.BotAPIChatInviteLink{}, errors.New("INVITE_HASH_INVALID")
	}
}

// BotAPICreateChatSubscriptionInviteLink / BotAPIEditChatSubscriptionInviteLink:
// Stars subscription links (wave3-money, stars_money_channel_invites.go).
func (r *Router) BotAPICreateChatSubscriptionInviteLink(ctx context.Context, botID, chatID int64, name string, period int, price int64) (domain.BotAPIChatInviteLink, error) {
	view, err := r.botAPIInviteChannel(ctx, botID, chatID)
	if err != nil {
		return domain.BotAPIChatInviteLink{}, err
	}
	return r.botAPICreateSubscriptionInvite(ctx, botID, view, name, period, price)
}

func (r *Router) BotAPIEditChatSubscriptionInviteLink(ctx context.Context, botID, chatID int64, link, name string) (domain.BotAPIChatInviteLink, error) {
	view, err := r.botAPIInviteChannel(ctx, botID, chatID)
	if err != nil {
		return domain.BotAPIChatInviteLink{}, err
	}
	return r.botAPIEditSubscriptionInvite(ctx, botID, view, link, name)
}

// BotAPIProcessChatJoinRequest implements approveChatJoinRequest and
// declineChatJoinRequest.
func (r *Router) BotAPIProcessChatJoinRequest(ctx context.Context, botID, chatID, userID int64, approve bool) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrPrivateJoinRequests)
	if err != nil {
		return false, err
	}
	if _, err := r.botAPIChatUser(ctx, botID, userID); err != nil {
		return false, err
	}
	_, err = r.onMessagesHideChatJoinRequest(botAPIAdminContext(ctx, botID), &tg.MessagesHideChatJoinRequestRequest{
		Peer:     botAPIInputPeerChannel(view.Channel.ID),
		UserID:   &tg.InputUser{UserID: userID},
		Approved: approve,
	})
	if err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}
