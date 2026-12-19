package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"
)

// wave4-misc: an MTProto bot learns that its paid media was bought from
// updateBotPurchasedPaidMedia, the MTProto twin of the Bot API
// purchased_paid_media update (same rule: media the bot sold, with a
// non-empty payload). Sent once per purchase, not on a replayed payment.
func (r *Router) pushBotPurchasedPaidMedia(ctx context.Context, botID, buyerID int64, payload string) {
	if r == nil || botID == 0 || buyerID == 0 || payload == "" {
		return
	}
	update := &tg.UpdateBotPurchasedPaidMedia{UserID: buyerID, Payload: payload}
	users := r.tgUsersForIDs(ctx, botID, []int64{buyerID})
	if users == nil {
		users = []tg.UserClass{}
	}
	r.pushUserMessage(ctx, botID, "push bot purchased paid media", &tg.Updates{
		Updates: []tg.UpdateClass{update},
		Users:   users,
		Chats:   []tg.ChatClass{},
		Date:    int(r.clock.Now().Unix()),
	})
}
