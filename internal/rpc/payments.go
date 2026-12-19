package rpc

import (
	"context"
	"errors"
	"strconv"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"github.com/owpengram/owpengram-td/tlprofile"
	"telesrv/internal/compat/tdesktop"
	"telesrv/internal/domain"
)

// registerPayments registers payments.* RPCs. telesrv does not implement the
// channel/TON Star Gift economy: getStarsStatus/Subscriptions/Transactions
// serve the real personal Stars ledger (r.deps.Stars) when the target peer is
// the caller themselves, and fall back to a fixed zero-balance response for a
// channel-owned or TON peer (no channel/TON ledger exists yet) -- some client
// UIs load these unconditionally, and an error would hang or crash the
// screen where zero values render as "no Stars".
func (r *Router) registerPayments(d *tlprofile.Dispatcher) {
	registerRPC[*tg.PaymentsCanPurchaseStoreRequest](d, tlprofile.SemanticMethodPaymentsCanPurchaseStore, func(ctx context.Context, req *tg.PaymentsCanPurchaseStoreRequest) (any, error) {
		return r.onPaymentsCanPurchaseStore(ctx, req)
	})
	registerRPC[*tg.PaymentsGetBankCardDataRequest](d, tlprofile.SemanticMethodPaymentsGetBankCardData, func(ctx context.Context, req *tg.PaymentsGetBankCardDataRequest) (any, error) {
		return bankCardData(req.Number)
	})
	registerRPC[*tg.PaymentsAssignPlayMarketTransactionRequest](d, tlprofile.SemanticMethodPaymentsAssignPlayMarketTransaction, func(ctx context.Context, req *tg.PaymentsAssignPlayMarketTransactionRequest) (any, error) {
		return r.onPaymentsAssignPlayMarketTransaction(ctx, req)
	})
	registerRPC[*tg.PaymentsGetPremiumGiftCodeOptionsRequest](d, tlprofile.SemanticMethodPaymentsGetPremiumGiftCodeOptions, func(ctx context.Context, req *tg.PaymentsGetPremiumGiftCodeOptionsRequest) (any, error) {
		return r.onPaymentsGetPremiumGiftCodeOptions(ctx, req)
	})
	registerRPC[*tg.PaymentsGetPaymentFormRequest](d, tlprofile.SemanticMethodPaymentsGetPaymentForm, func(ctx context.Context, req *tg.PaymentsGetPaymentFormRequest) (any, error) {
		return r.onPaymentsGetPaymentForm(ctx, req)
	})
	// tdesktop's checkout panel calls validateRequestedInfo before it shows
	// any payment form; unregistered, the crypto Top Up checkout hung on a
	// spinner (NOT_IMPLEMENTED).
	registerRPC[*tg.PaymentsValidateRequestedInfoRequest](d, tlprofile.SemanticMethodPaymentsValidateRequestedInfo, func(ctx context.Context, req *tg.PaymentsValidateRequestedInfoRequest) (any, error) {
		return r.onPaymentsValidateRequestedInfo(ctx, req)
	})
	registerRPC[*tg.PaymentsSendStarsFormRequest](d, tlprofile.SemanticMethodPaymentsSendStarsForm, func(ctx context.Context, req *tg.PaymentsSendStarsFormRequest) (any, error) {
		return r.onPaymentsSendStarsForm(ctx, req)
	})
	// payments.sendPaymentForm settles a bot's XTR invoice and the crypto
	// Top Up / gift checkout (payments_crypto_topup.go); the dev Stars
	// provider (onPaymentsSendPaymentForm) stays unregistered.
	registerRPC[*tg.PaymentsSendPaymentFormRequest](d, tlprofile.SemanticMethodPaymentsSendPaymentForm, func(ctx context.Context, req *tg.PaymentsSendPaymentFormRequest) (any, error) {
		return r.onPaymentsSendPaymentFormDispatch(ctx, req)
	})
	registerRPC[*tg.PaymentsGetStarsTopupOptionsRequest](d, tlprofile.SemanticMethodPaymentsGetStarsTopupOptions, func(ctx context.Context, req *tg.PaymentsGetStarsTopupOptionsRequest) (any, error) {
		return r.onPaymentsGetStarsTopupOptions(ctx)
	})
	registerRPC[*tg.PaymentsGetStarsGiftOptionsRequest](d, tlprofile.SemanticMethodPaymentsGetStarsGiftOptions, func(ctx context.Context, req *tg.PaymentsGetStarsGiftOptionsRequest) (any, error) {
		return r.onPaymentsGetStarsGiftOptions(ctx, req)
	})
	registerRPC[*tg.PaymentsGetStarsStatusRequest](d, tlprofile.SemanticMethodPaymentsGetStarsStatus, func(ctx context.Context, layerRequest *tg.PaymentsGetStarsStatusRequest) (any, error) {
		return r.onPaymentsGetStarsStatus(ctx, layerRequest)
	})
	registerRPC[*tg.PaymentsGetStarsSubscriptionsRequest](d, tlprofile.SemanticMethodPaymentsGetStarsSubscriptions, func(ctx context.Context, req *tg.PaymentsGetStarsSubscriptionsRequest) (any, error) {
		return r.onPaymentsGetStarsSubscriptions(ctx, req)
	})
	registerRPC[*tg.PaymentsGetStarsTransactionsRequest](d, tlprofile.SemanticMethodPaymentsGetStarsTransactions, func(ctx context.Context, layerRequest *tg.PaymentsGetStarsTransactionsRequest) (any, error) {
		return r.onPaymentsGetStarsTransactions(ctx, layerRequest)
	})
	registerRPC[*tg.PaymentsGetStarsRevenueAdsAccountURLRequest](d, tlprofile.SemanticMethodPaymentsGetStarsRevenueAdsAccountURL, func(ctx context.Context, layerRequest *tg.PaymentsGetStarsRevenueAdsAccountURLRequest) (any, error) {
		peer := layerRequest.
			Peer
		_ = peer

		userID, _, err := r.currentUserID(ctx)
		if err != nil {
			return nil, internalErr()
		}
		if _, err := r.checkedDomainPeerFromInputPeer(ctx, userID, peer); err != nil {
			return nil, err
		}
		return &tg.PaymentsStarsRevenueAdsAccountURL{URL: r.publicLink("")}, nil
	})
	registerRPC[*tg.PaymentsGetStarsRevenueStatsRequest](d, tlprofile.SemanticMethodPaymentsGetStarsRevenueStats, func(ctx context.Context, req *tg.PaymentsGetStarsRevenueStatsRequest) (any, error) {
		return r.onPaymentsGetStarsRevenueStats(ctx, req)
	})
	registerRPC[*tg.PaymentsGetStarGiftsRequest](d, tlprofile.SemanticMethodPaymentsGetStarGifts, func(ctx context.Context, layerRequest *tg.PaymentsGetStarGiftsRequest) (any, error) {
		return r.onPaymentsGetStarGifts(ctx, layerRequest.Hash)
	})
	registerRPC[*tg.PaymentsGetSavedStarGiftsRequest](d, tlprofile.SemanticMethodPaymentsGetSavedStarGifts, func(ctx context.Context, layerRequest *tg.PaymentsGetSavedStarGiftsRequest) (any, error) {
		return r.onPaymentsGetSavedStarGifts(ctx, layerRequest)
	})
	registerRPC[*tg.PaymentsSaveStarGiftRequest](d, tlprofile.SemanticMethodPaymentsSaveStarGift, func(ctx context.Context, layerRequest *tg.PaymentsSaveStarGiftRequest) (any, error) {
		return r.onPaymentsSaveStarGift(ctx, layerRequest)
	})
	registerRPC[*tg.PaymentsConvertStarGiftRequest](d, tlprofile.SemanticMethodPaymentsConvertStarGift, func(ctx context.Context, layerRequest *tg.PaymentsConvertStarGiftRequest) (any, error) {
		return r.onPaymentsConvertStarGift(ctx, layerRequest.Stargift)
	})
	registerRPC[*tg.PaymentsGetStarGiftActiveAuctionsRequest](d, tlprofile.SemanticMethodPaymentsGetStarGiftActiveAuctions, func(ctx context.Context, layerRequest *tg.PaymentsGetStarGiftActiveAuctionsRequest) (any, error) {
		return r.onPaymentsGetStarGiftActiveAuctions(ctx, layerRequest)
	})
	registerRPC[*tg.PaymentsGetStarGiftCollectionsRequest](d, tlprofile.SemanticMethodPaymentsGetStarGiftCollections, func(ctx context.Context, layerRequest *tg.PaymentsGetStarGiftCollectionsRequest) (any, error) {
		return r.onPaymentsGetStarGiftCollections(ctx, layerRequest)
	})
	r.registerStarGiftLifecycle(d)
	r.registerStarsMoney(d) // wave3-money
	r.registerStarRef(d)    // wave3-affiliate
}

