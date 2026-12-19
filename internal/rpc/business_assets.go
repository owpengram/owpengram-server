package rpc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave4-business: the business account's Stars, gifts and stories through a
// connected bot. Every Stars or gift movement runs through the same ledger
// paths as the owner's own clients (the wave-3 money base and the star gift
// lifecycle store), with the owner as the actor, so the purchased-only rule,
// the hold of bot earnings and the idempotency keys apply unchanged.

type businessStarsLedger interface {
	BusinessStarsTransferAvailable() bool
	TransferBusinessStars(ctx context.Context, req domain.BusinessStarsTransfer) (domain.BusinessStarsTransferResult, error)
}

// BotAPIBusinessStarBalance is getBusinessAccountStarBalance
// (can_view_gifts_and_stars).
func (r *Router) BotAPIBusinessStarBalance(ctx context.Context, botID int64, connectionID string) (int64, error) {
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.ViewGifts })
	if err != nil {
		return 0, err
	}
	if r.deps.Stars == nil {
		return 0, nil
	}
	balance, err := r.deps.Stars.GetBalance(ctx, conn.OwnerUserID)
	if err != nil {
		return 0, err
	}
	return balance.Balance, nil
}

// BotAPITransferBusinessStars is transferBusinessAccountStars
// (can_transfer_stars): Stars move from the business account to the bot's
// own balance as one ledger entry. Each call is a new transfer, as in
// Telegram; the per-call key makes a replay of the same call (a retried
// transaction) move nothing twice.
func (r *Router) BotAPITransferBusinessStars(ctx context.Context, botID int64, connectionID string, amount int64) (bool, error) {
	if amount < 1 || amount > domain.MaxBusinessStarTransfer {
		return false, errors.New("STAR_COUNT_INVALID")
	}
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.TransferStars })
	if err != nil {
		return false, err
	}
	ledger, ok := r.deps.Gifts.(businessStarsLedger)
	if !ok || !ledger.BusinessStarsTransferAvailable() {
		return false, errors.New("METHOD_NOT_FOUND")
	}
	key, err := businessRandomKey()
	if err != nil {
		return false, err
	}
	res, err := ledger.TransferBusinessStars(ctx, domain.BusinessStarsTransfer{
		OwnerUserID: conn.OwnerUserID, BotUserID: botID, Amount: amount,
		Key: key, Date: int(r.clock.Now().Unix()),
	})
	if err != nil {
		if errors.Is(err, domain.ErrStarsInsufficient) {
			return false, errors.New("BALANCE_TOO_LOW")
		}
		return false, err
	}
	r.pushUserUpdates(ctx, conn.OwnerUserID, &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateStarsBalance{Balance: &tg.StarsAmount{Amount: res.OwnerBalance}}},
		Date:    int(r.clock.Now().Unix()),
	})
	return true, nil
}

