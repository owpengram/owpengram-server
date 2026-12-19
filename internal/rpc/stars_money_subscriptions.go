package rpc

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// Bot API wave 3 "money", phase 2: Stars subscriptions (user side, Bot API
// side and the renewal job). Channel subscription invites live in
// stars_money_channel_invites.go.

type starsSubscriptionsProvider interface {
	StarsSubscriptions() store.StarsSubscriptions
}

func (r *Router) starsSubscriptions() store.StarsSubscriptions {
	if r == nil || r.deps.Bots == nil {
		return nil
	}
	if direct, ok := r.deps.Bots.(store.StarsSubscriptions); ok {
		return direct
	}
	if p, ok := r.deps.Bots.(starsSubscriptionsProvider); ok {
		return p.StarsSubscriptions()
	}
	return nil
}

// checkNoActiveLinkSubscription refuses a second live subscription on the
// same invoice link while the first still grants access.
func (r *Router) checkNoActiveLinkSubscription(ctx context.Context, userID int64, link domain.BotInvoiceLink) error {
	subs := r.starsSubscriptions()
	if subs == nil {
		return notImplementedErr()
	}
	live, found, err := subs.LiveStarsSubscription(ctx, userID, domain.Peer{Type: domain.PeerTypeUser, ID: link.BotUserID}, link.ID, "")
	if err != nil {
		return internalErr()
	}
	if found && live.Active(int(r.clock.Now().Unix())) {
		return tgerr.New(400, "SUBSCRIPTION_ALREADY_ACTIVE")
	}
	return nil
}

func tgStarsSubscription(sub domain.StarsSubscription, now int) tg.StarsSubscription {
	out := tg.StarsSubscription{
		ID:        sub.PublicID(),
		Peer:      tgPeer(sub.Peer),
		UntilDate: sub.UntilDate,
		Pricing:   tg.StarsSubscriptionPricing{Period: sub.Period, Amount: sub.Amount},
	}
	if sub.Canceled || (sub.Ended && !sub.MissingBalance) {
		out.SetCanceled(true)
	}
	if sub.BotCanceled {
		out.SetBotCanceled(true)
	}
	if sub.MissingBalance {
		out.SetMissingBalance(true)
	}
	if sub.InviteHash != "" {
		out.SetChatInviteHash(sub.InviteHash)
		// A paid channel subscriber who left can rejoin until the period ends.
		if sub.Active(now) {
			out.SetCanRefulfill(true)
		}
	}
	if sub.InvoiceSlug != "" {
		out.SetInvoiceSlug(sub.InvoiceSlug)
		if sub.Title != "" {
			out.SetTitle(sub.Title)
		}
		if sub.PhotoURL != "" {
			out.SetPhoto(&tg.WebDocumentNoProxy{URL: sub.PhotoURL, MimeType: "image/jpeg", Attributes: []tg.DocumentAttributeClass{}})
		}
	}
	return out
}

// starsSubscriptionsStatus answers payments.getStarsSubscriptions for the
// caller's own subscriptions.
func (r *Router) starsSubscriptionsStatus(ctx context.Context, userID int64, req *tg.PaymentsGetStarsSubscriptionsRequest, balance int64) (*tg.PaymentsStarsStatus, error) {
	out := emptyStarsStatus(&tg.StarsAmount{Amount: balance})
	subs := r.starsSubscriptions()
	if subs == nil {
		return out, nil
	}
	now := int(r.clock.Now().Unix())
	var offsetID int64
	if req.Offset != "" {
		id, err := strconv.ParseInt(req.Offset, 10, 64)
		if err != nil || id <= 0 {
			return nil, inputRequestInvalidErr()
		}
		offsetID = id
	}
	const pageSize = 50
	list, err := subs.ListStarsSubscriptions(ctx, userID, offsetID, pageSize+1, req.MissingBalance, now)
	if err != nil {
		return nil, internalErr()
	}
	missing, err := subs.StarsSubscriptionsMissingBalance(ctx, userID, now)
	if err != nil {
		return nil, internalErr()
	}
	if req.MissingBalance && missing == 0 {
		list = nil
	}
	if len(list) > pageSize {
		list = list[:pageSize]
		out.SetSubscriptionsNextOffset(strconv.FormatInt(list[len(list)-1].ID, 10))
	}
	items := make([]tg.StarsSubscription, 0, len(list))
	var userIDs, channelIDs []int64
	for _, sub := range list {
		items = append(items, tgStarsSubscription(sub, now))
		if sub.Peer.Type == domain.PeerTypeChannel {
			channelIDs = append(channelIDs, sub.Peer.ID)
		} else {
			userIDs = append(userIDs, sub.Peer.ID)
		}
	}
	out.SetSubscriptions(items)
	if missing > 0 {
		out.SetSubscriptionsMissingBalance(missing)
	}
	if len(userIDs) > 0 {
		out.Users = tgUsersForViewer(userID, r.domainUsersForIDs(ctx, userID, userIDs))
	}
	if len(channelIDs) > 0 {
		out.Chats = r.tgChatsForChannelIDs(ctx, userID, channelIDs)
	}
	return out, nil
}

