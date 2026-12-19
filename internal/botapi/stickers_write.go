package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"telesrv/internal/domain"
)

// Bot API wave 3 "stickers": sticker sets made and edited by bots
// (uploadStickerFile, createNewStickerSet, addStickerToSet,
// setStickerPositionInSet, deleteStickerFromSet, replaceStickerInSet,
// setStickerEmojiList, setStickerKeywords, setStickerMaskPosition,
// setStickerSetTitle, setStickerSetThumbnail,
// setCustomEmojiStickerSetThumbnail, deleteStickerSet). Parameters and texts
// follow telegram-bot-api (Client.cpp get_input_sticker and friends); the
// rules (owner, name suffix, formats, limits) are checked by the gateway.

// StickerSetGatewayService carries the sticker set methods. Optional surface.
type StickerSetGatewayService interface {
	BotAPIUploadStickerFile(ctx context.Context, botID, userID int64, file domain.BotAPIFileInput, format string) (domain.Document, error)
	BotAPICreateNewStickerSet(ctx context.Context, botID int64, in domain.BotAPINewStickerSet) error
	BotAPIAddStickerToSet(ctx context.Context, botID, userID int64, name string, sticker domain.BotAPIInputSticker) error
	BotAPISetStickerPositionInSet(ctx context.Context, botID int64, stickerKey string, position int) error
	BotAPIDeleteStickerFromSet(ctx context.Context, botID int64, stickerKey string) error
	BotAPIReplaceStickerInSet(ctx context.Context, botID, userID int64, name, oldStickerKey string, sticker domain.BotAPIInputSticker) error
	BotAPIChangeSticker(ctx context.Context, botID int64, stickerKey string, change domain.StickerChange) error
	BotAPISetStickerSetTitle(ctx context.Context, botID int64, name, title string) error
	BotAPISetStickerSetThumbnail(ctx context.Context, botID, userID int64, name string, thumbnail *domain.BotAPIFileInput, format string) error
	BotAPISetCustomEmojiStickerSetThumbnail(ctx context.Context, botID int64, name string, customEmojiID int64) error
	BotAPIDeleteStickerSet(ctx context.Context, botID int64, name string) error
}

// dispatchStickers routes the sticker set methods; false when method is not
// one of them.
func (h *handler) dispatchStickers(w http.ResponseWriter, r *http.Request, botID int64, method string) bool {
	switch method {
	case "uploadstickerfile":
		h.uploadStickerFile(w, r, botID)
	case "createnewstickerset":
		h.createNewStickerSet(w, r, botID)
	case "addstickertoset":
		h.addStickerToSet(w, r, botID)
	case "setstickerpositioninset":
		h.setStickerPositionInSet(w, r, botID)
	case "deletestickerfromset":
		h.deleteStickerFromSet(w, r, botID)
	case "replacestickerinset":
		h.replaceStickerInSet(w, r, botID)
	case "setstickeremojilist":
		h.changeSticker(w, r, botID, "emoji_list")
	case "setstickerkeywords":
		h.changeSticker(w, r, botID, "keywords")
	case "setstickermaskposition":
		h.changeSticker(w, r, botID, "mask_position")
	case "setstickersettitle":
		h.setStickerSetTitle(w, r, botID)
	case "setstickersetthumbnail", "setstickersetthumb":
		h.setStickerSetThumbnail(w, r, botID)
	case "setcustomemojistickersetthumbnail":
		h.setCustomEmojiStickerSetThumbnail(w, r, botID)
	case "deletestickerset":
		h.deleteStickerSet(w, r, botID)
	default:
		return false
	}
	return true
}

func (h *handler) stickerSetGateway(w http.ResponseWriter) (StickerSetGatewayService, bool) {
	gateway, ok := h.gateway.(StickerSetGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
	}
	return gateway, ok
}

// stickerSetRequest reads the parameters (and uploaded files) of a sticker
// set method.
func (h *handler) stickerSetRequest(w http.ResponseWriter, r *http.Request) (StickerSetGatewayService, map[string]string, map[string]uploadedFile, bool) {
	gateway, ok := h.stickerSetGateway(w)
	if !ok {
		return nil, nil, nil, false
	}
	values, files, err := requestValuesWithFiles(r)
	if err != nil {
		writeGatewayError(w, err)
		return nil, nil, nil, false
	}
	return gateway, values, files, true
}