func businessRandomKey() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// BotAPIBusinessAccountGifts is getBusinessAccountGifts
// (can_view_gifts_and_stars).
func (r *Router) BotAPIBusinessAccountGifts(ctx context.Context, botID int64, connectionID string, filter domain.BotAPIOwnedGiftsFilter) (domain.BotAPIBusinessOwnedGifts, error) {
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.ViewGifts })
	if err != nil {
		return domain.BotAPIBusinessOwnedGifts{}, err
	}
	out := domain.BotAPIBusinessOwnedGifts{Catalog: map[int64]domain.StarGift{}}
	if r.deps.Gifts == nil {
		return out, nil
	}
	limit := filter.Limit
	if limit <= 0 || limit > domain.MaxSavedStarGiftsLimit {
		limit = domain.MaxSavedStarGiftsLimit
	}
	if len(filter.Offset) > domain.MaxStarGiftsOffsetBytes {
		return out, errors.New("OFFSET_INVALID")
	}
	page, err := r.deps.Gifts.ListSavedFiltered(ctx, domain.SavedStarGiftFilter{
		Owner:               domain.Peer{Type: domain.PeerTypeUser, ID: conn.OwnerUserID},
		ExcludeUnsaved:      filter.ExcludeUnsaved,
		ExcludeSaved:        filter.ExcludeSaved,
		ExcludeUnlimited:    filter.ExcludeUnlimited,
		ExcludeUnique:       filter.ExcludeUnique,
		ExcludeUpgradable:   filter.ExcludeLimitedUpgradable,
		ExcludeUnupgradable: filter.ExcludeLimitedNonUpgradable,
		Offset:              filter.Offset,
		Limit:               limit,
	})
	if err != nil {
		return out, internalErr()
	}
	out.Total, out.NextOffset, out.Gifts = page.Count, page.NextOffset, page.Gifts
	out.Now = int(r.clock.Now().Unix())
	seenUsers := map[int64]bool{}
	for _, saved := range page.Gifts {
		if _, ok := out.Catalog[saved.GiftID]; !ok {
			if gift, found, err := r.deps.Gifts.GiftByID(ctx, saved.GiftID); err == nil && found {
				out.Catalog[saved.GiftID] = gift
			}
		}
		if id := saved.FromUserID; id > 0 && !seenUsers[id] && r.deps.Users != nil {
			seenUsers[id] = true
			if u, found, err := r.deps.Users.ByID(ctx, botID, id); err == nil && found {
				out.Users = append(out.Users, u)
			}
		}
	}
	return out, nil
}

// businessOwnedGift resolves an owned_gift_id of the business account.
func (r *Router) businessOwnedGift(ctx context.Context, owner int64, ownedGiftID string) (domain.SavedStarGift, error) {
	msgID, err := strconv.Atoi(strings.TrimSpace(ownedGiftID))
	if err != nil || msgID <= 0 || r.deps.Gifts == nil {
		return domain.SavedStarGift{}, starGiftInvalidErr()
	}
	saved, found, err := r.deps.Gifts.GetSaved(ctx, domain.SavedStarGiftRef{Owner: domain.Peer{Type: domain.PeerTypeUser, ID: owner}, MsgID: msgID})
	if err != nil {
		return domain.SavedStarGift{}, internalErr()
	}
	if !found || !saved.LifecycleStatus.Live() {
		return domain.SavedStarGift{}, starGiftInvalidErr()
	}
	return saved, nil
}

// BotAPIConvertBusinessGift is convertGiftToStars
// (can_convert_gifts_to_stars): the regular gift becomes Stars on the
// business account's balance, as payments.convertStarGift does.
func (r *Router) BotAPIConvertBusinessGift(ctx context.Context, botID int64, connectionID, ownedGiftID string) (bool, error) {
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.SellGifts })
	if err != nil {
		return false, err
	}
	saved, err := r.businessOwnedGift(ctx, conn.OwnerUserID, ownedGiftID)
	if err != nil {
		return false, err
	}
	if _, err := r.onPaymentsConvertStarGift(botAPIAdminContext(ctx, conn.OwnerUserID), &tg.InputSavedStarGiftUser{MsgID: saved.MsgID}); err != nil {
		return false, err
	}
	r.businessPushOwnerBalance(ctx, conn.OwnerUserID)
	return true, nil
}

// businessPushOwnerBalance tells the business account's sessions its new
// Stars balance after a bot moved Stars for it.
func (r *Router) businessPushOwnerBalance(ctx context.Context, owner int64) {
	if r.deps.Stars == nil {
		return
	}
	balance, err := r.deps.Stars.GetBalance(ctx, owner)
	if err != nil {
		return
	}
	r.pushUserUpdates(ctx, owner, &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateStarsBalance{Balance: &tg.StarsAmount{Amount: balance.Balance}}},
		Date:    int(r.clock.Now().Unix()),
	})
}

// businessPushOwnerUpdates sends the updates an owner-side gift call
// returned to the business account's sessions.
func (r *Router) businessPushOwnerUpdates(ctx context.Context, owner int64, updates tg.UpdatesClass) {
	if u, ok := updates.(*tg.Updates); ok && u != nil {
		r.pushUserUpdates(ctx, owner, u)
	}
}

