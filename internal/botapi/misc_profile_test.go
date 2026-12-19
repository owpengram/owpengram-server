package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

type fakeMiscProfileGateway struct {
	fakeBotAPIGateway
	giftFilter domain.BotAPIGiftFilter
	chatID     int64
}

func (g *fakeMiscProfileGateway) BotAPIGetUserProfileAudios(_ context.Context, _, _ int64, offset, limit int) (domain.BotAPIUserProfileAudios, error) {
	return domain.BotAPIUserProfileAudios{TotalCount: 2, Audios: []domain.Document{{
		ID: 5, MimeType: "audio/mpeg", Size: 10,
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrAudio, AudioDuration: 30, Title: "Song", Performer: "Band"}},
	}}}, nil
}

func (g *fakeMiscProfileGateway) BotAPIGetChatShareThemeBackdrops(context.Context, int64) ([]domain.BotAPIShareThemeBackdrop, error) {
	return []domain.BotAPIShareThemeBackdrop{{ID: 3, Name: "Sea", CenterColor: 1, EdgeColor: 2, PatternColor: 3, TextColor: 4}}, nil
}

func (g *fakeMiscProfileGateway) BotAPIGetUserPersonalChatMessages(_ context.Context, botID, _ int64, limit int) ([]domain.Message, error) {
	return []domain.Message{{ID: 9, OwnerUserID: botID, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, Body: "post", Date: 100}}, nil
}

func (g *fakeMiscProfileGateway) BotAPIGetUserGifts(_ context.Context, _, _ int64, filter domain.BotAPIGiftFilter) (domain.BotAPIOwnedGifts, error) {
	g.giftFilter = filter
	unique := domain.UniqueStarGift{
		ID: 1, GiftID: 8, Title: "Pepe", Slug: "pepe-1", Num: 1, Burned: true,
		Model:    domain.StarGiftCollectibleAttribute{Name: "Gold", RarityKind: domain.StarGiftRarityPermille, RarityPermille: 15},
		Pattern:  domain.StarGiftCollectibleAttribute{Name: "Star", Crafted: true, RarityPermille: 20},
		Backdrop: domain.StarGiftCollectibleAttribute{Name: "Blue", CenterColor: 1, EdgeColor: 2, PatternColor: 3, TextColor: 4, RarityPermille: 7},
	}
	return domain.BotAPIOwnedGifts{
		TotalCount: 3, NextOffset: "next",
		Gifts: []domain.SavedStarGift{
			{FromUserID: 42, RevisionID: 1, Date: 10, Message: "hi"},
			{RevisionID: 1, Date: 11, NameHidden: true},
			{Date: 12, Unique: &unique},
		},
		Catalog: map[int64]domain.StarGift{1: {ID: 8, Stars: 50}},
		Users:   []domain.User{{ID: 42, FirstName: "Ann"}},
	}, nil
}

func (g *fakeMiscProfileGateway) BotAPIGetChatGifts(_ context.Context, _, chatID int64, filter domain.BotAPIGiftFilter) (domain.BotAPIOwnedGifts, error) {
	g.giftFilter, g.chatID = filter, chatID
	return domain.BotAPIOwnedGifts{}, nil
}

func (g *fakeMiscProfileGateway) BotAPIGetUniqueGift(_ context.Context, _ int64, name string) (domain.UniqueStarGift, error) {
	if name != "pepe-1" {
		return domain.UniqueStarGift{}, errString("STARGIFT_SLUG_INVALID")
	}
	return domain.UniqueStarGift{GiftID: 8, Title: "Pepe", Slug: "pepe-1", Num: 1, RequirePremium: true}, nil
}

type errString string

func (e errString) Error() string { return string(e) }