func (r *Router) ownStarsSubscription(ctx context.Context, input tg.InputPeerClass, rawID string) (int64, store.StarsSubscriptions, domain.StarsSubscription, error) {
	userID, owner, err := r.starsLedgerOwnerForPeer(ctx, input)
	if err != nil {
		return 0, nil, domain.StarsSubscription{}, err
	}
	if owner.Type != domain.PeerTypeUser || owner.ID != userID {
		return 0, nil, domain.StarsSubscription{}, peerIDInvalidErr()
	}
	subs := r.starsSubscriptions()
	if subs == nil {
		return 0, nil, domain.StarsSubscription{}, subscriptionIDInvalidErr()
	}
	id, ok := domain.ParseStarsSubscriptionID(rawID)
	if !ok {
		return 0, nil, domain.StarsSubscription{}, subscriptionIDInvalidErr()
	}
	sub, found, err := subs.StarsSubscriptionByID(ctx, id)
	if err != nil {
		return 0, nil, domain.StarsSubscription{}, internalErr()
	}
	if !found || sub.UserID != userID {
		return 0, nil, domain.StarsSubscription{}, subscriptionIDInvalidErr()
	}
	return userID, subs, sub, nil
}

// onPaymentsChangeStarsSubscription cancels or re-enables the renewal of the
// caller's subscription.
func (r *Router) onPaymentsChangeStarsSubscription(ctx context.Context, req *tg.PaymentsChangeStarsSubscriptionRequest) (bool, error) {
	if req == nil {
		return false, inputRequestInvalidErr()
	}
	userID, subs, sub, err := r.ownStarsSubscription(ctx, req.Peer, req.SubscriptionID)
	if err != nil {
		return false, err
	}
	canceled, ok := req.GetCanceled()
	if !ok {
		return true, nil
	}
	if _, err := subs.SetStarsSubscriptionCanceledByUser(ctx, userID, sub.ID, canceled, int(r.clock.Now().Unix())); err != nil {
		switch {
		case errors.Is(err, domain.ErrStarsSubscriptionBotCanceled):
			return false, tgerr.New(400, "SUBSCRIPTION_BOT_CANCELED")
		case errors.Is(err, domain.ErrStarsSubscriptionNotFound):
			return false, subscriptionIDInvalidErr()
		default:
			return false, internalErr()
		}
	}
	return true, nil
}

// onPaymentsFulfillStarsSubscription rejoins the channel of a paid channel
// subscription whose period is still running (TDLib reuseStarSubscription).
func (r *Router) onPaymentsFulfillStarsSubscription(ctx context.Context, req *tg.PaymentsFulfillStarsSubscriptionRequest) (bool, error) {
	if req == nil {
		return false, inputRequestInvalidErr()
	}
	userID, _, sub, err := r.ownStarsSubscription(ctx, req.Peer, req.SubscriptionID)
	if err != nil {
		return false, err
	}
	if sub.Peer.Type != domain.PeerTypeChannel || sub.InviteHash == "" || !sub.Active(int(r.clock.Now().Unix())) {
		return false, subscriptionIDInvalidErr()
	}
	if r.isChannelParticipant(ctx, userID, sub.Peer.ID) {
		return true, nil
	}
	if _, err := r.onMessagesImportChatInvite(withPaidSubscriptionJoin(WithUserID(ctx, userID)), sub.InviteHash); err != nil {
		return false, err
	}
	return true, nil
}

