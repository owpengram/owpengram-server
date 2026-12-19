package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

type fakeStickerSetGateway struct {
	fakeStickerReadGateway
	calls     []string
	userID    int64
	name      string
	key       string
	position  int
	newSet    domain.BotAPINewStickerSet
	sticker   domain.BotAPIInputSticker
	change    domain.StickerChange
	title     string
	thumb     *domain.BotAPIFileInput
	format    string
	emojiID   int64
	uploadDoc domain.Document
	err       error
}

func (f *fakeStickerSetGateway) record(call string) error {
	f.calls = append(f.calls, call)
	return f.err
}

func (f *fakeStickerSetGateway) BotAPIUploadStickerFile(_ context.Context, _ int64, userID int64, file domain.BotAPIFileInput, format string) (domain.Document, error) {
	f.userID, f.format, f.sticker.File = userID, format, file
	return f.uploadDoc, f.record("upload")
}

func (f *fakeStickerSetGateway) BotAPICreateNewStickerSet(_ context.Context, _ int64, in domain.BotAPINewStickerSet) error {
	f.newSet = in
	return f.record("create")
}

func (f *fakeStickerSetGateway) BotAPIAddStickerToSet(_ context.Context, _ int64, userID int64, name string, sticker domain.BotAPIInputSticker) error {
	f.userID, f.name, f.sticker = userID, name, sticker
	return f.record("add")
}

func (f *fakeStickerSetGateway) BotAPISetStickerPositionInSet(_ context.Context, _ int64, key string, position int) error {
	f.key, f.position = key, position
	return f.record("position")
}

func (f *fakeStickerSetGateway) BotAPIDeleteStickerFromSet(_ context.Context, _ int64, key string) error {
	f.key = key
	return f.record("remove")
}

func (f *fakeStickerSetGateway) BotAPIReplaceStickerInSet(_ context.Context, _ int64, userID int64, name, oldKey string, sticker domain.BotAPIInputSticker) error {
	f.userID, f.name, f.key, f.sticker = userID, name, oldKey, sticker
	return f.record("replace")
}

func (f *fakeStickerSetGateway) BotAPIChangeSticker(_ context.Context, _ int64, key string, change domain.StickerChange) error {
	f.key, f.change = key, change
	return f.record("change")
}

func (f *fakeStickerSetGateway) BotAPISetStickerSetTitle(_ context.Context, _ int64, name, title string) error {
	f.name, f.title = name, title
	return f.record("title")
}

func (f *fakeStickerSetGateway) BotAPISetStickerSetThumbnail(_ context.Context, _ int64, userID int64, name string, thumb *domain.BotAPIFileInput, format string) error {
	f.userID, f.name, f.thumb, f.format = userID, name, thumb, format
	return f.record("thumb")
}

func (f *fakeStickerSetGateway) BotAPISetCustomEmojiStickerSetThumbnail(_ context.Context, _ int64, name string, id int64) error {
	f.name, f.emojiID = name, id
	return f.record("emojithumb")
}

func (f *fakeStickerSetGateway) BotAPIDeleteStickerSet(_ context.Context, _ int64, name string) error {
	f.name = name
	return f.record("delete")
}

func newStickerSetTestHandler() (*fakeBotAPIBots, *fakeStickerSetGateway, http.Handler) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeStickerSetGateway{}
	return bots, gateway, (&handler{bots: bots, gateway: gateway}).routes()
}