// registerStarGiftLifecycle wires everything past the plain buy/save/convert
// flow: collectible upgrade, crafting, resale and offers, transfer, auction
// state and profile collections. The paid steps (upgrade, transfer, resale,
// auction bid) settle through getPaymentForm/sendStarsForm above; these are
// the calls the client makes around them. Leaving any of them unregistered
// makes the matching client button silently do nothing (NOT_IMPLEMENTED).
func (r *Router) registerStarGiftLifecycle(d *tlprofile.Dispatcher) {
	registerRPC[*tg.PaymentsCheckCanSendGiftRequest](d, tlprofile.SemanticMethodPaymentsCheckCanSendGift, func(ctx context.Context, req *tg.PaymentsCheckCanSendGiftRequest) (any, error) {
		return r.onPaymentsCheckCanSendGift(ctx, req)
	})
	registerRPC[*tg.PaymentsGetSavedStarGiftRequest](d, tlprofile.SemanticMethodPaymentsGetSavedStarGift, func(ctx context.Context, req *tg.PaymentsGetSavedStarGiftRequest) (any, error) {
		return r.onPaymentsGetSavedStarGift(ctx, req.Stargift)
	})
	registerRPC[*tg.PaymentsGetStarGiftUpgradePreviewRequest](d, tlprofile.SemanticMethodPaymentsGetStarGiftUpgradePreview, func(ctx context.Context, req *tg.PaymentsGetStarGiftUpgradePreviewRequest) (any, error) {
		return r.onPaymentsGetStarGiftUpgradePreview(ctx, req.GiftID)
	})
	registerRPC[*tg.PaymentsGetStarGiftUpgradeAttributesRequest](d, tlprofile.SemanticMethodPaymentsGetStarGiftUpgradeAttributes, func(ctx context.Context, req *tg.PaymentsGetStarGiftUpgradeAttributesRequest) (any, error) {
		return r.onPaymentsGetStarGiftUpgradeAttributes(ctx, req.GiftID)
	})
	registerRPC[*tg.PaymentsUpgradeStarGiftRequest](d, tlprofile.SemanticMethodPaymentsUpgradeStarGift, func(ctx context.Context, req *tg.PaymentsUpgradeStarGiftRequest) (any, error) {
		return r.onPaymentsUpgradeStarGift(ctx, req)
	})
	registerRPC[*tg.PaymentsGetUniqueStarGiftRequest](d, tlprofile.SemanticMethodPaymentsGetUniqueStarGift, func(ctx context.Context, req *tg.PaymentsGetUniqueStarGiftRequest) (any, error) {
		return r.onPaymentsGetUniqueStarGift(ctx, req.Slug)
	})
	registerRPC[*tg.PaymentsGetUniqueStarGiftValueInfoRequest](d, tlprofile.SemanticMethodPaymentsGetUniqueStarGiftValueInfo, func(ctx context.Context, req *tg.PaymentsGetUniqueStarGiftValueInfoRequest) (any, error) {
		return r.onPaymentsGetUniqueStarGiftValueInfo(ctx, req)
	})
	registerRPC[*tg.PaymentsGetResaleStarGiftsRequest](d, tlprofile.SemanticMethodPaymentsGetResaleStarGifts, func(ctx context.Context, req *tg.PaymentsGetResaleStarGiftsRequest) (any, error) {
		return r.onPaymentsGetResaleStarGifts(ctx, req)
	})
	registerRPC[*tg.PaymentsUpdateStarGiftPriceRequest](d, tlprofile.SemanticMethodPaymentsUpdateStarGiftPrice, func(ctx context.Context, req *tg.PaymentsUpdateStarGiftPriceRequest) (any, error) {
		return r.onPaymentsUpdateStarGiftPrice(ctx, req)
	})
	registerRPC[*tg.PaymentsTransferStarGiftRequest](d, tlprofile.SemanticMethodPaymentsTransferStarGift, func(ctx context.Context, req *tg.PaymentsTransferStarGiftRequest) (any, error) {
		return r.onPaymentsTransferStarGift(ctx, req)
	})
	registerRPC[*tg.PaymentsGetStarGiftWithdrawalURLRequest](d, tlprofile.SemanticMethodPaymentsGetStarGiftWithdrawalURL, func(ctx context.Context, req *tg.PaymentsGetStarGiftWithdrawalURLRequest) (any, error) {
		return r.onPaymentsGetStarGiftWithdrawalURL(ctx, req)
	})
	registerRPC[*tg.PaymentsGetStarGiftWithdrawalURLLegacyRequest](d, tlprofile.SemanticMethodPaymentsGetStarGiftWithdrawalURLLegacy, func(ctx context.Context, req *tg.PaymentsGetStarGiftWithdrawalURLLegacyRequest) (any, error) {
		return r.onPaymentsGetStarGiftWithdrawalURLLegacy(ctx, req)
	})
	registerRPC[*tg.PaymentsDeleteStarGiftRequest](d, tlprofile.SemanticMethodPaymentsDeleteStarGift, func(ctx context.Context, req *tg.PaymentsDeleteStarGiftRequest) (any, error) {
		return r.onPaymentsDeleteStarGift(ctx, req)
	})
	registerRPC[*tg.PaymentsSendStarGiftOfferRequest](d, tlprofile.SemanticMethodPaymentsSendStarGiftOffer, func(ctx context.Context, req *tg.PaymentsSendStarGiftOfferRequest) (any, error) {
		return r.onPaymentsSendStarGiftOffer(ctx, req)
	})
	registerRPC[*tg.PaymentsResolveStarGiftOfferRequest](d, tlprofile.SemanticMethodPaymentsResolveStarGiftOffer, func(ctx context.Context, req *tg.PaymentsResolveStarGiftOfferRequest) (any, error) {
		return r.onPaymentsResolveStarGiftOffer(ctx, req)
	})
	registerRPC[*tg.PaymentsGetCraftStarGiftsRequest](d, tlprofile.SemanticMethodPaymentsGetCraftStarGifts, func(ctx context.Context, req *tg.PaymentsGetCraftStarGiftsRequest) (any, error) {
		return r.onPaymentsGetCraftStarGifts(ctx, req)
	})
	registerRPC[*tg.PaymentsCraftStarGiftRequest](d, tlprofile.SemanticMethodPaymentsCraftStarGift, func(ctx context.Context, req *tg.PaymentsCraftStarGiftRequest) (any, error) {
		return r.onPaymentsCraftStarGift(ctx, req)
	})
	registerRPC[*tg.PaymentsGetStarGiftAuctionStateRequest](d, tlprofile.SemanticMethodPaymentsGetStarGiftAuctionState, func(ctx context.Context, req *tg.PaymentsGetStarGiftAuctionStateRequest) (any, error) {
		return r.onPaymentsGetStarGiftAuctionState(ctx, req)
	})
	registerRPC[*tg.PaymentsGetStarGiftAuctionAcquiredGiftsRequest](d, tlprofile.SemanticMethodPaymentsGetStarGiftAuctionAcquiredGifts, func(ctx context.Context, req *tg.PaymentsGetStarGiftAuctionAcquiredGiftsRequest) (any, error) {
		return r.onPaymentsGetStarGiftAuctionAcquiredGifts(ctx, req)
	})
	registerRPC[*tg.PaymentsToggleChatStarGiftNotificationsRequest](d, tlprofile.SemanticMethodPaymentsToggleChatStarGiftNotifications, func(ctx context.Context, req *tg.PaymentsToggleChatStarGiftNotificationsRequest) (any, error) {
		return r.onPaymentsToggleChatStarGiftNotifications(ctx, req)
	})
	registerRPC[*tg.PaymentsCreateStarGiftCollectionRequest](d, tlprofile.SemanticMethodPaymentsCreateStarGiftCollection, func(ctx context.Context, req *tg.PaymentsCreateStarGiftCollectionRequest) (any, error) {
		return r.onPaymentsCreateStarGiftCollection(ctx, req)
	})
	registerRPC[*tg.PaymentsUpdateStarGiftCollectionRequest](d, tlprofile.SemanticMethodPaymentsUpdateStarGiftCollection, func(ctx context.Context, req *tg.PaymentsUpdateStarGiftCollectionRequest) (any, error) {
		return r.onPaymentsUpdateStarGiftCollection(ctx, req)
	})
	registerRPC[*tg.PaymentsDeleteStarGiftCollectionRequest](d, tlprofile.SemanticMethodPaymentsDeleteStarGiftCollection, func(ctx context.Context, req *tg.PaymentsDeleteStarGiftCollectionRequest) (any, error) {
		return r.onPaymentsDeleteStarGiftCollection(ctx, req)
	})
	registerRPC[*tg.PaymentsReorderStarGiftCollectionsRequest](d, tlprofile.SemanticMethodPaymentsReorderStarGiftCollections, func(ctx context.Context, req *tg.PaymentsReorderStarGiftCollectionsRequest) (any, error) {
		return r.onPaymentsReorderStarGiftCollections(ctx, req)
	})
	registerRPC[*tg.PaymentsToggleStarGiftsPinnedToTopRequest](d, tlprofile.SemanticMethodPaymentsToggleStarGiftsPinnedToTop, func(ctx context.Context, req *tg.PaymentsToggleStarGiftsPinnedToTopRequest) (any, error) {
		return r.onPaymentsToggleStarGiftsPinnedToTop(ctx, req)
	})
}