// starsSubscriptionHistory answers getStarsTransactions(subscription_id).
func (r *Router) starsSubscriptionHistory(ctx context.Context, userID int64, rawID string, balance int64) (*tg.PaymentsStarsStatus, error) {
	subs := r.starsSubscriptions()
	id, ok := domain.ParseStarsSubscriptionID(rawID)
	if subs == nil || !ok {
		return nil, subscriptionIDInvalidErr()
	}
	sub, found, err := subs.StarsSubscriptionByID(ctx, id)
	if err != nil {
		return nil, internalErr()
	}
	if !found || sub.UserID != userID {
		return nil, subscriptionIDInvalidErr()
	}
	txns, err := subs.StarsSubscriptionTransactions(ctx, userID, id, 100)
	if err != nil {
		return nil, internalErr()
	}
	out := emptyStarsStatus(&tg.StarsAmount{Amount: balance})
	if items := tgStarsTransactions(txns); len(items) > 0 {
		out.SetHistory(items)
	}
	if sub.Peer.Type == domain.PeerTypeChannel {
		out.Chats = r.tgChatsForChannelIDs(ctx, userID, []int64{sub.Peer.ID})
	} else {
		out.Users = tgUsersForViewer(userID, r.domainUsersForIDs(ctx, userID, []int64{sub.Peer.ID}))
	}
	return out, nil
}

// BotAPIEditUserStarSubscription implements editUserStarSubscription.
func (r *Router) BotAPIEditUserStarSubscription(ctx context.Context, botID, userID int64, chargeID string, canceled bool) (bool, error) {
	subs := r.starsSubscriptions()
	if subs == nil {
		return false, notImplementedErr()
	}
	if chargeID == "" {
		return false, errors.New("CHARGE_ID_INVALID")
	}
	if userID <= 0 {
		return false, errors.New("USER_ID_INVALID")
	}
	if _, err := subs.SetStarsSubscriptionCanceledByBot(ctx, botID, userID, chargeID, canceled, int(r.clock.Now().Unix())); err != nil {
		if errors.Is(err, domain.ErrStarsSubscriptionNotFound) {
			return false, errors.New("CHARGE_ID_INVALID")
		}
		return false, err
	}
	return true, nil
}

// isChannelParticipant reports whether userID is a current member.
func (r *Router) isChannelParticipant(ctx context.Context, userID, channelID int64) bool {
	if r.deps.Channels == nil {
		return false
	}
	view, err := r.deps.Channels.GetChannel(ctx, userID, channelID)
	if err != nil || view.Forbidden {
		return false
	}
	return view.Self.UserID == userID && view.Self.Status == domain.ChannelMemberActive
}

// StarsSubscriptionRenewalInterval is how often the renewal job scans.
const StarsSubscriptionRenewalInterval = time.Hour

// RunStarsSubscriptionRenewals renews due Stars subscriptions until ctx ends:
// once at start, then every interval.
func (r *Router) RunStarsSubscriptionRenewals(ctx context.Context, interval time.Duration) {
	if r == nil || r.starsSubscriptions() == nil {
		return
	}
	if interval <= 0 {
		interval = StarsSubscriptionRenewalInterval
	}
	r.RenewDueStarsSubscriptions(ctx)
	r.dropStaleStarsPaymentForms(ctx)
	r.releaseStarRefEarnings(ctx) // wave3-affiliate
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.RenewDueStarsSubscriptions(ctx)
			r.dropStaleStarsPaymentForms(ctx)
			r.releaseStarRefEarnings(ctx) // wave3-affiliate
		}
	}
}

// dropStaleStarsPaymentForms removes unpaid forms well past their lifetime
// (every invite preview and getPaymentForm creates one).
func (r *Router) dropStaleStarsPaymentForms(ctx context.Context) {
	links := r.starsInvoiceLinks()
	if links == nil {
		return
	}
	before := int(r.clock.Now().Unix()) - 2*domain.StarsPaymentFormTTL
	if _, err := links.DeleteUnpaidStarsPaymentForms(ctx, before); err != nil && r.log != nil {
		r.log.Warn("stars payment forms: cleanup", zap.Error(err))
	}
}