// BotAPIUpgradeBusinessGift is upgradeGift (can_transfer_and_upgrade_gifts).
// A prepaid or free upgrade needs star_count 0; a paid one needs
// can_transfer_stars and star_count equal to the upgrade price, paid from the
// business account's balance.
func (r *Router) BotAPIUpgradeBusinessGift(ctx context.Context, botID int64, connectionID, ownedGiftID string, keepOriginalDetails bool, starCount int64) (bool, error) {
	if starCount < 0 {
		return false, errors.New("STAR_COUNT_INVALID")
	}
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.TransferAndUpgradeGifts })
	if err != nil {
		return false, err
	}
	owner := conn.OwnerUserID
	saved, err := r.businessOwnedGift(ctx, owner, ownedGiftID)
	if err != nil {
		return false, err
	}
	preview, err := r.starGiftUpgradePreviewForSaved(ctx, saved)
	if err != nil {
		return false, err
	}
	ownerCtx := botAPIAdminContext(ctx, owner)
	input := &tg.InputSavedStarGiftUser{MsgID: saved.MsgID}
	if saved.PrepaidUpgradeStars > 0 || preview.UpgradeStars == 0 {
		if starCount != 0 {
			return false, starsFormAmountMismatchErr()
		}
		updates, err := r.onPaymentsUpgradeStarGift(ownerCtx, &tg.PaymentsUpgradeStarGiftRequest{Stargift: input, KeepOriginalDetails: keepOriginalDetails})
		if err != nil {
			return false, err
		}
		r.businessPushOwnerUpdates(ctx, owner, updates)
		return true, nil
	}
	if err := businessRight(conn.Rights.TransferStars); err != nil {
		return false, err
	}
	if starCount != preview.UpgradeStars {
		return false, starsFormAmountMismatchErr()
	}
	// The form id binds the price; the upgrade command key derived from it
	// makes a repeated call replay the settled upgrade instead of paying twice.
	formID := starGiftUpgradeFormID(owner, saved.ID, preview.UpgradeStars, keepOriginalDetails)
	result, err := r.sendStarGiftUpgradeForm(ownerCtx, owner, formID, &tg.InputInvoiceStarGiftUpgrade{Stargift: input, KeepOriginalDetails: keepOriginalDetails})
	if err != nil {
		return false, err
	}
	if paid, ok := result.(*tg.PaymentsPaymentResult); ok {
		r.businessPushOwnerUpdates(ctx, owner, paid.Updates)
	}
	return true, nil
}