func (r *Router) onPaymentsCanPurchaseStore(ctx context.Context, _ *tg.PaymentsCanPurchaseStoreRequest) (bool, error) {
	if _, _, err := r.currentUserID(ctx); err != nil {
		return false, internalErr()
	}
	// telesrv deliberately exposes no Google Play products or receipt verifier.
	// DrKLO is steered to the invoice flow by appConfig; if a stale client still
	// reaches this preflight, fail closed instead of authorizing an unverifiable
	// external charge.
	return false, nil
}

func (r *Router) onPaymentsAssignPlayMarketTransaction(ctx context.Context, _ *tg.PaymentsAssignPlayMarketTransactionRequest) (tg.UpdatesClass, error) {
	if _, _, err := r.currentUserID(ctx); err != nil {
		return nil, internalErr()
	}
	return nil, tgerr.New(400, "STORE_PAYMENT_UNAVAILABLE")
}

// onPaymentsGetStarsRevenueStats: telesrv has no channel Star Gift economy, so
// a channel or personal peer gets the zero-balance compatibility response. A
// bot peer owned by the viewer reports the bot Stars wallet (XTR invoice
// proceeds).
func (r *Router) onPaymentsGetStarsRevenueStats(ctx context.Context, req *tg.PaymentsGetStarsRevenueStatsRequest) (*tg.PaymentsStarsRevenueStats, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if req == nil {
		return nil, peerIDInvalidErr()
	}
	owner, err := r.checkedDomainPeerFromInputPeer(ctx, userID, req.Peer)
	if err != nil {
		return nil, err
	}
	ton := req.GetTon()
	// The bot wallet is XTR-only: there is no TON variant of bot invoice
	// proceeds, so a ton=true request keeps the bounded stub.
	if !ton && owner.Type == domain.PeerTypeUser {
		botID, createdAt, ok, err := r.botStarsWalletOwner(ctx, userID, req.Peer)
		if err != nil {
			return nil, err
		}
		if ok {
			return r.botStarsRevenueStats(ctx, userID, botID, createdAt, ton)
		}
	}
	// wave3-money: the channel wallet, for the people who manage its Stars.
	if !ton && owner.Type == domain.PeerTypeChannel {
		if view, ok := r.channelStarsWalletOwner(ctx, userID, req.Peer); ok {
			return r.channelStarsRevenueStats(ctx, view)
		}
	}
	return tdesktop.StarsRevenueStats(ton), nil
}

