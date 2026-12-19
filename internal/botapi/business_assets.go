package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// wave4-business: the business account's Stars, gifts and stories.

// BusinessAssetsGatewayService is the gateway surface of these methods.
type BusinessAssetsGatewayService interface {
	BotAPIBusinessStarBalance(ctx context.Context, botID int64, connectionID string) (int64, error)
	BotAPITransferBusinessStars(ctx context.Context, botID int64, connectionID string, amount int64) (bool, error)
	BotAPIBusinessAccountGifts(ctx context.Context, botID int64, connectionID string, filter domain.BotAPIOwnedGiftsFilter) (domain.BotAPIBusinessOwnedGifts, error)
	BotAPIConvertBusinessGift(ctx context.Context, botID int64, connectionID, ownedGiftID string) (bool, error)
	BotAPIUpgradeBusinessGift(ctx context.Context, botID int64, connectionID, ownedGiftID string, keepOriginalDetails bool, starCount int64) (bool, error)
	BotAPITransferBusinessGift(ctx context.Context, botID int64, connectionID, ownedGiftID string, newOwnerChatID, starCount int64) (bool, error)
	BotAPIPostBusinessStory(ctx context.Context, botID int64, connectionID string, in domain.BotAPIBusinessStoryInput) (domain.BotAPIBusinessStoryView, error)
	BotAPIRepostBusinessStory(ctx context.Context, botID int64, connectionID string, fromChatID int64, fromStoryID int, in domain.BotAPIBusinessStoryInput) (domain.BotAPIBusinessStoryView, error)
	BotAPIEditBusinessStory(ctx context.Context, botID int64, connectionID string, storyID int, in domain.BotAPIBusinessStoryInput) (domain.BotAPIBusinessStoryView, error)
	BotAPIDeleteBusinessStory(ctx context.Context, botID int64, connectionID string, storyID int) (bool, error)
}

var businessAssetMethods = map[string]bool{
	"getbusinessaccountstarbalance": true, "transferbusinessaccountstars": true,
	"getbusinessaccountgifts": true, "convertgifttostars": true, "upgradegift": true,
	"transfergift": true, "poststory": true, "repoststory": true, "editstory": true,
	"deletestory": true,
}

func (h *handler) dispatchBusinessAssets(w http.ResponseWriter, r *http.Request, botID int64, method string) bool {
	if !businessAssetMethods[method] {
		return false
	}
	gateway, ok := h.gateway.(BusinessAssetsGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return true
	}
	values, files, err := requestValuesWithFiles(r)
	if err != nil {
		writeGatewayError(w, err)
		return true
	}
	id, ok := businessConnectionIDParam(w, values)
	if !ok {
		return true
	}
	ctx := r.Context()
	var result any
	switch method {
	case "getbusinessaccountstarbalance":
		var amount int64
		amount, err = gateway.BotAPIBusinessStarBalance(ctx, botID, id)
		result = map[string]any{"amount": amount}
	case "transferbusinessaccountstars":
		count, perr := strconv.ParseInt(strings.TrimSpace(values["star_count"]), 10, 64)
		if perr != nil || count < 1 || count > domain.MaxBusinessStarTransfer {
			writeAPIError(w, http.StatusBadRequest, "STAR_COUNT_INVALID")
			return true
		}
		result, err = gateway.BotAPITransferBusinessStars(ctx, botID, id, count)
	case "getbusinessaccountgifts":
		limit := apiInt(values["limit"], 100)
		if limit < 1 || limit > 100 {
			writeAPIError(w, http.StatusBadRequest, "LIMIT_INVALID")
			return true
		}
		excludeLimited := apiBool(values["exclude_limited"])
		var page domain.BotAPIBusinessOwnedGifts
		page, err = gateway.BotAPIBusinessAccountGifts(ctx, botID, id, domain.BotAPIOwnedGiftsFilter{
			ExcludeUnsaved: apiBool(values["exclude_unsaved"]), ExcludeSaved: apiBool(values["exclude_saved"]),
			ExcludeUnlimited:            apiBool(values["exclude_unlimited"]),
			ExcludeLimitedUpgradable:    excludeLimited || apiBool(values["exclude_limited_upgradable"]),
			ExcludeLimitedNonUpgradable: excludeLimited || apiBool(values["exclude_limited_non_upgradable"]),
			ExcludeUnique:               apiBool(values["exclude_unique"]),
			Offset:                      values["offset"], Limit: limit,
		})
		result = apiBusinessOwnedGifts(page)
	case "convertgifttostars":
		result, err = gateway.BotAPIConvertBusinessGift(ctx, botID, id, values["owned_gift_id"])
	case "upgradegift":
		result, err = gateway.BotAPIUpgradeBusinessGift(ctx, botID, id, values["owned_gift_id"],
			apiBool(values["keep_original_details"]), int64(apiInt(values["star_count"], 0)))
	case "transfergift":
		chatID, ok := parsePositiveOrNegativeID(values["new_owner_chat_id"])
		if !ok {
			writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
			return true
		}
		result, err = gateway.BotAPITransferBusinessGift(ctx, botID, id, values["owned_gift_id"], chatID, int64(apiInt(values["star_count"], 0)))
	case "poststory", "editstory":
		in, perr := businessStoryInputFromAPI(values, files, method == "poststory")
		if perr != nil {
			writeAPIError(w, http.StatusBadRequest, perr.Error())
			return true
		}
		var view domain.BotAPIBusinessStoryView
		if method == "poststory" {
			view, err = gateway.BotAPIPostBusinessStory(ctx, botID, id, in)
		} else {
			view, err = gateway.BotAPIEditBusinessStory(ctx, botID, id, apiInt(values["story_id"], 0), in)
		}
		result = apiBusinessStory(view)
	case "repoststory":
		fromChat, ok := parsePositiveOrNegativeID(values["from_chat_id"])
		if !ok {
			writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
			return true
		}
		in := domain.BotAPIBusinessStoryInput{
			Period:         apiInt(values["active_period"], 0),
			PostToChatPage: apiBool(values["post_to_chat_page"]), ProtectContent: apiBool(values["protect_content"]),
		}
		var view domain.BotAPIBusinessStoryView
		view, err = gateway.BotAPIRepostBusinessStory(ctx, botID, id, fromChat, apiInt(values["from_story_id"], 0), in)
		result = apiBusinessStory(view)
	case "deletestory":
		result, err = gateway.BotAPIDeleteBusinessStory(ctx, botID, id, apiInt(values["story_id"], 0))
	}
	if err != nil {
		writeGatewayError(w, err)
		return true
	}
	writeAPIOK(w, result)
	return true
}