func stickerUserIDFromAPI(raw string) (int64, bool) {
	userID, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return userID, err == nil && userID > 0
}

// stickerFormatFromAPI is the sticker format parameter (static, animated or
// video).
func stickerFormatFromAPI(raw string) (string, bool) {
	switch strings.TrimSpace(raw) {
	case domain.StickerFormatStatic, domain.StickerFormatAnimated, domain.StickerFormatVideo:
		return strings.TrimSpace(raw), true
	default:
		return "", false
	}
}

// stickerTitleFromAPI trims the title and cuts it to 64 characters, as TDLib
// does (strip_empty_characters).
func stickerTitleFromAPI(raw string) string {
	title := strings.TrimSpace(raw)
	if utf8.RuneCountInString(title) > domain.MaxStickerSetTitleLen {
		title = string([]rune(title)[:domain.MaxStickerSetTitleLen])
		title = strings.TrimSpace(title)
	}
	return title
}

// stickerFileKeyFromAPI decodes the file_id of a sticker in a set.
func stickerFileKeyFromAPI(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "Sticker is not specified"
	}
	key, ok := decodeBotAPIFileID(raw)
	if !ok {
		return "", "FILE_ID_INVALID"
	}
	return key, ""
}

// stickerEmojisFromAPI parses emoji_list: 1-20 emoji.
func stickerEmojisFromAPI(raw json.RawMessage) ([]string, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, "emoji_list must be non-empty"
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, "Field \"emoji_list\" must be an Array"
	}
	if len(list) == 0 {
		return nil, "emoji_list must be non-empty"
	}
	if len(list) > domain.MaxStickerEmojis {
		return nil, "Too many emoji specified"
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		var emoji string
		if err := json.Unmarshal(item, &emoji); err != nil {
			return nil, "emoji must be a String"
		}
		out = append(out, emoji)
	}
	return out, ""
}

// stickerKeywordsFromAPI parses keywords: 0-20 strings, at most 64
// characters together.
func stickerKeywordsFromAPI(raw json.RawMessage) ([]string, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, ""
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, "Field \"keywords\" must be an Array"
	}
	if len(list) > domain.MaxStickerSetKeywords {
		return nil, "Too many keywords specified"
	}
	out := make([]string, 0, len(list))
	total := 0
	for _, item := range list {
		var keyword string
		if err := json.Unmarshal(item, &keyword); err != nil {
			return nil, "keyword must be a String"
		}
		keyword = strings.TrimSpace(strings.ReplaceAll(keyword, ",", " "))
		total += utf8.RuneCountInString(keyword)
		if keyword != "" {
			out = append(out, keyword)
		}
	}
	if total > domain.MaxBotStickerKeywordsTotalLen {
		return nil, "Keywords are too long"
	}
	return out, ""
}

// stickerMaskPositionFromAPI parses a MaskPosition object.
func stickerMaskPositionFromAPI(raw json.RawMessage) (*domain.MaskCoords, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, ""
	}
	var mask struct {
		Point  *string  `json:"point"`
		XShift *float64 `json:"x_shift"`
		YShift *float64 `json:"y_shift"`
		Scale  *float64 `json:"scale"`
	}
	if err := json.Unmarshal(raw, &mask); err != nil {
		return nil, "Can't parse mask position JSON object"
	}
	if mask.Point == nil {
		return nil, "Field \"point\" must be a String"
	}
	points := map[string]int{"forehead": 0, "eyes": 1, "mouth": 2, "chin": 3}
	n, ok := points[strings.ToLower(*mask.Point)]
	if !ok {
		return nil, "Wrong mask position point specified"
	}
	if mask.XShift == nil || mask.YShift == nil || mask.Scale == nil {
		return nil, "Can't parse mask position JSON object"
	}
	return &domain.MaskCoords{N: n, X: *mask.XShift, Y: *mask.YShift, Zoom: *mask.Scale}, ""
}

