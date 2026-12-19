package rpc

import (
	"context"

	"telesrv/internal/domain"
)

// wave3-affiliate: the affiliate side of Bot API getStarTransactions. The
// paid bot's own entry gets AffiliateInfo (affiliate_user or affiliate_chat,
// commission_per_mille, amount); an affiliate bot's commission entry is a
// TransactionPartnerAffiliateProgram (sponsor_user, commission_per_mille).
// It returns the affiliate user ids the entries name, for the users list.
func (r *Router) attachStarRefToLedger(ctx context.Context, botID int64, entries []domain.BotStarsLedgerEntry) []int64 {
	refs := r.starRefPrograms()
	if refs == nil || len(entries) == 0 {
		return nil
	}
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.ChargeID == "" {
			continue
		}
		key, _ := domain.StarRefChargeKeyOf(entry.ChargeID)
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil
	}
	infos, err := refs.StarRefLedgerInfo(ctx, keys)
	if err != nil || len(infos) == 0 {
		return nil
	}
	var userIDs, channelIDs []int64
	for i := range entries {
		entry := &entries[i]
		if entry.ChargeID == "" {
			continue
		}
		key, affiliateSide := domain.StarRefChargeKeyOf(entry.ChargeID)
		info, ok := infos[key]
		if !ok {
			continue
		}
		if entry.Reason == domain.StarsReasonStarRefCommission {
			if affiliateSide && info.Affiliate.Kind == domain.StarRefAffiliateBot && info.Affiliate.ID == botID {
				entry.StarRef = &domain.BotStarsLedgerStarRef{Sponsor: info.BotUserID, CommissionPermille: info.CommissionPermille}
			}
			continue
		}
		if affiliateSide || info.BotUserID != botID {
			continue
		}
		amount := info.CommissionAmount
		if entry.Amount < 0 {
			amount = -info.ReversedAmount
		}
		entry.StarRef = &domain.BotStarsLedgerStarRef{
			Affiliate: info.Affiliate.Peer(), CommissionPermille: info.CommissionPermille, CommissionAmount: amount,
		}
		if info.Affiliate.Kind == domain.StarRefAffiliateChannel {
			channelIDs = append(channelIDs, info.Affiliate.ID)
		} else {
			userIDs = append(userIDs, info.Affiliate.ID)
		}
	}
	if len(channelIDs) > 0 && r.deps.Channels != nil {
		if views, err := r.deps.Channels.GetChannels(ctx, botID, channelIDs); err == nil {
			byID := make(map[int64]domain.Channel, len(views))
			for _, view := range views {
				byID[view.Channel.ID] = view.Channel
			}
			for i := range entries {
				ref := entries[i].StarRef
				if ref == nil || ref.Affiliate.Type != domain.PeerTypeChannel {
					continue
				}
				if channel, ok := byID[ref.Affiliate.ID]; ok {
					copied := channel
					ref.AffiliateChannel = &copied
				}
			}
		}
	}
	return userIDs
}