// onPaymentsGetStarsStatus resolves the caller's own Stars balance from the
// real ledger. A channel-owned or TON peer falls back to the fixed
// zero-balance response -- neither ledger exists yet.
func (r *Router) onPaymentsGetStarsStatus(ctx context.Context, req *tg.PaymentsGetStarsStatusRequest) (*tg.PaymentsStarsStatus, error) {
	// A bot wallet is addressed by the bot peer, which the personal ledger
	// owner check rejects. TDesktop reaches the bot earn screen through this
	// method and hides the balance section while it reads zero.
	if req != nil {
		if status, handled, err := r.botStarsWalletStatus(ctx, req); handled {
			return status, err
		}
	}
	userID, owner, err := r.starsLedgerOwnerForPeer(ctx, req.GetPeer())
	if err != nil {
		return nil, err
	}
	ton := req != nil && req.GetTon()
	if !ton && owner.Type == domain.PeerTypeChannel { // wave3-money
		if view, ok := r.channelStarsWalletOwner(ctx, userID, req.GetPeer()); ok {
			return r.channelStarsWalletStatus(ctx, userID, view)
		}
	}
	if ton || owner.Type != domain.PeerTypeUser || r.deps.Stars == nil {
		if ton {
			return emptyStarsStatus(&tg.StarsTonAmount{}), nil
		}
		return emptyStarsStatus(&tg.StarsAmount{}), nil
	}
	bal, err := r.deps.Stars.GetBalance(ctx, userID)
	if err != nil {
		return nil, starsErr(err)
	}
	return emptyStarsStatus(&tg.StarsAmount{Amount: bal.Balance}), nil
}

