package botapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// wave4-misc: read-only profile methods (getUserProfileAudios,
// getChatShareThemeBackdrops, getUserPersonalChatMessages, getUserGifts,
// getChatGifts, getUniqueGift).

// MiscProfileGatewayService covers the read-only profile methods.
type MiscProfileGatewayService interface {
	BotAPIGetUserProfileAudios(ctx context.Context, botID, userID int64, offset, limit int) (domain.BotAPIUserProfileAudios, error)
	BotAPIGetChatShareThemeBackdrops(ctx context.Context, botID int64) ([]domain.BotAPIShareThemeBackdrop, error)
	BotAPIGetUserPersonalChatMessages(ctx context.Context, botID, userID int64, limit int) ([]domain.Message, error)
}

// OwnedGiftsGatewayService covers getUserGifts, getChatGifts and
// getUniqueGift.
type OwnedGiftsGatewayService interface {
	BotAPIGetUserGifts(ctx context.Context, botID, userID int64, filter domain.BotAPIGiftFilter) (domain.BotAPIOwnedGifts, error)
	BotAPIGetChatGifts(ctx context.Context, botID, chatID int64, filter domain.BotAPIGiftFilter) (domain.BotAPIOwnedGifts, error)
	BotAPIGetUniqueGift(ctx context.Context, botID int64, name string) (domain.UniqueStarGift, error)
}

