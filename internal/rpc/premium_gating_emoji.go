package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// Custom emoji (messageEntityCustomEmoji) are a Premium feature. Telegram does
// not reject a message that carries custom emoji its sender may not use: the
// entities are dropped and the fallback emoji under them stays as ordinary
// text (TDLib's remove_premium_custom_emoji_entities does the same on the
// client side). Allowed without Premium:
//   - Saved Messages (TDesktop AllowEmojiWithoutPremium: peer->isSelf());
//   - emoji whose document is marked free (documentAttributeCustomEmoji.free);
//   - emoji from the destination supergroup's emoji pack
//     (channels.setEmojiStickers; that RPC only accepts the empty set today, so
//     no chat has a pack yet and the exception is inert until it does).
//
// Bots are never Premium (domain.User.PremiumActiveAt) and Telegram lets a bot
// send custom emoji only after buying a Fragment username, which this server
// has no equivalent of, so bots are limited like everyone else. The built-in
// system accounts (BotFather, @stickers, the service user, ...) are exempt.
//
// The check runs on new content only: send, send media/album captions,
// scheduled messages (checked when scheduled), edits, quick reply templates
// and their sending, and the Bot API send/edit paths. Messages already stored
// keep their entities when Premium lapses, and forwarding keeps the original
// author's entities, as on Telegram.

// premiumGatingLimits returns the configured free/premium limits, or
// Telegram's values for an unconfigured router.
func (r *Router) premiumGatingLimits() domain.PremiumGatingLimits {
	return r.cfg.PremiumGating.OrDefault()
}

// senderPremium reports whether userID currently has Premium. Unlike
// userIsPremium it surfaces lookup errors, so a storage hiccup cannot silently
// strip a premium sender's content.
func (r *Router) senderPremium(ctx context.Context, userID int64) (bool, error) {
	if r.deps.Users == nil || userID == 0 {
		return false, nil
	}
	u, err := r.deps.Users.Self(ctx, userID)
	if err != nil {
		return false, internalErr()
	}
	return u.PremiumActiveAt(r.clock.Now().Unix()), nil
}

// customEmojiSendPolicy decides which custom emoji senderID may put into a
// message for peer. documentIDs are the custom emoji in the message.
func (r *Router) customEmojiSendPolicy(ctx context.Context, senderID int64, peer domain.Peer, documentIDs []int64) (domain.CustomEmojiSendPolicy, error) {
	unrestricted := domain.CustomEmojiSendPolicy{Unrestricted: true}
	if peer.Type == domain.PeerTypeUser && peer.ID == senderID && senderID != 0 {
		return unrestricted, nil
	}
	if domain.IsSystemUserID(senderID) {
		return unrestricted, nil
	}
	premium, err := r.senderPremium(ctx, senderID)
	if err != nil {
		return domain.CustomEmojiSendPolicy{}, err
	}
	if premium {
		return unrestricted, nil
	}
	policy := domain.CustomEmojiSendPolicy{
		FreeDocumentIDs: map[int64]bool{},
		DocumentSetIDs:  map[int64]int64{},
		// ChatEmojiSetID stays 0: channels.setEmojiStickers only accepts
		// inputStickerSetEmpty on this server, so no supergroup has a pack.
	}
	if r.deps.Files == nil || len(documentIDs) == 0 {
		return policy, nil
	}
	docs, err := r.deps.Files.GetDocuments(ctx, documentIDs)
	if err != nil {
		return domain.CustomEmojiSendPolicy{}, internalErr()
	}
	for _, doc := range docs {
		for _, attr := range doc.Attributes {
			if attr.Kind != domain.DocAttrCustomEmoji {
				continue
			}
			if attr.Free {
				policy.FreeDocumentIDs[doc.ID] = true
			}
			if attr.StickerSetID != 0 {
				policy.DocumentSetIDs[doc.ID] = attr.StickerSetID
			}
		}
	}
	return policy, nil
}

// gateCustomEmojiEntities drops the custom emoji entities senderID may not
// send to peer from a client-supplied entity vector.
func (r *Router) gateCustomEmojiEntities(ctx context.Context, senderID int64, peer domain.Peer, entities []tg.MessageEntityClass) ([]tg.MessageEntityClass, error) {
	ids := make([]int64, 0)
	for _, entity := range entities {
		if e, ok := entity.(*tg.MessageEntityCustomEmoji); ok && e != nil {
			ids = append(ids, e.DocumentID)
		}
	}
	if len(ids) == 0 {
		return entities, nil
	}
	policy, err := r.customEmojiSendPolicy(ctx, senderID, peer, ids)
	if err != nil {
		return nil, err
	}
	if policy.Unrestricted {
		return entities, nil
	}
	out := make([]tg.MessageEntityClass, 0, len(entities))
	for _, entity := range entities {
		if e, ok := entity.(*tg.MessageEntityCustomEmoji); ok && e != nil && !policy.Allows(e.DocumentID) {
			continue
		}
		out = append(out, entity)
	}
	return out, nil
}

// gateCustomEmojiDomainEntities is gateCustomEmojiEntities for entity vectors
// already in domain form (Bot API, stored quick reply templates).
func (r *Router) gateCustomEmojiDomainEntities(ctx context.Context, senderID int64, peer domain.Peer, entities []domain.MessageEntity) ([]domain.MessageEntity, error) {
	if !domain.HasCustomEmojiEntity(entities) {
		return entities, nil
	}
	ids := make([]int64, 0)
	for _, e := range entities {
		if e.Type == domain.MessageEntityCustomEmoji {
			ids = append(ids, e.DocumentID)
		}
	}
	policy, err := r.customEmojiSendPolicy(ctx, senderID, peer, ids)
	if err != nil {
		return nil, err
	}
	return domain.StripDisallowedCustomEmoji(entities, policy), nil
}