// onPaymentsGetStarsSubscriptions returns the authoritative current balance
// with the caller's Stars subscriptions to bots and channels (wave3-money,
// stars_money_subscriptions.go).
func (r *Router) onPaymentsGetStarsSubscriptions(ctx context.Context, req *tg.PaymentsGetStarsSubscriptionsRequest) (*tg.PaymentsStarsStatus, error) {
	if req == nil || len(req.Offset) > domain.MaxStarsTransactionsOffsetBytes {
		return nil, inputRequestInvalidErr()
	}
	userID, owner, err := r.starsLedgerOwnerForPeer(ctx, req.Peer)
	if err != nil {
		return nil, err
	}
	if owner.Type != domain.PeerTypeUser || owner.ID != userID {
		return nil, peerIDInvalidErr()
	}
	if r.deps.Stars == nil {
		return emptyStarsStatus(&tg.StarsAmount{}), nil
	}
	balance, err := r.deps.Stars.GetBalance(ctx, userID)
	if err != nil {
		return nil, starsErr(err)
	}
	return r.starsSubscriptionsStatus(ctx, userID, req, balance.Balance) // wave3-money
}

// onPaymentsGetStarsTransactions returns keyset-paginated Stars history for
// the caller's own balance (same envelope as starsStatus). The last page must
// omit next_offset (flag unset), or DrKLO paginates forever. A channel-owned
// or TON peer falls back to the fixed zero-balance, empty-history response.
func (r *Router) onPaymentsGetStarsTransactions(ctx context.Context, req *tg.PaymentsGetStarsTransactionsRequest) (*tg.PaymentsStarsStatus, error) {
	// Bot wallet history is addressed by the bot peer itself; resolve it
	// before the personal ledger owner check, which rejects foreign users.
	if req != nil {
		if status, handled, err := r.botStarsWalletTransactions(ctx, req); handled {
			return status, err
		}
	}
	var peer tg.InputPeerClass
	if req != nil {
		peer = req.Peer
	}
	userID, owner, err := r.starsLedgerOwnerForPeer(ctx, peer)
	if err != nil {
		return nil, err
	}
	if subID, ok := req.GetSubscriptionID(); ok && owner.Type == domain.PeerTypeUser && r.deps.Stars != nil { // wave3-money
		balance, err := r.deps.Stars.GetBalance(ctx, userID)
		if err != nil {
			return nil, starsErr(err)
		}
		return r.starsSubscriptionHistory(ctx, userID, subID, balance.Balance)
	}
	query, err := starsTransactionQuery(req)
	if err != nil {
		return nil, err
	}
	ton := req != nil && req.GetTon()
	if !ton && owner.Type == domain.PeerTypeChannel { // wave3-money
		if view, ok := r.channelStarsWalletOwner(ctx, userID, peer); ok {
			return r.channelStarsWalletTransactions(ctx, userID, view, req)
		}
	}
	if ton || owner.Type != domain.PeerTypeUser || r.deps.Stars == nil {
		if ton {
			return emptyStarsStatus(&tg.StarsTonAmount{}), nil
		}
		return emptyStarsStatus(&tg.StarsAmount{}), nil
	}
	page, err := r.deps.Stars.ListTransactions(ctx, userID, query)
	if err != nil {
		return nil, starsErr(err)
	}
	r.decorateStarRefTransactions(ctx, starRefLedgerPersonal, page.Transactions) // wave3-affiliate
	out := emptyStarsStatus(&tg.StarsAmount{Amount: page.Balance})
	if txns := tgStarsTransactions(page.Transactions); len(txns) > 0 {
		out.SetHistory(txns)
	}
	if page.NextOffset != "" {
		out.SetNextOffset(page.NextOffset)
	}
	// Enrich the user counterparties mentioned in history (channel
	// counterparties go into Chats once the channel ledger exists).
	if ids := starsTransactionUserIDs(page.Transactions); len(ids) > 0 {
		out.Users = tgUsersForViewer(userID, r.domainUsersForIDs(ctx, userID, ids))
	}
	return out, nil
}