func TestUploadStickerFileReturnsFile(t *testing.T) {
	bots, gateway, h := newStickerSetTestHandler()
	gateway.uploadDoc = domain.Document{ID: 7001, Size: 1234}
	rec := postMultipart(t, h, bots.profile, "uploadStickerFile",
		map[string]string{"user_id": "2001", "sticker_format": "static"}, map[string][]byte{"sticker": []byte("png")})
	var resp struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if key, ok := decodeBotAPIFileID(resp.Result["file_id"].(string)); !ok || key != "doc:7001" || resp.Result["file_size"] != float64(1234) {
		t.Fatalf("result = %+v", resp.Result)
	}
	if gateway.userID != 2001 || gateway.format != "static" || string(gateway.sticker.File.Bytes) != "png" {
		t.Fatalf("gateway got user=%d format=%q", gateway.userID, gateway.format)
	}

	rec = postMultipart(t, h, bots.profile, "uploadStickerFile",
		map[string]string{"user_id": "2001", "sticker_format": "gif"}, map[string][]byte{"sticker": []byte("png")})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid sticker format specified") {
		t.Fatalf("bad format status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = postMultipart(t, h, bots.profile, "uploadStickerFile",
		map[string]string{"user_id": "2001", "sticker_format": "static"}, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "there is no sticker in the request") {
		t.Fatalf("no file status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = postMultipart(t, h, bots.profile, "uploadStickerFile",
		map[string]string{"user_id": "x", "sticker_format": "static"}, map[string][]byte{"sticker": []byte("png")})
	if rec.Code != http.StatusBadRequest || rec.Body.String() != wantAPIErrorBody(http.StatusBadRequest, "USER_ID_INVALID") {
		t.Fatalf("bad user status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func wantAPIErrorBody(status int, code string) string {
	body, _ := json.Marshal(map[string]any{"description": wantAPIDesc(status, code), "error_code": status, "ok": false})
	return string(body) + "\n"
}

func TestCreateNewStickerSetParsesInputStickers(t *testing.T) {
	bots, gateway, h := newStickerSetTestHandler()
	fileID := encodeBotAPIFileID("doc:55")
	stickers := `[{"sticker":"attach://one","format":"static","emoji_list":["😀","😺"],"keywords":["cat","happy, face"]},` +
		`{"sticker":"` + fileID + `","format":"video","emoji_list":["🐶"],"mask_position":{"point":"eyes","x_shift":-0.5,"y_shift":0.25,"scale":2}}]`
	rec := postMultipart(t, h, bots.profile, "createNewStickerSet", map[string]string{
		"user_id": "2001", "name": "cats_by_testbot", "title": "  Cats  ", "sticker_type": "mask",
		"stickers": stickers, "needs_repainting": "true",
	}, map[string][]byte{"one": []byte("img")})
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"ok\":true,\"result\":true}\n" {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	in := gateway.newSet
	if in.UserID != 2001 || in.Name != "cats_by_testbot" || in.Title != "Cats" || in.StickerType != "mask" || !in.NeedsRepainting || len(in.Stickers) != 2 {
		t.Fatalf("set = %+v", in)
	}
	first, second := in.Stickers[0], in.Stickers[1]
	if string(first.File.Bytes) != "img" || first.Format != "static" || len(first.Emojis) != 2 || first.Emojis[1] != "😺" ||
		len(first.Keywords) != 2 || first.Keywords[1] != "happy  face" || first.MaskPosition != nil {
		t.Fatalf("first = %+v", first)
	}
	if second.File.LocationKey != "doc:55" || second.Format != "video" || second.MaskPosition == nil ||
		*second.MaskPosition != (domain.MaskCoords{N: 1, X: -0.5, Y: 0.25, Zoom: 2}) {
		t.Fatalf("second = %+v mask=%+v", second, second.MaskPosition)
	}

	cases := []struct {
		name, stickers, want string
	}{
		{"no emoji", `[{"sticker":"` + fileID + `","format":"static","emoji_list":[]}]`, "emoji_list must be non-empty"},
		{"bad format", `[{"sticker":"` + fileID + `","format":"gif","emoji_list":["😀"]}]`, "Invalid sticker format specified"},
		{"bad point", `[{"sticker":"` + fileID + `","format":"static","emoji_list":["😀"],"mask_position":{"point":"nose","x_shift":0,"y_shift":0,"scale":1}}]`, "Wrong mask position point specified"},
		{"long keywords", `[{"sticker":"` + fileID + `","format":"static","emoji_list":["😀"],"keywords":["` + strings.Repeat("k", 65) + `"]}]`, "Keywords are too long"},
		{"too many emoji", `[{"sticker":"` + fileID + `","format":"static","emoji_list":[` + strings.TrimSuffix(strings.Repeat(`"😀",`, 21), ",") + `]}]`, "Too many emoji specified"},
		{"not array", `{"sticker":"x"}`, "Expected an Array of InputSticker"},
	}
	for _, tc := range cases {
		gateway.calls = nil
		rec := performBotAPIRequest(t, h, bots.profile, "createNewStickerSet",
			`{"user_id":2001,"name":"cats_by_testbot","title":"Cats","stickers":`+jsonString(tc.stickers)+`}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(tc.want)) || len(gateway.calls) != 0 {
			t.Fatalf("%s: status=%d body=%s calls=%v", tc.name, rec.Code, rec.Body.String(), gateway.calls)
		}
	}
	tooMany := "[" + strings.TrimSuffix(strings.Repeat(`{"sticker":"`+fileID+`","format":"static","emoji_list":["😀"]},`, 51), ",") + "]"
	rec = performBotAPIRequest(t, h, bots.profile, "createNewStickerSet",
		`{"user_id":2001,"name":"cats_by_testbot","title":"Cats","stickers":`+jsonString(tooMany)+`}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "too many stickers specified") {
		t.Fatalf("50+ stickers status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Bots older than Bot API 7.2 pass sticker_format for the whole set.
	rec = performBotAPIRequest(t, h, bots.profile, "createNewStickerSet",
		`{"user_id":2001,"name":"cats_by_testbot","title":"Cats","sticker_format":"video","stickers":`+jsonString(`[{"sticker":"`+fileID+`","emoji_list":["😀"]}]`)+`}`)
	if rec.Code != http.StatusOK || gateway.newSet.Stickers[0].Format != "video" {
		t.Fatalf("legacy sticker_format status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "createNewStickerSet",
		`{"user_id":2001,"name":"cats_by_testbot","title":"Cats","sticker_type":"animated","stickers":"[]"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unsupported sticker type specified") {
		t.Fatalf("bad type status=%d body=%s", rec.Code, rec.Body.String())
	}

	gateway.err = errors.New("PACK_SHORT_NAME_OCCUPIED")
	rec = performBotAPIRequest(t, h, bots.profile, "createNewStickerSet",
		`{"user_id":2001,"name":"cats_by_testbot","title":"Cats","stickers":`+jsonString(`[{"sticker":"`+fileID+`","format":"static","emoji_list":["😀"]}]`)+`}`)
	if rec.Code != http.StatusBadRequest || rec.Body.String() != wantAPIErrorBody(http.StatusBadRequest, "PACK_SHORT_NAME_OCCUPIED") {
		t.Fatalf("occupied status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestStickerSetEditMethodsRouteToGateway(t *testing.T) {
	bots, gateway, h := newStickerSetTestHandler()
	fileID := encodeBotAPIFileID("doc:77")
	sticker := jsonString(`{"sticker":"` + fileID + `","format":"animated","emoji_list":["🔥"]}`)
	steps := []struct {
		method, body, call string
		check              func() bool
	}{
		{"addStickerToSet", `{"user_id":2001,"name":"cats_by_testbot","sticker":` + sticker + `}`, "add",
			func() bool { return gateway.userID == 2001 && gateway.sticker.Format == "animated" }},
		{"setStickerPositionInSet", `{"sticker":"` + fileID + `","position":3}`, "position",
			func() bool { return gateway.key == "doc:77" && gateway.position == 3 }},
		{"deleteStickerFromSet", `{"sticker":"` + fileID + `"}`, "remove", func() bool { return gateway.key == "doc:77" }},
		{"replaceStickerInSet", `{"user_id":2001,"name":"cats_by_testbot","old_sticker":"` + fileID + `","sticker":` + sticker + `}`, "replace",
			func() bool { return gateway.key == "doc:77" && gateway.sticker.Emojis[0] == "🔥" }},
		{"setStickerEmojiList", `{"sticker":"` + fileID + `","emoji_list":["😀","😁"]}`, "change",
			func() bool {
				return gateway.change.SetEmojis && len(gateway.change.Emojis) == 2 && !gateway.change.SetKeywords
			}},
		{"setStickerKeywords", `{"sticker":"` + fileID + `","keywords":["a","b"]}`, "change",
			func() bool {
				return gateway.change.SetKeywords && gateway.change.Keywords == "a,b" && !gateway.change.SetEmojis
			}},
		{"setStickerKeywords", `{"sticker":"` + fileID + `"}`, "change",
			func() bool { return gateway.change.SetKeywords && gateway.change.Keywords == "" }},
		{"setStickerMaskPosition", `{"sticker":"` + fileID + `","mask_position":{"point":"chin","x_shift":1,"y_shift":1,"scale":1}}`, "change",
			func() bool {
				return gateway.change.SetMaskCoords && gateway.change.MaskCoords != nil && gateway.change.MaskCoords.N == 3
			}},
		{"setStickerMaskPosition", `{"sticker":"` + fileID + `"}`, "change",
			func() bool { return gateway.change.SetMaskCoords && gateway.change.MaskCoords == nil }},
		{"setStickerSetTitle", `{"name":"cats_by_testbot","title":"New"}`, "title", func() bool { return gateway.title == "New" }},
		{"setStickerSetThumbnail", `{"name":"cats_by_testbot","user_id":2001,"thumbnail":"` + fileID + `","format":"static"}`, "thumb",
			func() bool {
				return gateway.thumb != nil && gateway.thumb.LocationKey == "doc:77" && gateway.format == "static"
			}},
		{"setStickerSetThumbnail", `{"name":"cats_by_testbot","user_id":2001}`, "thumb", func() bool { return gateway.thumb == nil }},
		{"setStickerSetThumb", `{"name":"cats_by_testbot","user_id":2001}`, "thumb", func() bool { return gateway.thumb == nil }},
		{"setCustomEmojiStickerSetThumbnail", `{"name":"emo_by_testbot","custom_emoji_id":"9001"}`, "emojithumb", func() bool { return gateway.emojiID == 9001 }},
		{"setCustomEmojiStickerSetThumbnail", `{"name":"emo_by_testbot"}`, "emojithumb", func() bool { return gateway.emojiID == 0 }},
		{"deleteStickerSet", `{"name":"cats_by_testbot"}`, "delete", func() bool { return gateway.name == "cats_by_testbot" }},
	}
	for _, step := range steps {
		gateway.calls = nil
		gateway.change = domain.StickerChange{}
		rec := performBotAPIRequest(t, h, bots.profile, step.method, step.body)
		if rec.Code != http.StatusOK || len(gateway.calls) != 1 || gateway.calls[0] != step.call || !step.check() {
			t.Fatalf("%s %s: status=%d body=%s calls=%v", step.method, step.body, rec.Code, rec.Body.String(), gateway.calls)
		}
	}

	bad := []struct{ method, body, want string }{
		{"setStickerPositionInSet", `{"sticker":"` + fileID + `","position":-1}`, "STICKER_POSITION_INVALID"},
		{"deleteStickerFromSet", `{"sticker":"garbage"}`, "wrong file identifier/HTTP URL specified"},
		{"setStickerEmojiList", `{"sticker":"` + fileID + `","emoji_list":[]}`, "emoji_list must be non-empty"},
		{"setStickerSetTitle", `{"name":"cats_by_testbot","title":"  "}`, "sticker set title must be non-empty"},
		{"setStickerSetThumbnail", `{"name":"cats_by_testbot","user_id":2001,"thumbnail":"` + fileID + `","format":"png"}`, "invalid sticker format specified"},
		{"setCustomEmojiStickerSetThumbnail", `{"name":"emo_by_testbot","custom_emoji_id":"abc"}`, "invalid custom emoji identifier specified"},
		{"deleteStickerSet", `{}`, "sticker set name must be non-empty"},
	}
	for _, tc := range bad {
		gateway.calls = nil
		rec := performBotAPIRequest(t, h, bots.profile, tc.method, tc.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(tc.want)) || len(gateway.calls) != 0 {
			t.Fatalf("%s %s: status=%d body=%s calls=%v", tc.method, tc.body, rec.Code, rec.Body.String(), gateway.calls)
		}
	}

	gateway.err = errors.New("STICKERSET_INVALID")
	rec := performBotAPIRequest(t, h, bots.profile, "deleteStickerSet", `{"name":"other_by_otherbot"}`)
	if rec.Code != http.StatusBadRequest || rec.Body.String() != wantAPIErrorBody(http.StatusBadRequest, "STICKERSET_INVALID") {
		t.Fatalf("foreign set status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestStickerSetMethodsWithoutGateway(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	h := (&handler{bots: bots, gateway: &fakeStickerReadGateway{}}).routes()
	rec := performBotAPIRequest(t, h, bots.profile, "deleteStickerSet", `{"name":"x_by_testbot"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestStickerSetProjectionCarriesThumbnailAndMask(t *testing.T) {
	set := domain.StickerSet{
		ShortName: "masks_by_testbot", Title: "Masks", Kind: domain.StickerSetKindMasks, Masks: true,
		ThumbFileDocumentID: 9100, Thumbs: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "s", W: 100, H: 100, Size: 321}},
	}
	docs := []domain.Document{{ID: 9101, MimeType: "image/webp", Attributes: []domain.DocumentAttribute{{
		Kind: domain.DocAttrSticker, Mask: true, Alt: "😎", MaskCoords: &domain.MaskCoords{N: 1, X: 0.5, Y: -1, Zoom: 1.5},
	}}}}
	out := apiStickerSet(set, docs)
	thumb, ok := out["thumbnail"].(map[string]any)
	if !ok || thumb["width"] != 100 || fmt.Sprint(thumb["file_size"]) != "321" {
		t.Fatalf("thumbnail = %+v", out["thumbnail"])
	}
	if key, _ := decodeBotAPIFileID(thumb["file_id"].(string)); key != "doc:9100" {
		t.Fatalf("thumbnail key = %q", key)
	}
	stickers := out["stickers"].([]map[string]any)
	mask, ok := stickers[0]["mask_position"].(map[string]any)
	if !ok || mask["point"] != "eyes" || mask["x_shift"] != 0.5 || mask["scale"] != 1.5 || stickers[0]["type"] != "mask" {
		t.Fatalf("sticker = %+v", stickers[0])
	}
	set.ThumbFileDocumentID = 0
	if _, ok := apiStickerSet(set, nil)["thumbnail"]; ok {
		t.Fatal("set without a thumbnail file has a thumbnail")
	}
}