// BotAPITransferBusinessGift is transferGift (can_transfer_and_upgrade_gifts):
// a unique gift goes to a user the business account talked to in the last
// 24 hours. A paid transfer needs can_transfer_stars and star_count equal to
// the transfer price, paid from the business account's balance.
func (r *Router) BotAPITransferBusinessGift(ctx context.Context, botID int64, connectionID, ownedGiftID string, newOwnerChatID, starCount int64) (bool, error) {
	if starCount < 0 {
		return false, errors.New("STAR_COUNT_INVALID")
	}
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.TransferAndUpgradeGifts })
	if err != nil {
		return false, err
	}
	owner := conn.OwnerUserID
	if newOwnerChatID <= 0 || newOwnerChatID == owner {
		return false, errors.New(businessErrPeerInvalid)
	}
	saved, err := r.businessOwnedGift(ctx, owner, ownedGiftID)
	if err != nil {
		return false, err
	}
	if saved.UniqueGiftID == 0 {
		return false, starGiftInvalidErr()
	}
	to := domain.Peer{Type: domain.PeerTypeUser, ID: newOwnerChatID}
	if r.giftRecipientDeleted(ctx, owner, to) {
		return false, userIDInvalidErr()
	}
	if !r.businessPeerRecentlyActive(ctx, owner, newOwnerChatID) {
		return false, errors.New(businessErrPeerUsageMissing)
	}
	recipientUnsaved, err := r.starGiftRecipientUnsaved(ctx, owner, to)
	if err != nil {
		return false, err
	}
	now := int(r.clock.Now().Unix())
	ref := domain.SavedStarGiftRef{Owner: saved.Owner, MsgID: saved.MsgID}
	req := domain.StarGiftTransferRequest{ActorUserID: owner, Ref: ref, To: to, Date: now, RecipientUnsaved: recipientUnsaved}
	if saved.TransferStars > 0 {
		if err := businessRight(conn.Rights.TransferStars); err != nil {
			return false, err
		}
		if starCount != saved.TransferStars {
			return false, starsFormAmountMismatchErr()
		}
		formID := starGiftLifecycleFormID("transfer", owner, saved.ID, saved.Owner.Type, saved.Owner.ID, to.Type, to.ID, saved.TransferStars, saved.CanTransferAt)
		req.ChargeStars, req.FormID = saved.TransferStars, formID
		req.CommandKey = fmt.Sprintf("paid-transfer:%d:%d", saved.ID, formID)
	} else {
		if starCount != 0 {
			return false, starsFormAmountMismatchErr()
		}
		req.CommandKey = fmt.Sprintf("free:%s:%d:%s:%s:%d", ref.Owner.Type, ref.Owner.ID, starGiftRefValue(ref), to.Type, to.ID)
	}
	result, err := r.deps.Gifts.Transfer(ctx, req)
	if err != nil {
		return false, starGiftLifecycleErr(err)
	}
	r.invalidateStarGiftOwner(saved.Owner)
	r.invalidateStarGiftOwner(to)
	r.pushUserUpdates(ctx, owner, r.starGiftTransferUpdates(ctx, owner, result, false))
	return true, nil
}

// --- stories ---

// BotAPIPostBusinessStory is postStory (can_manage_stories): a story posted
// as the business account, visible to everyone.
func (r *Router) BotAPIPostBusinessStory(ctx context.Context, botID int64, connectionID string, in domain.BotAPIBusinessStoryInput) (domain.BotAPIBusinessStoryView, error) {
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.ManageStories })
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	media, err := r.businessStoryMedia(ctx, botID, in)
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	return r.businessCreateStory(ctx, conn, in, media, in.Caption, in.Entities, nil)
}

// BotAPIRepostBusinessStory is repostStory (can_manage_stories): a story the
// bot posted on another business account it manages is reposted here.
func (r *Router) BotAPIRepostBusinessStory(ctx context.Context, botID int64, connectionID string, fromChatID int64, fromStoryID int, in domain.BotAPIBusinessStoryInput) (domain.BotAPIBusinessStoryView, error) {
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.ManageStories })
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	svc, ok := r.businessConnections()
	if !ok || r.deps.Stories == nil || fromChatID <= 0 || fromStoryID <= 0 {
		return domain.BotAPIBusinessStoryView{}, storyIDInvalidErr()
	}
	// The source must be a story this bot posted on a business account it
	// still manages through an enabled connection.
	source, found, err := svc.GetBusinessBotStory(ctx, fromChatID, fromStoryID)
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, internalErr()
	}
	if !found || source.BotUserID != botID {
		return domain.BotAPIBusinessStoryView{}, storyIDInvalidErr()
	}
	if sourceConn, ok, _ := r.businessConnectionEnabledFor(ctx, fromChatID, botID); !ok || sourceConn.ID == "" {
		return domain.BotAPIBusinessStoryView{}, storyIDInvalidErr()
	}
	sourcePeer := domain.Peer{Type: domain.PeerTypeUser, ID: fromChatID}
	now := int(r.clock.Now().Unix())
	list, err := r.deps.Stories.GetStoriesByID(ctx, fromChatID, sourcePeer, []int{fromStoryID}, now)
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, storyErr(err)
	}
	if len(list.Stories) != 1 || list.Stories[0].ID != fromStoryID || list.Stories[0].Owner != sourcePeer || list.Stories[0].Media == nil {
		return domain.BotAPIBusinessStoryView{}, storyIDInvalidErr()
	}
	story := list.Stories[0]
	if story.NoForwards {
		return domain.BotAPIBusinessStoryView{}, chatForwardsRestrictedErr()
	}
	forward := &domain.StoryForward{Source: sourcePeer, From: sourcePeer, StoryID: story.ID}
	r.applyStoryForwardAuthorPrivacy(ctx, conn.OwnerUserID, forward)
	return r.businessCreateStory(ctx, conn, in, story.Media, story.Caption, story.Entities, forward)
}