func miscResult(t *testing.T, h http.Handler, bots *fakeBotAPIBots, method, body string) any {
	t.Helper()
	rec := performBotAPIRequest(t, h, bots.profile, method, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s status=%d body=%s", method, rec.Code, rec.Body.String())
	}
	var resp struct {
		Result any `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Result
}

// wave4-misc: the read-only profile methods project their objects like the
// Bot API.
func TestMiscProfileMethods(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeMiscProfileGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	audios := miscResult(t, h, bots, "getUserProfileAudios", `{"user_id":42}`).(map[string]any)
	list := audios["audios"].([]any)
	if audios["total_count"].(float64) != 2 || len(list) != 1 || list[0].(map[string]any)["title"] != "Song" || list[0].(map[string]any)["duration"].(float64) != 30 {
		t.Fatalf("audios = %v", audios)
	}
	backdrops := miscResult(t, h, bots, "getChatShareThemeBackdrops", `{}`).(map[string]any)["backdrops"].([]any)
	if len(backdrops) != 1 || backdrops[0].(map[string]any)["colors"].(map[string]any)["symbol_color"].(float64) != 3 {
		t.Fatalf("backdrops = %v", backdrops)
	}
	messages := miscResult(t, h, bots, "getUserPersonalChatMessages", `{"user_id":42,"limit":5}`).([]any)
	if len(messages) != 1 || messages[0].(map[string]any)["text"] != "post" {
		t.Fatalf("messages = %v", messages)
	}
	rec := performBotAPIRequest(t, h, bots.profile, "getUserPersonalChatMessages", `{"user_id":42}`)
	if _, desc := decodeAPIError(t, rec.Body.Bytes()); desc != "Bad Request: limit must be between 1 and 20" {
		t.Fatalf("missing limit = %q", desc)
	}

	owned := miscResult(t, h, bots, "getUserGifts", `{"user_id":42,"exclude_unique":true,"exclude_limited_upgradable":true,"limit":500}`).(map[string]any)
	if !gateway.giftFilter.ExcludeUnique || !gateway.giftFilter.ExcludeLimitedUpgradable || gateway.giftFilter.Limit != 100 {
		t.Fatalf("filter = %+v", gateway.giftFilter)
	}
	gifts := owned["gifts"].([]any)
	if owned["next_offset"] != "next" || len(gifts) != 3 {
		t.Fatalf("owned = %v", owned)
	}
	first := gifts[0].(map[string]any)
	if first["type"] != "regular" || first["text"] != "hi" || first["sender_user"].(map[string]any)["first_name"] != "Ann" ||
		first["gift"].(map[string]any)["star_count"].(float64) != 50 {
		t.Fatalf("regular = %v", first)
	}
	if second := gifts[1].(map[string]any); second["is_private"] != true || second["sender_user"] != nil {
		t.Fatalf("private = %v", second)
	}
	third := gifts[2].(map[string]any)
	ug := third["gift"].(map[string]any)
	if third["type"] != "unique" || ug["name"] != "pepe-1" || ug["is_burned"] != true ||
		ug["model"].(map[string]any)["rarity_per_mille"].(float64) != 15 ||
		ug["symbol"].(map[string]any)["rarity_per_mille"].(float64) != 0 ||
		ug["backdrop"].(map[string]any)["colors"].(map[string]any)["text_color"].(float64) != 4 {
		t.Fatalf("unique = %v", third)
	}

	miscResult(t, h, bots, "getChatGifts", `{"chat_id":-1002000000001,"exclude_unsaved":true}`)
	if gateway.chatID != -1002000000001 || !gateway.giftFilter.ExcludeUnsaved {
		t.Fatalf("chat gifts = %d %+v", gateway.chatID, gateway.giftFilter)
	}
	unique := miscResult(t, h, bots, "getUniqueGift", `{"name":"pepe-1"}`).(map[string]any)
	if unique["gift_id"] != "8" || unique["base_name"] != "Pepe" || unique["is_premium"] != true {
		t.Fatalf("unique gift = %v", unique)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getUniqueGift", `{"name":"nope"}`)
	if _, desc := decodeAPIError(t, rec.Body.Bytes()); desc != "Bad Request: gift not found" {
		t.Fatalf("unknown unique = %q", desc)
	}
}