func apiBusinessStory(view domain.BotAPIBusinessStoryView) map[string]any {
	owner := view.Owner
	return map[string]any{
		"chat": apiChat(domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}, map[int64]domain.User{owner.ID: owner}),
		"id":   view.StoryID,
	}
}

// businessStoryInputFromAPI parses InputStoryContent and the caption of
// postStory / editStory. Story areas are not supported.
func businessStoryInputFromAPI(values map[string]string, files map[string]uploadedFile, post bool) (domain.BotAPIBusinessStoryInput, error) {
	var in domain.BotAPIBusinessStoryInput
	obj, ok := markupObjectFrom([]byte(strings.TrimSpace(values["content"])))
	if !ok {
		return in, errors.New("BOTAPI_STORY_CONTENT_INVALID")
	}
	kind, _ := obj.optString("type")
	if kind != "photo" && kind != "video" {
		return in, errors.New("BOTAPI_STORY_CONTENT_INVALID")
	}
	ref, _ := obj.optString(kind)
	ref = strings.TrimSpace(ref)
	if !strings.HasPrefix(ref, "attach://") {
		// A story's media must be a new upload, as in Telegram.
		return in, errors.New("BOTAPI_STORY_CONTENT_INVALID")
	}
	_, _, fileName, mimeType, data, found := mediaInput(ref, files, kind)
	if !found {
		return in, errors.New("BOTAPI_STORY_CONTENT_INVALID")
	}
	in.Kind = kind
	in.File = domain.BotAPIFileInput{FileName: fileName, MimeType: mimeType, Bytes: data}
	if kind == "video" {
		if raw, ok := obj["duration"]; ok {
			var duration float64
			if json.Unmarshal(raw, &duration) == nil && duration > 0 {
				in.File.Duration = int(duration + 0.5)
			}
		}
	}
	if areas := strings.TrimSpace(values["areas"]); areas != "" && areas != "[]" {
		return in, errors.New("BOTAPI_STORY_AREAS_UNSUPPORTED")
	}
	caption, entities, err := botAPIFormattedTextRaw(values["caption"], values["parse_mode"], values["caption_entities"], 2048, false)
	if err != nil {
		return in, err
	}
	in.Caption, in.Entities = caption, entities
	if post {
		in.Period = apiInt(values["active_period"], 0)
		in.PostToChatPage = apiBool(values["post_to_chat_page"])
		in.ProtectContent = apiBool(values["protect_content"])
	}
	return in, nil
}

