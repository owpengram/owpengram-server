package rpc

import (
	"context"
	"errors"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Bot API wave 3 "money", phase 2: paid channel invite links (Stars
// subscriptions to a channel), as on Telegram:
//
//   - an admin who can invite creates a link with subscription_pricing
//     (messages.exportChatInvite, Bot API createChatSubscriptionInviteLink);
//     only broadcast channels, 30-day period, 1-10000 Stars, no approval;
//   - checkChatInvite shows the price and a ready payment form id
//     (subscription_form_id), or can_refulfill_subscription for a paid
//     subscriber who left;
//   - sendStarsForm(inputInvoiceChatInviteSubscription) pays the first period
//     and joins; a plain importChatInvite on a paid link only works for a
//     subscriber whose period is still running.

type paidSubscriptionJoinKey struct{}

// withPaidSubscriptionJoin marks an importChatInvite the payment path (or a
// running subscription) has already paid for.
func withPaidSubscriptionJoin(ctx context.Context) context.Context {
	return context.WithValue(ctx, paidSubscriptionJoinKey{}, true)
}

func paidSubscriptionJoin(ctx context.Context) bool {
	v, _ := ctx.Value(paidSubscriptionJoinKey{}).(bool)
	return v
}

func (r *Router) channelInvitePricing(ctx context.Context, hash string) (domain.ChannelInvitePricing, bool) {
	subs := r.starsSubscriptions()
	if subs == nil || hash == "" {
		return domain.ChannelInvitePricing{}, false
	}
	pricing, found, err := subs.ChannelInvitePricing(ctx, hash)
	if err != nil {
		if r.log != nil {
			r.log.Warn("channel invite pricing lookup", zap.Error(err))
		}
		return domain.ChannelInvitePricing{}, false
	}
	return pricing, found
}

// applyInviteSubscriptionPricing adds subscription_pricing and
// subscription_expired to an exported invite. Permanent links are never paid.
func (r *Router) applyInviteSubscriptionPricing(out tg.ExportedChatInviteClass, invite domain.ChannelInvite) {
	exported, ok := out.(*tg.ChatInviteExported)
	if !ok || invite.Permanent || invite.Hash == "" || r.starsSubscriptions() == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	pricing, found := r.channelInvitePricing(ctx, invite.Hash)
	if !found || pricing.ChannelID != invite.ChannelID {
		return
	}
	exported.SetSubscriptionPricing(tg.StarsSubscriptionPricing{Period: pricing.Period, Amount: pricing.Amount})
	if pricing.Expired > 0 {
		exported.SetSubscriptionExpired(pricing.Expired)
	}
}

func validateSubscriptionPricing(pricing tg.StarsSubscriptionPricing) error {
	if pricing.Period != domain.StarsSubscriptionPeriod {
		return tgerr.New(400, "SUBSCRIPTION_PERIOD_INVALID")
	}
	if pricing.Amount <= 0 || pricing.Amount > domain.StarsSubscriptionMaxAmount {
		return starsAmountInvalidErr()
	}
	return nil
}

// exportSubscriptionChatInvite creates a paid invite link.
func (r *Router) exportSubscriptionChatInvite(ctx context.Context, req *tg.MessagesExportChatInviteRequest, pricing tg.StarsSubscriptionPricing) (tg.ExportedChatInviteClass, error) {
	if r.monetizationOff() {
		return nil, monetizationDisabledErr()
	}
	subs := r.starsSubscriptions()
	if subs == nil {
		return nil, notImplementedErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	peer, err := r.checkedDomainPeerFromInputPeer(ctx, userID, req.Peer)
	if err != nil {
		return nil, err
	}
	if peer.Type != domain.PeerTypeChannel || peer.ID == 0 {
		return nil, peerIDInvalidErr()
	}
	view, err := r.deps.Channels.GetChannel(ctx, userID, peer.ID)
	if err != nil || view.Forbidden {
		return nil, tgerr.New(400, "CHANNEL_INVALID")
	}
	if !view.Channel.Broadcast || view.Channel.Megagroup {
		// Telegram sells subscriptions for channels only.
		return nil, tgerr.New(400, "CHANNEL_INVALID")
	}
	if err := validateSubscriptionPricing(pricing); err != nil {
		return nil, err
	}
	if req.RequestNeeded {
		return nil, tgerr.New(400, "SUBSCRIPTION_REQUEST_NEEDED_INVALID")
	}
	// The same request without the price: the plain export path creates the
	// link, then the price is attached to it.
	plain := &tg.MessagesExportChatInviteRequest{Peer: req.Peer, Title: req.Title, ExpireDate: req.ExpireDate, UsageLimit: req.UsageLimit}
	out, err := r.onMessagesExportChatInvite(ctx, plain)
	if err != nil {
		return nil, err
	}
	exported, ok := out.(*tg.ChatInviteExported)
	if !ok {
		return nil, internalErr()
	}
	hash, err := channelInviteHashFromLink(exported.Link)
	if err != nil {
		return nil, internalErr()
	}
	now := int(r.clock.Now().Unix())
	if err := subs.SetChannelInvitePricing(ctx, domain.ChannelInvitePricing{ChannelID: peer.ID, Hash: hash, Period: pricing.Period, Amount: pricing.Amount}, now); err != nil {
		// Never leave a free link behind a failed paid one.
		_, _ = r.deps.Channels.EditExportedInvite(ctx, userID, domain.EditChannelInviteRequest{
			UserID: userID, ChannelID: peer.ID, Hash: hash, Revoked: true, Date: now,
		})
		return nil, internalErr()
	}
	exported.SetSubscriptionPricing(pricing)
	return exported, nil
}

// checkSubscriptionInviteEdit keeps a paid link free of join approval.
func (r *Router) checkSubscriptionInviteEdit(ctx context.Context, hash string, req *tg.MessagesEditExportedChatInviteRequest) error {
	needed, has := req.GetRequestNeeded()
	if !has || !needed {
		return nil
	}
	if _, paid := r.channelInvitePricing(ctx, hash); paid {
		return tgerr.New(400, "SUBSCRIPTION_REQUEST_NEEDED_INVALID")
	}
	return nil
}

// applyChatInviteSubscription adds the price and a payment form (or the
// rejoin flag for a running subscription) to a paid link's preview.
func (r *Router) applyChatInviteSubscription(ctx context.Context, userID int64, hash string, channel domain.Channel, invite *tg.ChatInvite) {
	pricing, found := r.channelInvitePricing(ctx, hash)
	if !found || pricing.ChannelID != channel.ID {
		return
	}
	subs := r.starsSubscriptions()
	links := r.starsInvoiceLinks()
	if subs == nil || links == nil {
		return
	}
	invite.SetSubscriptionPricing(tg.StarsSubscriptionPricing{Period: pricing.Period, Amount: pricing.Amount})
	invite.RequestNeeded = false
	now := int(r.clock.Now().Unix())
	if _, active, err := subs.ActiveChannelStarsSubscription(ctx, userID, channel.ID, now); err == nil && active {
		invite.SetCanRefulfillSubscription(true)
		return
	}
	formID := randomNonZeroInt64()
	if formID < 0 {
		formID = -formID
	}
	if formID <= 0 {
		formID = 1
	}
	if err := links.CreateStarsPaymentForm(ctx, domain.StarsPaymentForm{
		FormID: formID, UserID: userID, Kind: domain.StarsFormChatInvite, ChannelID: channel.ID, InviteHash: hash,
		Amount: pricing.Amount, Period: pricing.Period, Date: now,
	}); err != nil {
		if r.log != nil {
			r.log.Warn("channel subscription form", zap.Error(err))
		}
		return
	}
	invite.SetSubscriptionFormID(formID)
}

// checkSubscriptionInviteImport lets a plain importChatInvite through a paid
// link only for a subscriber whose period is still running.
func (r *Router) checkSubscriptionInviteImport(ctx context.Context, userID int64, hash string) error {
	if paidSubscriptionJoin(ctx) {
		return nil
	}
	pricing, found := r.channelInvitePricing(ctx, hash)
	if !found {
		return nil
	}
	if subs := r.starsSubscriptions(); subs != nil {
		if _, active, err := subs.ActiveChannelStarsSubscription(ctx, userID, pricing.ChannelID, int(r.clock.Now().Unix())); err == nil && active {
			return nil
		}
	}
	return tgerr.New(400, "SUBSCRIPTION_PAYMENT_REQUIRED")
}

// chatInviteSubscriptionForm answers getPaymentForm(inputInvoiceChatInviteSubscription).
func (r *Router) chatInviteSubscriptionForm(ctx context.Context, userID int64, inv *tg.InputInvoiceChatInviteSubscription) (tg.PaymentsPaymentFormClass, error) {
	links := r.starsInvoiceLinks()
	if links == nil || r.deps.Channels == nil {
		return nil, notImplementedErr()
	}
	pricing, found := r.channelInvitePricing(ctx, inv.Hash)
	if !found {
		return nil, tgerr.New(400, "INVITE_HASH_INVALID")
	}
	check, err := r.deps.Channels.CheckInvite(ctx, userID, inv.Hash, int(r.clock.Now().Unix()))
	if err != nil {
		return nil, channelInviteErr(err)
	}
	if check.Already {
		return nil, tgerr.New(400, "USER_ALREADY_PARTICIPANT")
	}
	formID := randomNonZeroInt64()
	if formID < 0 {
		formID = -formID
	}
	if formID <= 0 {
		formID = 1
	}
	if err := links.CreateStarsPaymentForm(ctx, domain.StarsPaymentForm{
		FormID: formID, UserID: userID, Kind: domain.StarsFormChatInvite, ChannelID: pricing.ChannelID, InviteHash: inv.Hash,
		Amount: pricing.Amount, Period: pricing.Period, Date: int(r.clock.Now().Unix()),
	}); err != nil {
		return nil, internalErr()
	}
	invoice := tg.Invoice{
		Currency: domain.PremiumCurrencyStars,
		Prices:   []tg.LabeledPrice{{Label: check.Channel.Title, Amount: pricing.Amount}},
		TermsURL: r.cfg.StarsTermsURL,
	}
	invoice.SetSubscriptionPeriod(pricing.Period)
	return &tg.PaymentsPaymentFormStars{
		FormID:      formID,
		Title:       check.Channel.Title,
		Description: withPaidOnlyNote(check.Channel.About, r.botPaymentPaidOnlyNote(ctx, userID, pricing.Amount)),
		Invoice:     invoice,
		Users:       []tg.UserClass{},
	}, nil
}

// sendChatInviteSubscriptionForm pays the first period and joins.
func (r *Router) sendChatInviteSubscriptionForm(ctx context.Context, userID, formID int64, inv *tg.InputInvoiceChatInviteSubscription) (tg.PaymentsPaymentResultClass, error) {
	links, subs := r.starsInvoiceLinks(), r.starsSubscriptions()
	if links == nil || subs == nil || r.deps.Channels == nil {
		return nil, notImplementedErr()
	}
	form, found, err := links.StarsPaymentForm(ctx, formID)
	if err != nil {
		return nil, internalErr()
	}
	if !found || form.UserID != userID || form.Kind != domain.StarsFormChatInvite || form.InviteHash != inv.Hash {
		return nil, tgerr.New(400, "PAYMENT_FORM_INVALID")
	}
	now := int(r.clock.Now().Unix())
	if form.ChargeID == "" {
		check, err := r.deps.Channels.CheckInvite(ctx, userID, inv.Hash, now)
		if err != nil {
			return nil, channelInviteErr(err)
		}
		if check.Already {
			return nil, tgerr.New(400, "USER_ALREADY_PARTICIPANT")
		}
		if r.deps.Stars != nil {
			if _, err := r.deps.Stars.GetBalance(ctx, userID); err != nil {
				return nil, starsErr(err)
			}
		}
	}
	charge, _, replayed, err := subs.PayChannelSubscriptionForm(ctx, formID, userID, now)
	if err != nil {
		r.notifyStarsPaidOnly(ctx, userID, err)
		return nil, starsFormErr(err)
	}
	if replayed && r.isChannelParticipant(ctx, userID, form.ChannelID) {
		return &tg.PaymentsPaymentResult{Updates: &tg.Updates{Updates: []tg.UpdateClass{}, Users: []tg.UserClass{}, Chats: []tg.ChatClass{}, Date: now}}, nil
	}
	joinCtx := WithUserID(ctx, userID)
	if !replayed {
		joinCtx = withPaidSubscriptionJoin(joinCtx)
	}
	// A replayed form only joins while its subscription still runs (not after
	// a refund or the end of the period): the import path checks that.
	joined, err := r.onMessagesImportChatInvite(joinCtx, inv.Hash)
	if err != nil {
		if !replayed {
			// The join the payment bought failed: give the Stars back.
			if refundErr := subs.RefundChannelStarsCharge(ctx, charge.ChargeID, int(r.clock.Now().Unix())); refundErr != nil && r.log != nil {
				r.log.Error("channel subscription: refund after failed join", zap.String("charge_id", charge.ChargeID), zap.Error(refundErr))
			}
		}
		return nil, err
	}
	var updates tg.UpdatesClass = &tg.Updates{Updates: []tg.UpdateClass{}, Users: []tg.UserClass{}, Chats: []tg.ChatClass{}, Date: now}
	if ok, isOK := joined.(*tg.MessagesChatInviteJoinResultOk); isOK && ok.Updates != nil {
		updates = ok.Updates
	}
	updates = r.withStarsBalanceUpdate(ctx, userID, updates) // money-screens
	return &tg.PaymentsPaymentResult{Updates: updates}, nil
}

// botAPICreateSubscriptionInvite implements createChatSubscriptionInviteLink
// through messages.exportChatInvite.
func (r *Router) botAPICreateSubscriptionInvite(ctx context.Context, botID int64, view domain.ChannelView, name string, period int, price int64) (domain.BotAPIChatInviteLink, error) {
	if !view.Channel.Broadcast || view.Channel.Megagroup {
		return domain.BotAPIChatInviteLink{}, errors.New("BOTAPI_SUBSCRIPTION_CHANNEL_ONLY")
	}
	if period != domain.StarsSubscriptionPeriod {
		return domain.BotAPIChatInviteLink{}, errors.New("SUBSCRIPTION_PERIOD_INVALID")
	}
	if price <= 0 || price > domain.StarsSubscriptionMaxAmount {
		return domain.BotAPIChatInviteLink{}, errors.New("SUBSCRIPTION_PRICE_INVALID")
	}
	req := &tg.MessagesExportChatInviteRequest{Peer: botAPIInputPeerChannel(view.Channel.ID)}
	if name != "" {
		req.SetTitle(name)
	}
	req.SetSubscriptionPricing(tg.StarsSubscriptionPricing{Period: period, Amount: price})
	out, err := r.onMessagesExportChatInvite(botAPIAdminContext(ctx, botID), req)
	if err != nil {
		return domain.BotAPIChatInviteLink{}, botAPIRPCErr(err)
	}
	return r.botAPIInviteLinkFrom(ctx, botID, out)
}

// botAPIEditSubscriptionInvite implements editChatSubscriptionInviteLink: only
// the name of a paid link can change.
func (r *Router) botAPIEditSubscriptionInvite(ctx context.Context, botID int64, view domain.ChannelView, link, name string) (domain.BotAPIChatInviteLink, error) {
	hash, err := channelInviteHashFromLink(link)
	if err != nil {
		return domain.BotAPIChatInviteLink{}, errors.New("INVITE_HASH_INVALID")
	}
	pricing, paid := r.channelInvitePricing(ctx, hash)
	if !paid || pricing.ChannelID != view.Channel.ID {
		return domain.BotAPIChatInviteLink{}, errors.New("INVITE_HASH_INVALID")
	}
	req := &tg.MessagesEditExportedChatInviteRequest{Peer: botAPIInputPeerChannel(view.Channel.ID), Link: link}
	req.SetTitle(name)
	return r.botAPIEditInvite(ctx, botID, req)
}