// businessConnectionEnabledFor is the enabled connection of bot on owner.
func (r *Router) businessConnectionEnabledFor(ctx context.Context, owner, botID int64) (domain.BusinessBotConnection, bool, error) {
	conn, bot, ok := r.businessOwnerConnection(ctx, owner)
	if !ok || bot.BotUserID != botID {
		return domain.BusinessBotConnection{}, false, nil
	}
	return conn, true, nil
}

func (r *Router) businessStoryMedia(ctx context.Context, botID int64, in domain.BotAPIBusinessStoryInput) (*domain.MessageMedia, error) {
	switch in.Kind {
	case "photo", "video":
	default:
		return nil, errors.New("BOTAPI_STORY_CONTENT_INVALID")
	}
	return r.botAPIFileMedia(ctx, botID, in.Kind, in.File, domain.BotAPIFileInput{})
}

func (r *Router) businessCreateStory(ctx context.Context, conn domain.BusinessBotConnection, in domain.BotAPIBusinessStoryInput, media *domain.MessageMedia, caption string, entities []domain.MessageEntity, forward *domain.StoryForward) (domain.BotAPIBusinessStoryView, error) {
	if r.deps.Stories == nil {
		return domain.BotAPIBusinessStoryView{}, errors.New("METHOD_NOT_FOUND")
	}
	owner := conn.OwnerUserID
	period := in.Period
	switch period {
	case 6 * 3600, 12 * 3600, domain.DefaultStoryPeriod, 2 * domain.DefaultStoryPeriod:
	default:
		return domain.BotAPIBusinessStoryView{}, storyPeriodInvalidErr()
	}
	premium, err := r.storyPosterPremium(ctx, owner)
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	if !premium && !domain.StoryPeriodFree(period) {
		return domain.BotAPIBusinessStoryView{}, premiumAccountRequiredErr()
	}
	if utf8.RuneCountInString(caption) > r.premiumGatingLimits().StoryCaption(premium) {
		return domain.BotAPIBusinessStoryView{}, mediaCaptionTooLongErr()
	}
	peer := domain.Peer{Type: domain.PeerTypeUser, ID: owner}
	if _, err := r.storyPostingRemaining(ctx, owner, peer, premium); err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	randomID, err := businessRandomID()
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	now := int(r.clock.Now().Unix())
	res, err := r.deps.Stories.CreateStory(ctx, owner, domain.StoryCreateRequest{
		Owner: peer, RandomID: randomID, Date: now, Period: period,
		Pinned: in.PostToChatPage, Public: true, NoForwards: in.ProtectContent,
		PrivacyRules: []domain.PrivacyRule{{Kind: domain.PrivacyRuleAllowAll}},
		Caption:      caption, Entities: entities, Media: media, Forward: forward,
	})
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, storyErr(err)
	}
	r.businessAfterStoryChange(ctx, owner, peer, res.Story, !res.Duplicate)
	if svc, ok := r.businessConnections(); ok {
		_ = svc.RecordBusinessBotStory(ctx, domain.BusinessBotStory{
			OwnerUserID: owner, StoryID: res.Story.ID, BotUserID: conn.BotUserID, ConnectionID: conn.ID, Date: now,
		})
	}
	return r.businessStoryView(ctx, conn, res.Story.ID), nil
}