func starsTransactionQuery(req *tg.PaymentsGetStarsTransactionsRequest) (domain.StarsTransactionQuery, error) {
	if req == nil {
		return domain.StarsTransactionQuery{}, inputRequestInvalidErr()
	}
	inbound, outbound := req.GetInbound(), req.GetOutbound()
	if inbound && outbound {
		return domain.StarsTransactionQuery{}, inputRequestInvalidErr()
	}
	if _, ok := req.GetSubscriptionID(); ok {
		// A personal subscription history is answered before this
		// (starsSubscriptionHistory). Do not silently return the unfiltered
		// ledger for a requested subscription anywhere else.
		return domain.StarsTransactionQuery{}, subscriptionIDInvalidErr()
	}
	direction := domain.StarsTransactionDirectionAll
	if inbound {
		direction = domain.StarsTransactionDirectionIncoming
	} else if outbound {
		direction = domain.StarsTransactionDirectionOutgoing
	}
	limit := req.Limit
	if limit <= 0 || limit > domain.MaxStarsTransactionsLimit {
		limit = domain.MaxStarsTransactionsLimit
	}
	return domain.StarsTransactionQuery{
		Offset:    req.Offset,
		Limit:     limit,
		Direction: direction,
		Ascending: req.GetAscending(),
	}, nil
}

