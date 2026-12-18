package rpc

import (
	"context"
	"errors"
	"strings"

	"telesrv/internal/domain"
)

// Bot API wave 2 "profile": read-only sticker methods (getStickerSet,
// getCustomEmojiStickers, getForumTopicIconStickers). Sticker set creation
// and editing are not served to bots.

// botAPIMaxCustomEmojiIDs is Telegram's getCustomEmojiStickers limit.
const botAPIMaxCustomEmojiIDs = 200

// BotAPIGetStickerSet resolves a sticker set by its short name.
func (r *Router) BotAPIGetStickerSet(ctx context.Context, botID int64, name string) (domain.StickerSet, []domain.Document, error) {
	name = strings.TrimSpace(name)
	if botID <= 0 || name == "" || r.deps.Files == nil {
		return domain.StickerSet{}, nil, errors.New("STICKERSET_INVALID")
	}
	set, docs, found, err := r.deps.Files.ResolveStickerSet(ctx, domain.StickerSetRef{Kind: domain.StickerSetRefByShortName, ShortName: name})
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	if !found || set.Deleted {
		return domain.StickerSet{}, nil, errors.New("STICKERSET_INVALID")
	}
	return set, docs, nil
}

// BotAPIGetCustomEmojiStickers returns the custom emoji documents among ids,
// in request order. Ids that are not custom emoji are skipped, so the method
// cannot be used to read arbitrary documents by id.
func (r *Router) BotAPIGetCustomEmojiStickers(ctx context.Context, botID int64, ids []int64) ([]domain.Document, error) {
	if botID <= 0 {
		return nil, errors.New("BOT_INVALID")
	}
	if len(ids) > botAPIMaxCustomEmojiIDs {
		return nil, botAPITextError("Too many custom emoji identifiers specified")
	}
	if len(ids) == 0 || r.deps.Files == nil {
		return []domain.Document{}, nil
	}
	docs, err := r.deps.Files.GetDocuments(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := documentsByID(docs)
	out := make([]domain.Document, 0, len(ids))
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		doc, ok := byID[id]
		if !ok || !botAPIIsCustomEmoji(doc) {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, doc)
	}
	return out, nil
}

// BotAPIGetForumTopicIconStickers returns the custom emoji a forum topic icon
// may use (the default topic icons set); empty when the set is not seeded.
func (r *Router) BotAPIGetForumTopicIconStickers(ctx context.Context, botID int64) ([]domain.Document, error) {
	if botID <= 0 {
		return nil, errors.New("BOT_INVALID")
	}
	if r.deps.Files == nil {
		return []domain.Document{}, nil
	}
	_, docs, found, err := r.deps.Files.ResolveStickerSet(ctx, domain.StickerSetRef{
		Kind: domain.StickerSetRefBySystem, SystemKey: domain.StickerSetSystemKeyEmojiDefaultTopicIcons,
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return []domain.Document{}, nil
	}
	return docs, nil
}

func botAPIIsCustomEmoji(doc domain.Document) bool {
	for _, attr := range doc.Attributes {
		if attr.Kind == domain.DocAttrCustomEmoji {
			return true
		}
	}
	return false
}
