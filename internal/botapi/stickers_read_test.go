package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

type fakeStickerReadGateway struct {
	fakeBotAPIGateway
	ids []int64
}

func (f *fakeStickerReadGateway) BotAPIGetStickerSet(_ context.Context, _ int64, name string) (domain.StickerSet, []domain.Document, error) {
	if name != "cats" {
		return domain.StickerSet{}, nil, errors.New("STICKERSET_INVALID")
	}
	return domain.StickerSet{ShortName: "cats", Title: "Cats", Kind: domain.StickerSetKindStickers},
		[]domain.Document{{ID: 501, MimeType: "image/webp", Size: 10, Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker, Alt: "x", W: 512, H: 300}}}}, nil
}

func (f *fakeStickerReadGateway) BotAPIGetCustomEmojiStickers(_ context.Context, _ int64, ids []int64) ([]domain.Document, error) {
	f.ids = ids
	return []domain.Document{{ID: 601, MimeType: "video/webm", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrCustomEmoji, Alt: "y", TextColor: true}}}}, nil
}

func (f *fakeStickerReadGateway) BotAPIGetForumTopicIconStickers(context.Context, int64) ([]domain.Document, error) {
	return nil, nil
}

func TestStickerReadMethods(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeStickerReadGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	rec := performBotAPIRequest(t, h, bots.profile, "getStickerSet", `{"name":"cats"}`)
	var set struct {
		Result struct {
			Name        string           `json:"name"`
			Title       string           `json:"title"`
			StickerType string           `json:"sticker_type"`
			Stickers    []map[string]any `json:"stickers"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &set); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("getStickerSet status=%d body=%s", rec.Code, rec.Body.String())
	}
	if set.Result.Name != "cats" || set.Result.StickerType != "regular" || len(set.Result.Stickers) != 1 {
		t.Fatalf("set = %+v", set.Result)
	}
	st := set.Result.Stickers[0]
	if st["type"] != "regular" || st["set_name"] != "cats" || st["emoji"] != "x" || st["height"] != float64(300) ||
		st["is_animated"] != false || st["is_video"] != false || st["file_id"] == "" {
		t.Fatalf("sticker = %+v", st)
	}
	// The file_id is the one sendSticker resolves.
	if key, ok := decodeBotAPIFileID(st["file_id"].(string)); !ok || key != "doc:501" {
		t.Fatalf("file_id key = %q", key)
	}

	rec = performBotAPIRequest(t, h, bots.profile, "getStickerSet", `{"name":"dogs"}`)
	if rec.Code != http.StatusBadRequest || rec.Body.String() != "{\"description\":\"Bad Request: STICKERSET_INVALID\",\"error_code\":400,\"ok\":false}\n" {
		t.Fatalf("unknown set status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = performBotAPIRequest(t, h, bots.profile, "getCustomEmojiStickers", `{"custom_emoji_ids":["601",602]}`)
	var emoji struct {
		Result []map[string]any `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &emoji); err != nil || rec.Code != http.StatusOK || len(emoji.Result) != 1 {
		t.Fatalf("emoji status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(gateway.ids) != 2 || gateway.ids[1] != 602 {
		t.Fatalf("ids = %v", gateway.ids)
	}
	e := emoji.Result[0]
	if e["type"] != "custom_emoji" || e["custom_emoji_id"] != "601" || e["needs_repainting"] != true || e["is_video"] != true {
		t.Fatalf("emoji = %+v", e)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getCustomEmojiStickers", `{"custom_emoji_ids":["abc"]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id status=%d", rec.Code)
	}

	rec = performBotAPIRequest(t, h, bots.profile, "getForumTopicIconStickers", `{}`)
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"ok\":true,\"result\":[]}\n" {
		t.Fatalf("icons status=%d body=%s", rec.Code, rec.Body.String())
	}
}