// stickerInputFromAPI parses an InputSticker object. defaultFormat is the
// method's old sticker_format parameter, used when the object has no format
// (bots written before Bot API 7.2).
func stickerInputFromAPI(raw json.RawMessage, files map[string]uploadedFile, defaultFormat string) (domain.BotAPIInputSticker, string) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return domain.BotAPIInputSticker{}, "InputSticker must be an Object"
	}
	fail := func(text string) (domain.BotAPIInputSticker, string) {
		if text == "FILE_ID_INVALID" {
			return domain.BotAPIInputSticker{}, text
		}
		return domain.BotAPIInputSticker{}, "Can't parse InputSticker: " + text
	}
	var stickerRef string
	if err := json.Unmarshal(object["sticker"], &stickerRef); err != nil || strings.TrimSpace(stickerRef) == "" {
		return fail("Field \"sticker\" must be a String")
	}
	file, ok := botAPIFileInput(stickerRef, files, "", nil)
	if !ok {
		return fail("FILE_ID_INVALID")
	}
	format := defaultFormat
	if rawFormat, ok := object["format"]; ok || format == "" {
		if err := json.Unmarshal(rawFormat, &format); err != nil {
			return fail("Field \"format\" must be a String")
		}
	}
	format, ok = stickerFormatFromAPI(format)
	if !ok {
		return fail("Invalid sticker format specified")
	}
	emojis, text := stickerEmojisFromAPI(object["emoji_list"])
	if text != "" {
		return fail(text)
	}
	mask, text := stickerMaskPositionFromAPI(object["mask_position"])
	if text != "" {
		return fail(text)
	}
	keywords, text := stickerKeywordsFromAPI(object["keywords"])
	if text != "" {
		return fail(text)
	}
	return domain.BotAPIInputSticker{File: file, Format: format, Emojis: emojis, Keywords: keywords, MaskPosition: mask}, ""
}