// starsLedgerOwnerForPeer resolves the caller and the requested ledger owner.
// A self peer is always allowed; a channel peer is resolved (so a bad input
// still fails loudly) but its ledger is not backed yet -- callers fall back to
// the zero-balance response rather than erroring, matching every other
// unimplemented-ledger path in this file.
func (r *Router) starsLedgerOwnerForPeer(ctx context.Context, input tg.InputPeerClass) (int64, domain.Peer, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return 0, domain.Peer{}, internalErr()
	}
	owner, err := r.checkedDomainPeerFromInputPeer(ctx, userID, input)
	if err != nil {
		return 0, domain.Peer{}, err
	}
	if owner.Type == domain.PeerTypeUser && owner.ID != userID {
		return 0, domain.Peer{}, peerIDInvalidErr()
	}
	return userID, owner, nil
}

// emptyStarsStatus builds a minimal valid payments.starsStatus (chats/users
// are non-nullable vectors, but may be empty).
func emptyStarsStatus(balance tg.StarsAmountClass) *tg.PaymentsStarsStatus {
	return &tg.PaymentsStarsStatus{
		Balance: balance,
		Chats:   []tg.ChatClass{},
		Users:   []tg.UserClass{},
	}
}

func tgStarsTransactions(in []domain.StarsTransaction) []tg.StarsTransaction {
	out := make([]tg.StarsTransaction, 0, len(in))
	for _, t := range in {
		item := tg.StarsTransaction{
			ID:     strconv.FormatInt(t.ID, 10),
			Amount: &tg.StarsAmount{Amount: t.Amount},
			Date:   t.Date,
			Peer:   tgStarsTransactionPeer(t),
		}
		if title := domain.StarsTransactionDisplayTitle(t.Reason, t.Title); title != "" {
			item.SetTitle(title)
		}
		if t.Description != "" {
			item.SetDescription(t.Description)
		}
		switch t.Reason {
		case domain.StarsReasonReaction:
			item.Reaction = true
		case domain.StarsReasonPaidMessage:
			item.SetPaidMessages(1)
		case domain.StarsReasonGift:
			item.Gift = true
		case domain.StarsReasonGiftUpgrade:
			// Telegram Desktop treats stargift_upgrade as a promise that the
			// optional stargift field contains a unique gift and immediately
			// dereferences its model document while building the history row.
			// The compact ledger projection currently has no StarGift payload,
			// so advertising the flag produces a client-side access violation.
			// Keep the transaction visible through its title/description and only
			// restore this flag together with a complete unique-gift projection.
		case domain.StarsReasonGiftResale:
			item.StargiftResale = true
		case domain.StarsReasonGiftPrepaid:
			item.StargiftPrepaidUpgrade = true
		case domain.StarsReasonGiftDrop:
			item.StargiftDropOriginalDetails = true
		case domain.StarsReasonGiftAuction:
			item.StargiftAuctionBid = true
		case domain.StarsReasonGiftOffer:
			item.Offer = true
		case domain.StarsReasonPremium:
			if t.PremiumMonths > 0 {
				item.SetPremiumGiftMonths(t.PremiumMonths)
			}
		case domain.StarsReasonSubscription: // wave3-money: the only period Telegram sells
			item.SetSubscriptionPeriod(domain.StarsSubscriptionPeriod)
		case domain.StarsReasonSuggestedPost: // suggested-money: the escrow coming back
			item.Refund = domain.IsSuggestedPostRefundLedgerKey(t.LedgerKey)
		}
		applyStarRefTransactionFields(&item, t) // wave3-affiliate
		out = append(out, item)
	}
	return out
}

