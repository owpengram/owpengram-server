package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// Bot API wave 2 "profile": read-only sticker methods. getStickerSet,
// getCustomEmojiStickers and getForumTopicIconStickers answer Sticker objects
// whose file_id sendSticker accepts. Sticker set creation and editing
// (createNewStickerSet, addStickerToSet, ...) live in stickers_write.go
// (wave3-stickers).

// StickerReadGatewayService carries the read-only sticker methods. Optional
// surface.
type StickerReadGatewayService interface {
	BotAPIGetStickerSet(ctx context.Context, botID int64, name string) (domain.StickerSet, []domain.Document, error)
	BotAPIGetCustomEmojiStickers(ctx context.Context, botID int64, ids []int64) ([]domain.Document, error)
	BotAPIGetForumTopicIconStickers(ctx context.Context, botID int64) ([]domain.Document, error)
}

const botAPIMaxCustomEmojiIDs = 200

func (h *handler) stickerReadGateway(w http.ResponseWriter) (StickerReadGatewayService, bool) {
	gateway, ok := h.gateway.(StickerReadGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
	}
	return gateway, ok
}

func (h *handler) getStickerSet(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.stickerReadGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	name := strings.TrimSpace(values["name"])
	if name == "" {
		writeAPIError(w, http.StatusBadRequest, "Parameter \"name\" is required")
		return
	}
	set, docs, err := gateway.BotAPIGetStickerSet(r.Context(), botID, name)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, apiStickerSet(set, docs))
}

func (h *handler) getCustomEmojiStickers(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.stickerReadGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	ids, errText := customEmojiIDsFromAPI(values["custom_emoji_ids"])
	if errText != "" {
		writeAPIError(w, http.StatusBadRequest, errText)
		return
	}
	docs, err := gateway.BotAPIGetCustomEmojiStickers(r.Context(), botID, ids)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, apiStickerList(docs, ""))
}

func (h *handler) getForumTopicIconStickers(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.stickerReadGateway(w)
	if !ok {
		return
	}
	docs, err := gateway.BotAPIGetForumTopicIconStickers(r.Context(), botID)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, apiStickerList(docs, ""))
}

// customEmojiIDsFromAPI parses custom_emoji_ids: a JSON array of identifiers
// (strings or numbers), at most 200.
func customEmojiIDsFromAPI(raw string) ([]int64, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "Parameter \"custom_emoji_ids\" is required"
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, "Can't parse custom emoji identifiers JSON object"
	}
	if len(items) > botAPIMaxCustomEmojiIDs {
		return nil, "Too many custom emoji identifiers specified"
	}
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		text := strings.Trim(strings.TrimSpace(string(item)), `"`)
		id, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil, "Invalid custom emoji identifier specified"
		}
		ids = append(ids, id)
	}
	return ids, ""
}

func apiStickerSet(set domain.StickerSet, docs []domain.Document) map[string]any {
	stickerType := "regular"
	switch {
	case set.Emojis || set.Kind == domain.StickerSetKindEmoji:
		stickerType = "custom_emoji"
	case set.Masks || set.Kind == domain.StickerSetKindMasks:
		stickerType = "mask"
	}
	out := map[string]any{
		"name":         set.ShortName,
		"title":        set.Title,
		"sticker_type": stickerType,
		"stickers":     apiStickerList(docs, set.ShortName),
	}
	if thumb, ok := apiStickerSetThumbnail(set); ok { // wave3-stickers
		out["thumbnail"] = thumb
	}
	return out
}

func apiStickerList(docs []domain.Document, setName string) []map[string]any {
	out := make([]map[string]any, 0, len(docs))
	for _, doc := range docs {
		out = append(out, apiFullSticker(doc, setName))
	}
	return out
}

// apiFullSticker projects a sticker or custom emoji document as a Bot API
// Sticker, with the fields getStickerSet and getCustomEmojiStickers carry
// (type, custom_emoji_id, set_name, needs_repainting). Width and height come
// from the sticker attribute or the image/video size, 512x512 otherwise.
func apiFullSticker(doc domain.Document, setName string) map[string]any {
	out := apiDocument(doc)
	delete(out, "file_name")
	delete(out, "mime_type")
	stickerType, width, height := "regular", 0, 0
	for _, attr := range doc.Attributes {
		switch attr.Kind {
		case domain.DocAttrSticker:
			if attr.Mask {
				stickerType = "mask"
				if mask, ok := apiMaskPosition(attr.MaskCoords); ok { // wave3-stickers
					out["mask_position"] = mask
				}
			}
			if attr.Alt != "" {
				out["emoji"] = attr.Alt
			}
			if attr.W > 0 && attr.H > 0 {
				width, height = attr.W, attr.H
			}
		case domain.DocAttrCustomEmoji:
			stickerType = "custom_emoji"
			out["custom_emoji_id"] = strconv.FormatInt(doc.ID, 10)
			if attr.Alt != "" {
				out["emoji"] = attr.Alt
			}
			if attr.TextColor {
				out["needs_repainting"] = true
			}
		case domain.DocAttrImageSize, domain.DocAttrVideo:
			if width == 0 && attr.W > 0 && attr.H > 0 {
				width, height = attr.W, attr.H
			}
		}
	}
	if width == 0 || height == 0 {
		width, height = 512, 512
	}
	out["type"], out["width"], out["height"] = stickerType, width, height
	out["is_animated"] = doc.MimeType == "application/x-tgsticker"
	out["is_video"] = doc.MimeType == "video/webm"
	if setName != "" {
		out["set_name"] = setName
	}
	return out
}