// apiBusinessOwnedGifts is the Bot API OwnedGifts.
func apiBusinessOwnedGifts(page domain.BotAPIBusinessOwnedGifts) map[string]any {
	users := make(map[int64]domain.User, len(page.Users))
	for _, u := range page.Users {
		users[u.ID] = u
	}
	gifts := make([]map[string]any, 0, len(page.Gifts))
	for _, saved := range page.Gifts {
		if item := apiOwnedGift(saved, page.Catalog[saved.GiftID], users, page.Now); item != nil {
			gifts = append(gifts, item)
		}
	}
	out := map[string]any{"total_count": page.Total, "gifts": gifts}
	if page.NextOffset != "" {
		out["next_offset"] = page.NextOffset
	}
	return out
}

func apiOwnedGift(saved domain.SavedStarGift, gift domain.StarGift, users map[int64]domain.User, now int) map[string]any {
	item := map[string]any{
		"owned_gift_id": strconv.Itoa(saved.MsgID),
		"send_date":     saved.Date,
	}
	if saved.FromUserID > 0 {
		if u, ok := users[saved.FromUserID]; ok {
			item["sender_user"] = apiUser(u)
		}
	}
	if !saved.Unsaved {
		item["is_saved"] = true
	}
	if saved.UniqueGiftID != 0 && saved.Unique != nil {
		item["type"] = "unique"
		item["gift"] = apiBusinessUniqueGift(*saved.Unique, gift)
		if saved.CanTransferAt <= now {
			item["can_be_transferred"] = true
		}
		if saved.TransferStars > 0 {
			item["transfer_star_count"] = saved.TransferStars
		}
		if saved.CanTransferAt > now {
			item["next_transfer_date"] = saved.CanTransferAt
		}
		return item
	}
	if gift.ID == 0 {
		return nil
	}
	item["type"] = "regular"
	item["gift"] = apiStarGift(gift)
	if saved.Message != "" {
		item["text"] = saved.Message
		if len(saved.MessageEntities) > 0 {
			item["entities"] = apiMessageEntities(saved.MessageEntities, users)
		}
	}
	if saved.NameHidden {
		item["is_private"] = true
	}
	if gift.UpgradeStars >= 0 && gift.UpgradeIssued < gift.UpgradeTotal {
		item["can_be_upgraded"] = true
	}
	if saved.ConvertStars > 0 {
		item["convert_star_count"] = saved.ConvertStars
	}
	if saved.PrepaidUpgradeStars > 0 {
		item["prepaid_upgrade_star_count"] = saved.PrepaidUpgradeStars
	}
	if saved.GiftNum > 0 {
		item["unique_gift_number"] = saved.GiftNum
	}
	return item
}

// apiBusinessUniqueGift is the Bot API UniqueGift.
func apiBusinessUniqueGift(unique domain.UniqueStarGift, base domain.StarGift) map[string]any {
	baseName := unique.Title
	if base.Title != "" {
		baseName = base.Title
	}
	out := map[string]any{
		"gift_id":   strconv.FormatInt(unique.GiftID, 10),
		"base_name": baseName,
		"name":      unique.Slug,
		"number":    unique.Num,
		"model":     apiBusinessUniqueGiftAttribute(unique.Model, true),
		"symbol":    apiBusinessUniqueGiftAttribute(unique.Pattern, true),
		"backdrop":  apiUniqueGiftBackdrop(unique.Backdrop),
	}
	if unique.RequirePremium {
		out["is_premium"] = true
	}
	if unique.Burned {
		out["is_burned"] = true
	}
	if unique.GiftAddress != "" {
		out["is_from_blockchain"] = true
	}
	return out
}

func apiBusinessUniqueGiftAttribute(attr domain.StarGiftCollectibleAttribute, withSticker bool) map[string]any {
	out := map[string]any{"name": attr.Name, "rarity_per_mille": attr.RarityPermille}
	if withSticker && attr.Document != nil && attr.Document.ID > 0 {
		out["sticker"] = apiSticker(*attr.Document)
	}
	return out
}

func apiUniqueGiftBackdrop(attr domain.StarGiftCollectibleAttribute) map[string]any {
	return map[string]any{
		"name":             attr.Name,
		"rarity_per_mille": attr.RarityPermille,
		"colors": map[string]any{
			"center_color": attr.CenterColor, "edge_color": attr.EdgeColor,
			"symbol_color": attr.PatternColor, "text_color": attr.TextColor,
		},
	}
}