// tgStarsTransactionPeer picks the counterparty constructor: server-issued
// Stars (grant, top-up, monthly claim, donation deposit) come from the
// server's own service account (777000), Premium and crypto purchases from
// the Premium bot, a real peer through tgPeer, and anything else falls back to
// Unsupported (the Peer field is required, never nil). Fragment is never used:
// it exists only on Telegram's own servers, so "Fragment" rows would be false
// here.
//
// A crypto purchase (our own checkout: server wallet or NOWPayments) is
// mapped at read time, so rows already stored render the same way. Every
// client shows the Premium bot peer as a neutral top-up: Android "Stars
// Top-Up Bot", Desktop "Stars Top-Up" / "Premium Bot", iOS "Stars Top-Up"
// via Premium Bot, Web "Stars Bot"; Fragment would claim "Purchase from
// Fragment" (and the store peers claim Google Play / App Store).
func tgStarsTransactionPeer(t domain.StarsTransaction) tg.StarsTransactionPeerClass {
	switch t.Reason {
	case domain.StarsReasonGrant, domain.StarsReasonTopup, domain.StarsReasonMonthlyClaim, domain.StarsReasonDonationDeposit:
		return &tg.StarsTransactionPeer{Peer: &tg.PeerUser{UserID: domain.OfficialSystemUserID}}
	case domain.StarsReasonPremium, domain.StarsReasonCryptoPurchase:
		return &tg.StarsTransactionPeerPremiumBot{}
	}
	if t.Peer.Type != "" && t.Peer.ID != 0 {
		if p := tgPeer(t.Peer); p != nil {
			return &tg.StarsTransactionPeer{Peer: p}
		}
	}
	return &tg.StarsTransactionPeerUnsupported{}
}

// starsTransactionUserIDs collects the deduplicated user counterparty ids
// mentioned in a page of transactions.
func starsTransactionUserIDs(in []domain.StarsTransaction) []int64 {
	seen := make(map[int64]struct{}, len(in))
	ids := make([]int64, 0, len(in))
	add := func(id int64) {
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	for _, t := range in {
		if t.StarRefPeer.Type == domain.PeerTypeUser && t.StarRefPeer.ID > 0 { // wave3-affiliate
			add(t.StarRefPeer.ID)
		}
		if starsTransactionFromSystemUser(t.Reason) {
			add(domain.OfficialSystemUserID)
			continue
		}
		if t.Peer.Type != domain.PeerTypeUser || t.Peer.ID == 0 {
			continue
		}
		add(t.Peer.ID)
	}
	return ids
}

// starsTransactionFromSystemUser reports whether tgStarsTransactionPeer shows
// the row as coming from the service account, whose user object must then be
// sent along with the history.
func starsTransactionFromSystemUser(reason domain.StarsTransactionReason) bool {
	switch reason {
	case domain.StarsReasonGrant, domain.StarsReasonTopup, domain.StarsReasonMonthlyClaim, domain.StarsReasonDonationDeposit:
		return true
	}
	return false
}

// starsErr maps a Stars ledger domain error to a client-recognizable tgerr.
func starsErr(err error) error {
	var paidOnly *domain.StarsPaidOnlyError
	switch {
	case errors.As(err, &paidOnly) && paidOnly.Covered():
		// The whole balance covers the price; only bought Stars are short.
		// BALANCE_TOO_LOW here makes Android retry in a loop (its own check
		// sees enough Stars), so this gets its own error; the explanation
		// comes as the stars_paid_only popup.
		return starsPaidOnlyErr()
	case errors.Is(err, domain.ErrStarsInsufficient), errors.Is(err, domain.ErrStarsPaidOnly):
		return balanceTooLowErr()
	case errors.Is(err, domain.ErrStarsInvalidAmount):
		return starsAmountInvalidErr()
	default:
		return internalErr()
	}
}