// RenewDueStarsSubscriptions runs one renewal pass and reports how many
// subscriptions it renewed and ended.
func (r *Router) RenewDueStarsSubscriptions(ctx context.Context) (renewed, ended int) {
	subs := r.starsSubscriptions()
	if subs == nil {
		return 0, 0
	}
	for pass := 0; pass < 100; pass++ {
		now := int(r.clock.Now().Unix())
		due, err := subs.DueStarsSubscriptions(ctx, now, 200)
		if err != nil {
			if r.log != nil {
				r.log.Warn("stars subscriptions: list due", zap.Error(err))
			}
			return renewed, ended
		}
		if len(due) == 0 {
			return renewed, ended
		}
		progress := false
		for _, sub := range due {
			if ctx.Err() != nil {
				return renewed, ended
			}
			res, err := subs.RenewStarsSubscription(ctx, sub.ID, now)
			if err != nil {
				if r.log != nil {
					r.log.Warn("stars subscriptions: renew", zap.Int64("subscription_id", sub.ID), zap.Error(err))
				}
				continue
			}
			switch res.Outcome {
			case domain.StarsRenewalRenewed:
				renewed++
				progress = true
				if res.Subscription.Peer.Type == domain.PeerTypeUser {
					r.notifyBotAPIUpdate(res.Subscription.Peer.ID)
				}
			case domain.StarsRenewalEnded:
				ended++
				progress = true
				r.afterStarsSubscriptionEnded(ctx, res.Subscription)
			}
		}
		if !progress {
			return renewed, ended
		}
	}
	return renewed, ended
}

// afterStarsSubscriptionEnded removes a channel subscriber whose period ran
// out (admins and the owner stay) and tells a user whose renewal failed for
// lack of Stars.
func (r *Router) afterStarsSubscriptionEnded(ctx context.Context, sub domain.StarsSubscription) {
	if sub.Peer.Type == domain.PeerTypeChannel && r.deps.Channels != nil {
		view, err := r.deps.Channels.GetChannel(ctx, sub.UserID, sub.Peer.ID)
		if err == nil && !view.Forbidden && view.Self.UserID == sub.UserID && view.Self.Status == domain.ChannelMemberActive &&
			view.Self.Role == domain.ChannelRoleMember {
			if _, err := r.leaveChannelAsMember(WithUserID(ctx, sub.UserID), sub.UserID, sub.Peer.ID); err != nil && r.log != nil {
				r.log.Warn("stars subscriptions: remove expired subscriber", zap.Int64("subscription_id", sub.ID), zap.Error(err))
			}
		}
	}
	if sub.MissingBalance {
		r.sendStarsSubscriptionNotice(ctx, sub)
	}
}

func (r *Router) sendStarsSubscriptionNotice(ctx context.Context, sub domain.StarsSubscription) {
	if r.deps.Messages == nil {
		return
	}
	name := sub.Title
	if name == "" {
		name = "a subscription"
	}
	text := fmt.Sprintf("Your subscription to %s has ended: you did not have enough Stars to renew it (%d Stars). "+
		"Top up your balance and subscribe again to restore access.", name, sub.Amount)
	_, err := r.deps.Messages.SendPrivateText(ctx, domain.OfficialSystemUserID, domain.SendPrivateTextRequest{
		SenderUserID:    domain.OfficialSystemUserID,
		RecipientUserID: sub.UserID,
		RandomID:        starsNoticeRandomID(sub),
		Message:         text,
		Date:            int(r.clock.Now().Unix()),
	})
	if err != nil && r.log != nil {
		r.log.Warn("stars subscriptions: notice", zap.Int64("subscription_id", sub.ID), zap.Error(err))
	}
}

// starsNoticeRandomID is stable per subscription and period, so a repeated
// pass never sends the notice twice.
func starsNoticeRandomID(sub domain.StarsSubscription) int64 {
	v := int64(0x5354_4152_0000_0000) ^ (sub.ID << 12) ^ int64(sub.Periods)
	if v < 0 {
		v = -v
	}
	if v == 0 {
		v = 1
	}
	return v
}