func (h *handler) uploadStickerFile(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, files, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	userID, ok := stickerUserIDFromAPI(values["user_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return
	}
	format, ok := stickerFormatFromAPI(values["sticker_format"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "Invalid sticker format specified")
		return
	}
	file, ok := botAPIFileInput(values["sticker"], files, "sticker", nil)
	if !ok || len(file.Bytes) == 0 {
		writeAPIError(w, http.StatusBadRequest, "There is no sticker in the request")
		return
	}
	doc, err := gateway.BotAPIUploadStickerFile(r.Context(), botID, userID, file, format)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	fileID := encodeBotAPIFileID("doc:" + strconv.FormatInt(doc.ID, 10))
	out := map[string]any{"file_id": fileID, "file_unique_id": fileID}
	if doc.Size > 0 {
		out["file_size"] = doc.Size
	}
	writeAPIOK(w, out)
}

func (h *handler) createNewStickerSet(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, files, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	userID, ok := stickerUserIDFromAPI(values["user_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return
	}
	name := strings.TrimSpace(values["name"])
	if name == "" {
		writeAPIError(w, http.StatusBadRequest, "Sticker set name must be non-empty")
		return
	}
	title := stickerTitleFromAPI(values["title"])
	if title == "" {
		writeAPIError(w, http.StatusBadRequest, "Sticker set title must be non-empty")
		return
	}
	stickerType := strings.TrimSpace(values["sticker_type"])
	if _, ok := domain.StickerSetKindForType(stickerType); !ok {
		writeAPIError(w, http.StatusBadRequest, "Unsupported sticker type specified")
		return
	}
	raw := strings.TrimSpace(values["stickers"])
	if raw == "" {
		writeAPIError(w, http.StatusBadRequest, "Parameter \"stickers\" is required")
		return
	}
	var list []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		var probe any
		if json.Unmarshal([]byte(raw), &probe) != nil {
			writeAPIError(w, http.StatusBadRequest, "Can't parse stickers JSON object")
		} else {
			writeAPIError(w, http.StatusBadRequest, "Expected an Array of InputSticker")
		}
		return
	}
	if len(list) > domain.MaxBotStickerSetInitialItems {
		writeAPIError(w, http.StatusBadRequest, "Too many stickers specified")
		return
	}
	stickers := make([]domain.BotAPIInputSticker, 0, len(list))
	for _, item := range list {
		sticker, text := stickerInputFromAPI(item, files, values["sticker_format"])
		if text != "" {
			writeAPIError(w, http.StatusBadRequest, text)
			return
		}
		stickers = append(stickers, sticker)
	}
	err := gateway.BotAPICreateNewStickerSet(r.Context(), botID, domain.BotAPINewStickerSet{
		UserID: userID, Name: name, Title: title, StickerType: stickerType,
		NeedsRepainting: apiBool(values["needs_repainting"]), Stickers: stickers,
	})
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) addStickerToSet(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, files, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	userID, ok := stickerUserIDFromAPI(values["user_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return
	}
	name := strings.TrimSpace(values["name"])
	if name == "" {
		writeAPIError(w, http.StatusBadRequest, "Sticker set name must be non-empty")
		return
	}
	raw := strings.TrimSpace(values["sticker"])
	if raw == "" {
		writeAPIError(w, http.StatusBadRequest, "Parameter \"sticker\" is required")
		return
	}
	sticker, text := stickerInputFromAPI(json.RawMessage(raw), files, "")
	if text != "" {
		writeAPIError(w, http.StatusBadRequest, text)
		return
	}
	if err := gateway.BotAPIAddStickerToSet(r.Context(), botID, userID, name, sticker); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) setStickerPositionInSet(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, _, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	key, text := stickerFileKeyFromAPI(values["sticker"])
	if text != "" {
		writeAPIError(w, http.StatusBadRequest, text)
		return
	}
	position, err := strconv.Atoi(strings.TrimSpace(values["position"]))
	if err != nil || position < 0 {
		writeAPIError(w, http.StatusBadRequest, "STICKER_POSITION_INVALID")
		return
	}
	if err := gateway.BotAPISetStickerPositionInSet(r.Context(), botID, key, position); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) deleteStickerFromSet(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, _, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	key, text := stickerFileKeyFromAPI(values["sticker"])
	if text != "" {
		writeAPIError(w, http.StatusBadRequest, text)
		return
	}
	if err := gateway.BotAPIDeleteStickerFromSet(r.Context(), botID, key); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) replaceStickerInSet(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, files, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	userID, ok := stickerUserIDFromAPI(values["user_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return
	}
	name := strings.TrimSpace(values["name"])
	if name == "" {
		writeAPIError(w, http.StatusBadRequest, "Sticker set name must be non-empty")
		return
	}
	oldKey, text := stickerFileKeyFromAPI(values["old_sticker"])
	if text != "" {
		writeAPIError(w, http.StatusBadRequest, text)
		return
	}
	raw := strings.TrimSpace(values["sticker"])
	if raw == "" {
		writeAPIError(w, http.StatusBadRequest, "Parameter \"sticker\" is required")
		return
	}
	sticker, text := stickerInputFromAPI(json.RawMessage(raw), files, "")
	if text != "" {
		writeAPIError(w, http.StatusBadRequest, text)
		return
	}
	if err := gateway.BotAPIReplaceStickerInSet(r.Context(), botID, userID, name, oldKey, sticker); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

// changeSticker is setStickerEmojiList, setStickerKeywords and
// setStickerMaskPosition; field names the one parameter that changes.
func (h *handler) changeSticker(w http.ResponseWriter, r *http.Request, botID int64, field string) {
	gateway, values, _, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	key, text := stickerFileKeyFromAPI(values["sticker"])
	if text != "" {
		writeAPIError(w, http.StatusBadRequest, text)
		return
	}
	raw := json.RawMessage(strings.TrimSpace(values[field]))
	var change domain.StickerChange
	switch field {
	case "emoji_list":
		emojis, text := stickerEmojisFromAPI(raw)
		if text != "" {
			writeAPIError(w, http.StatusBadRequest, text)
			return
		}
		change.SetEmojis, change.Emojis = true, emojis
	case "keywords":
		keywords, text := stickerKeywordsFromAPI(raw)
		if text != "" {
			writeAPIError(w, http.StatusBadRequest, text)
			return
		}
		change.SetKeywords, change.Keywords = true, strings.Join(keywords, ",")
	case "mask_position":
		mask, text := stickerMaskPositionFromAPI(raw)
		if text != "" {
			writeAPIError(w, http.StatusBadRequest, text)
			return
		}
		change.SetMaskCoords, change.MaskCoords = true, mask
	}
	if err := gateway.BotAPIChangeSticker(r.Context(), botID, key, change); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) setStickerSetTitle(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, _, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(values["name"])
	if name == "" {
		writeAPIError(w, http.StatusBadRequest, "Sticker set name must be non-empty")
		return
	}
	title := stickerTitleFromAPI(values["title"])
	if title == "" {
		writeAPIError(w, http.StatusBadRequest, "Sticker set title must be non-empty")
		return
	}
	if err := gateway.BotAPISetStickerSetTitle(r.Context(), botID, name, title); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) setStickerSetThumbnail(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, files, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(values["name"])
	if name == "" {
		writeAPIError(w, http.StatusBadRequest, "Sticker set name must be non-empty")
		return
	}
	userID, ok := stickerUserIDFromAPI(values["user_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return
	}
	var thumbnail *domain.BotAPIFileInput
	format := ""
	_, uploaded := files["thumbnail"]
	if raw := strings.TrimSpace(values["thumbnail"]); raw != "" || uploaded {
		file, ok := botAPIFileInput(raw, files, "thumbnail", nil)
		if !ok {
			writeAPIError(w, http.StatusBadRequest, "FILE_ID_INVALID")
			return
		}
		thumbnail = &file
		format, ok = stickerFormatFromAPI(values["format"])
		if !ok {
			writeAPIError(w, http.StatusBadRequest, "Invalid sticker format specified")
			return
		}
	}
	if err := gateway.BotAPISetStickerSetThumbnail(r.Context(), botID, userID, name, thumbnail, format); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) setCustomEmojiStickerSetThumbnail(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, _, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(values["name"])
	if name == "" {
		writeAPIError(w, http.StatusBadRequest, "Sticker set name must be non-empty")
		return
	}
	var customEmojiID int64
	if raw := strings.TrimSpace(values["custom_emoji_id"]); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			writeAPIError(w, http.StatusBadRequest, "Invalid custom emoji identifier specified")
			return
		}
		customEmojiID = id
	}
	if err := gateway.BotAPISetCustomEmojiStickerSetThumbnail(r.Context(), botID, name, customEmojiID); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) deleteStickerSet(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, _, ok := h.stickerSetRequest(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(values["name"])
	if name == "" {
		writeAPIError(w, http.StatusBadRequest, "Sticker set name must be non-empty")
		return
	}
	if err := gateway.BotAPIDeleteStickerSet(r.Context(), botID, name); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

// apiStickerSetThumbnail is a set's own thumbnail file (setStickerSetThumbnail)
// as a PhotoSize; sets whose icon is their first sticker have none, as on
// Telegram.
func apiStickerSetThumbnail(set domain.StickerSet) (map[string]any, bool) {
	if set.ThumbFileDocumentID == 0 {
		return nil, false
	}
	fileID := encodeBotAPIFileID("doc:" + strconv.FormatInt(set.ThumbFileDocumentID, 10))
	out := map[string]any{
		"file_id":        fileID,
		"file_unique_id": fileID,
		"width":          domain.StickerSetThumbSide,
		"height":         domain.StickerSetThumbSide,
	}
	for _, size := range set.Thumbs {
		if size.Size > 0 && size.Kind != domain.PhotoSizeKindPath {
			out["file_size"] = size.Size
			break
		}
	}
	return out, true
}

// apiMaskPosition is a mask sticker's MaskPosition.
func apiMaskPosition(coords *domain.MaskCoords) (map[string]any, bool) {
	if coords == nil {
		return nil, false
	}
	points := []string{"forehead", "eyes", "mouth", "chin"}
	if coords.N < 0 || coords.N >= len(points) {
		return nil, false
	}
	return map[string]any{
		"point":   points[coords.N],
		"x_shift": coords.X,
		"y_shift": coords.Y,
		"scale":   coords.Zoom,
	}, true
}
