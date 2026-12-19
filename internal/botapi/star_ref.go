package botapi

import "telesrv/internal/domain"

// wave3-affiliate: the affiliate side of getStarTransactions.

// apiAffiliateProgramPartner is TransactionPartnerAffiliateProgram: a
// commission the bot earned as an affiliate of the sponsor bot.
func apiAffiliateProgramPartner(entry domain.BotStarsLedgerEntry, sponsor domain.User) map[string]any {
	out := map[string]any{"type": "affiliate_program", "sponsor_user": apiUser(sponsor)}
	if entry.StarRef != nil {
		out["commission_per_mille"] = entry.StarRef.CommissionPermille
	}
	return out
}

// apiAttachAffiliateInfo adds AffiliateInfo to an invoice or paid media
// payment the bot received from a referred user (and to its refund, with a
// negative amount).
func apiAttachAffiliateInfo(partner map[string]any, entry domain.BotStarsLedgerEntry, users map[int64]domain.User) {
	ref := entry.StarRef
	if ref == nil || ref.Affiliate.ID == 0 || partner["type"] != "user" {
		return
	}
	info := map[string]any{"commission_per_mille": ref.CommissionPermille, "amount": ref.CommissionAmount}
	switch ref.Affiliate.Type {
	case domain.PeerTypeChannel:
		var channels map[int64]domain.Channel
		if ref.AffiliateChannel != nil {
			channels = map[int64]domain.Channel{ref.AffiliateChannel.ID: *ref.AffiliateChannel}
		}
		info["affiliate_chat"] = apiChat(ref.Affiliate, users, channels)
	default:
		if user, ok := users[ref.Affiliate.ID]; ok {
			info["affiliate_user"] = apiUser(user)
		}
	}
	partner["affiliate"] = info
}