func businessRandomID() (int64, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return 0, err
	}
	var v int64
	for _, b := range buf {
		v = v<<8 | int64(b)
	}
	if v < 0 {
		v = -v
	}
	if v == 0 {
		v = 1
	}
	return v, nil
}

func (r *Router) businessAfterStoryChange(ctx context.Context, owner int64, peer domain.Peer, story domain.Story, changed bool) {
	r.invalidateStoryProjectionCacheForPeer(peer)
	if !changed {
		return
	}
	_ = r.recordStoryChange(ctx, owner, story)
	_ = r.fanoutChannelStoryChange(ctx, owner, story)
}

func (r *Router) businessStoryView(ctx context.Context, conn domain.BusinessBotConnection, storyID int) domain.BotAPIBusinessStoryView {
	view := domain.BotAPIBusinessStoryView{StoryID: storyID, Owner: domain.User{ID: conn.OwnerUserID}}
	if r.deps.Users != nil {
		if u, found, err := r.deps.Users.ByID(ctx, conn.BotUserID, conn.OwnerUserID); err == nil && found {
			view.Owner = u
		}
	}
	return view
}

// businessOwnStory checks that storyID is a story this bot posted on the
// connection's business account.
func (r *Router) businessOwnStory(ctx context.Context, conn domain.BusinessBotConnection, storyID int) error {
	svc, ok := r.businessConnections()
	if !ok || storyID <= 0 {
		return storyIDInvalidErr()
	}
	story, found, err := svc.GetBusinessBotStory(ctx, conn.OwnerUserID, storyID)
	if err != nil {
		return internalErr()
	}
	if !found || story.BotUserID != conn.BotUserID {
		return storyIDInvalidErr()
	}
	return nil
}

// BotAPIEditBusinessStory is editStory (can_manage_stories) for a story the
// bot posted: the content and caption are replaced.
func (r *Router) BotAPIEditBusinessStory(ctx context.Context, botID int64, connectionID string, storyID int, in domain.BotAPIBusinessStoryInput) (domain.BotAPIBusinessStoryView, error) {
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.ManageStories })
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	if err := r.businessOwnStory(ctx, conn, storyID); err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	owner := conn.OwnerUserID
	premium, err := r.storyPosterPremium(ctx, owner)
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	if utf8.RuneCountInString(in.Caption) > r.premiumGatingLimits().StoryCaption(premium) {
		return domain.BotAPIBusinessStoryView{}, mediaCaptionTooLongErr()
	}
	media, err := r.businessStoryMedia(ctx, botID, in)
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	peer := domain.Peer{Type: domain.PeerTypeUser, ID: owner}
	res, err := r.deps.Stories.EditStory(ctx, owner, domain.StoryEditRequest{
		Owner: peer, ID: storyID, Media: media, UpdateMedia: true,
		Caption: in.Caption, Entities: in.Entities, UpdateCaption: true,
	})
	if err != nil {
		return domain.BotAPIBusinessStoryView{}, storyErr(err)
	}
	r.businessAfterStoryChange(ctx, owner, peer, res.Story, true)
	return r.businessStoryView(ctx, conn, storyID), nil
}

// BotAPIDeleteBusinessStory is deleteStory (can_manage_stories) for a story
// the bot posted.
func (r *Router) BotAPIDeleteBusinessStory(ctx context.Context, botID int64, connectionID string, storyID int) (bool, error) {
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.ManageStories })
	if err != nil {
		return false, err
	}
	if err := r.businessOwnStory(ctx, conn, storyID); err != nil {
		return false, err
	}
	if _, err := r.onStoriesDeleteStories(botAPIAdminContext(ctx, conn.OwnerUserID), &tg.StoriesDeleteStoriesRequest{
		Peer: &tg.InputPeerSelf{}, ID: []int{storyID},
	}); err != nil {
		return false, err
	}
	if svc, ok := r.businessConnections(); ok {
		_ = svc.DeleteBusinessBotStory(ctx, conn.OwnerUserID, storyID)
	}
	return true, nil
}