func (h *handler) miscProfile(w http.ResponseWriter, r *http.Request, botID int64, method string) {
	gateway, ok := h.gateway.(MiscProfileGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	switch method {
	case "getchatsharethemebackdrops":
		backdrops, err := gateway.BotAPIGetChatShareThemeBackdrops(r.Context(), botID)
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		out := make([]map[string]any, 0, len(backdrops))
		for _, b := range backdrops {
			out = append(out, map[string]any{
				"id":   b.ID,
				"name": b.Name,
				"colors": map[string]any{
					"center_color": b.CenterColor,
					"edge_color":   b.EdgeColor,
					"symbol_color": b.PatternColor,
					"text_color":   b.TextColor,
				},
			})
		}
		writeAPIOK(w, map[string]any{"backdrops": out})
	case "getuserprofileaudios":
		userID, ok := miscUserID(w, values["user_id"])
		if !ok {
			return
		}
		limit := apiInt(values["limit"], 100)
		if limit < 1 || limit > 100 {
			// Client.cpp clamps the limit rather than refusing it.
			limit = 100
		}
		audios, err := gateway.BotAPIGetUserProfileAudios(r.Context(), botID, userID, apiInt(values["offset"], 0), limit)
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		list := make([]map[string]any, 0, len(audios.Audios))
		for _, doc := range audios.Audios {
			if media, ok := apiDocumentMedia(doc)["audio"]; ok {
				list = append(list, media.(map[string]any))
			}
		}
		writeAPIOK(w, map[string]any{"total_count": audios.TotalCount, "audios": list})
	case "getuserpersonalchatmessages":
		userID, ok := miscUserID(w, values["user_id"])
		if !ok {
			return
		}
		limit := apiInt(values["limit"], 0)
		if limit < 1 || limit > 20 {
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_PERSONAL_CHAT_LIMIT_INVALID")
			return
		}
		messages, err := gateway.BotAPIGetUserPersonalChatMessages(r.Context(), botID, userID, limit)
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		users := []domain.User(nil)
		if self, err := h.gateway.BotAPISelf(r.Context(), botID); err == nil && self.ID != 0 {
			users = append(users, self)
		}
		out := make([]map[string]any, 0, len(messages))
		for _, msg := range messages {
			out = append(out, h.apiResultMessage(r.Context(), botID, msg, users))
		}
		writeAPIOK(w, out)
	}
}

func (h *handler) ownedGifts(w http.ResponseWriter, r *http.Request, botID int64, method string) {
	gateway, ok := h.gateway.(OwnedGiftsGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	values, ok := h.miscValues(w, r)
	if !ok {
		return
	}
	if method == "getuniquegift" {
		name := strings.TrimSpace(values["name"])
		if name == "" {
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_GIFT_NAME_EMPTY")
			return
		}
		gift, err := gateway.BotAPIGetUniqueGift(r.Context(), botID, name)
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		writeAPIOK(w, apiUniqueGift(gift))
		return
	}
	filter := domain.BotAPIGiftFilter{
		ExcludeUnlimited:            apiBool(values["exclude_unlimited"]),
		ExcludeLimitedUpgradable:    apiBool(values["exclude_limited_upgradable"]),
		ExcludeLimitedNonUpgradable: apiBool(values["exclude_limited_non_upgradable"]),
		ExcludeFromBlockchain:       apiBool(values["exclude_from_blockchain"]),
		ExcludeUnique:               apiBool(values["exclude_unique"]),
		SortByPrice:                 apiBool(values["sort_by_price"]),
		Offset:                      values["offset"],
		Limit:                       apiInt(values["limit"], 100),
	}
	if filter.Limit < 1 || filter.Limit > 100 {
		filter.Limit = 100
	}
	var (
		gifts domain.BotAPIOwnedGifts
		err   error
	)
	if method == "getusergifts" {
		userID, ok := miscUserID(w, values["user_id"])
		if !ok {
			return
		}
		gifts, err = gateway.BotAPIGetUserGifts(r.Context(), botID, userID, filter)
	} else {
		chatID, ok := h.miscChatID(w, r, botID, values["chat_id"])
		if !ok {
			return
		}
		filter.ExcludeUnsaved = apiBool(values["exclude_unsaved"])
		filter.ExcludeSaved = apiBool(values["exclude_saved"])
		gifts, err = gateway.BotAPIGetChatGifts(r.Context(), botID, chatID, filter)
	}
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, apiOwnedGifts(gifts))
}

// apiOwnedGifts projects OwnedGifts. The business-only fields (owned_gift_id,
// is_saved, can_be_upgraded, convert_star_count, transfer details) are left
// out: these methods are not called on behalf of a business account.
func apiOwnedGifts(page domain.BotAPIOwnedGifts) map[string]any {
	users := make(map[int64]domain.User, len(page.Users))
	for _, u := range page.Users {
		users[u.ID] = u
	}
	list := make([]map[string]any, 0, len(page.Gifts))
	for _, saved := range page.Gifts {
		item := map[string]any{"send_date": saved.Date}
		if sender, ok := users[saved.FromUserID]; ok && saved.FromUserID != 0 {
			item["sender_user"] = apiUser(sender)
		}
		if saved.Unique != nil {
			item["type"] = "unique"
			item["gift"] = apiUniqueGift(*saved.Unique)
		} else {
			catalog, ok := page.Catalog[saved.RevisionID]
			if !ok {
				continue
			}
			item["type"] = "regular"
			item["gift"] = apiStarGift(catalog)
			if saved.Message != "" {
				item["text"] = saved.Message
				if entities := apiMessageEntities(saved.MessageEntities, users); len(entities) > 0 {
					item["entities"] = entities
				}
			}
			if saved.NameHidden {
				item["is_private"] = true
			}
			if saved.PrepaidUpgradeStars > 0 {
				item["prepaid_upgrade_star_count"] = saved.PrepaidUpgradeStars
			}
		}
		list = append(list, item)
	}
	out := map[string]any{"total_count": page.TotalCount, "gifts": list}
	if page.NextOffset != "" {
		out["next_offset"] = page.NextOffset
	}
	return out
}

// apiUniqueGift projects a collectible as the Bot API UniqueGift. This
// server never assigns gifts from the TON blockchain, so is_from_blockchain
// is never set.
func apiUniqueGift(gift domain.UniqueStarGift) map[string]any {
	out := map[string]any{
		"gift_id":   strconv.FormatInt(gift.GiftID, 10),
		"base_name": gift.Title,
		"name":      gift.Slug,
		"number":    gift.Num,
		"model":     apiUniqueGiftAttribute(gift.Model, true),
		"symbol":    apiUniqueGiftAttribute(gift.Pattern, false),
		"backdrop": map[string]any{
			"name": gift.Backdrop.Name,
			"colors": map[string]any{
				"center_color": gift.Backdrop.CenterColor,
				"edge_color":   gift.Backdrop.EdgeColor,
				"symbol_color": gift.Backdrop.PatternColor,
				"text_color":   gift.Backdrop.TextColor,
			},
			"rarity_per_mille": apiGiftRarityPerMille(gift.Backdrop),
		},
	}
	if gift.RequirePremium {
		out["is_premium"] = true
	}
	if gift.Burned {
		out["is_burned"] = true
	}
	return out
}

func apiUniqueGiftAttribute(attribute domain.StarGiftCollectibleAttribute, model bool) map[string]any {
	out := map[string]any{
		"name":             attribute.Name,
		"rarity_per_mille": apiGiftRarityPerMille(attribute),
	}
	if attribute.Document != nil {
		out["sticker"] = apiSticker(*attribute.Document)
	}
	if model && attribute.RarityKind != "" && attribute.RarityKind != domain.StarGiftRarityPermille {
		out["rarity"] = string(attribute.RarityKind)
	}
	return out
}

// apiGiftRarityPerMille is 0 for crafted attributes, like Telegram.
func apiGiftRarityPerMille(attribute domain.StarGiftCollectibleAttribute) int {
	if attribute.Crafted || attribute.RarityKind != domain.StarGiftRarityPermille && attribute.RarityKind != "" {
		return 0
	}
	return attribute.RarityPermille
}
