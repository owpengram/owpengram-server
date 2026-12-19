package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

// wave4-business handler tests.

type fakeBusinessGateway struct {
	*fakeBotAPIGateway
	conn         domain.BusinessBotConnection
	owner        domain.User
	sendConn     domain.BusinessBotConnection
	sendBusiness bool
	transferred  int64
	gifts        domain.BotAPIBusinessOwnedGifts
	story        domain.BotAPIBusinessStoryInput
	accepted     domain.BotAPIAcceptedGiftTypes
	readArgs     [2]int64
	deletedIDs   []int
}

func (g *fakeBusinessGateway) check(botID int64, id string) (domain.BusinessBotConnection, error) {
	if id != g.conn.ID || botID != g.conn.BotUserID {
		return domain.BusinessBotConnection{}, errors.New("BUSINESS_CONNECTION_INVALID")
	}
	if !g.conn.Enabled {
		return domain.BusinessBotConnection{}, errors.New("BUSINESS_CONNECTION_INVALID")
	}
	return g.conn, nil
}

func (g *fakeBusinessGateway) BotAPIBusinessConnection(_ context.Context, botID int64, id string) (domain.BotAPIBusinessConnectionView, error) {
	if id != g.conn.ID || botID != g.conn.BotUserID {
		return domain.BotAPIBusinessConnectionView{}, errors.New("BUSINESS_CONNECTION_INVALID")
	}
	return domain.BotAPIBusinessConnectionView{Connection: g.conn, Owner: g.owner, IsEnabled: g.conn.Enabled}, nil
}

func (g *fakeBusinessGateway) BotAPIBusinessConnectionForAction(_ context.Context, botID int64, id string) (domain.BusinessBotConnection, error) {
	return g.check(botID, id)
}

func (g *fakeBusinessGateway) BotAPIBusinessMessageContext(ctx context.Context, botID int64, msg domain.Message) (domain.UpdateEvent, error) {
	conn, ok := domain.BotAPIBusinessConnectionFrom(ctx)
	if !ok {
		return domain.UpdateEvent{}, errors.New("BUSINESS_CONNECTION_INVALID")
	}
	return domain.UpdateEvent{Message: msg, Users: []domain.User{g.owner, g.self},
		BotAPIEvent: &domain.BotAPIEvent{Business: &domain.BotAPIBusinessEvent{
			ConnectionID: conn.ID, OwnerUserID: conn.OwnerUserID, BotUserID: botID, MessageID: msg.ID, SentByBot: true,
		}}}, nil
}

func (g *fakeBusinessGateway) BotAPISendMessage(ctx context.Context, botID, chatID int64, text string, entities []domain.MessageEntity, markup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	g.sendConn, g.sendBusiness = domain.BotAPIBusinessConnectionFrom(ctx)
	return g.fakeBotAPIGateway.BotAPISendMessage(ctx, botID, chatID, text, entities, markup, opts)
}

func (g *fakeBusinessGateway) BotAPIReadBusinessMessage(_ context.Context, botID int64, id string, chatID int64, messageID int) (bool, error) {
	if _, err := g.check(botID, id); err != nil {
		return false, err
	}
	g.readArgs = [2]int64{chatID, int64(messageID)}
	return true, nil
}

func (g *fakeBusinessGateway) BotAPIDeleteBusinessMessages(_ context.Context, botID int64, id string, ids []int) (bool, error) {
	if _, err := g.check(botID, id); err != nil {
		return false, err
	}
	g.deletedIDs = ids
	return true, nil
}

func (g *fakeBusinessGateway) BotAPISetBusinessAccountName(_ context.Context, botID int64, id, first, last string) (bool, error) {
	_, err := g.check(botID, id)
	return err == nil, err
}

func (g *fakeBusinessGateway) BotAPISetBusinessAccountUsername(_ context.Context, botID int64, id, username string) (bool, error) {
	_, err := g.check(botID, id)
	return err == nil, err
}

func (g *fakeBusinessGateway) BotAPISetBusinessAccountBio(_ context.Context, botID int64, id, bio string) (bool, error) {
	_, err := g.check(botID, id)
	return err == nil, err
}

func (g *fakeBusinessGateway) BotAPISetBusinessAccountProfilePhoto(_ context.Context, botID int64, id string, animated bool, data []byte, ts float64, isPublic bool) (bool, error) {
	_, err := g.check(botID, id)
	return err == nil, err
}

func (g *fakeBusinessGateway) BotAPIRemoveBusinessAccountProfilePhoto(_ context.Context, botID int64, id string, isPublic bool) (bool, error) {
	_, err := g.check(botID, id)
	return err == nil, err
}

func (g *fakeBusinessGateway) BotAPISetBusinessAccountGiftSettings(_ context.Context, botID int64, id string, show bool, accepted domain.BotAPIAcceptedGiftTypes) (bool, error) {
	g.accepted = accepted
	_, err := g.check(botID, id)
	return err == nil, err
}

func (g *fakeBusinessGateway) BotAPIBusinessStarBalance(_ context.Context, botID int64, id string) (int64, error) {
	if _, err := g.check(botID, id); err != nil {
		return 0, err
	}
	return 250, nil
}

func (g *fakeBusinessGateway) BotAPITransferBusinessStars(_ context.Context, botID int64, id string, amount int64) (bool, error) {
	if _, err := g.check(botID, id); err != nil {
		return false, err
	}
	g.transferred += amount
	return true, nil
}

func (g *fakeBusinessGateway) BotAPIBusinessAccountGifts(_ context.Context, botID int64, id string, filter domain.BotAPIOwnedGiftsFilter) (domain.BotAPIBusinessOwnedGifts, error) {
	if _, err := g.check(botID, id); err != nil {
		return domain.BotAPIBusinessOwnedGifts{}, err
	}
	return g.gifts, nil
}

func (g *fakeBusinessGateway) BotAPIConvertBusinessGift(_ context.Context, botID int64, id, owned string) (bool, error) {
	_, err := g.check(botID, id)
	return err == nil, err
}

func (g *fakeBusinessGateway) BotAPIUpgradeBusinessGift(_ context.Context, botID int64, id, owned string, keep bool, stars int64) (bool, error) {
	_, err := g.check(botID, id)
	return err == nil, err
}

func (g *fakeBusinessGateway) BotAPITransferBusinessGift(_ context.Context, botID int64, id, owned string, to, stars int64) (bool, error) {
	_, err := g.check(botID, id)
	return err == nil, err
}

func (g *fakeBusinessGateway) BotAPIPostBusinessStory(_ context.Context, botID int64, id string, in domain.BotAPIBusinessStoryInput) (domain.BotAPIBusinessStoryView, error) {
	if _, err := g.check(botID, id); err != nil {
		return domain.BotAPIBusinessStoryView{}, err
	}
	g.story = in
	return domain.BotAPIBusinessStoryView{StoryID: 7, Owner: g.owner}, nil
}

func (g *fakeBusinessGateway) BotAPIRepostBusinessStory(_ context.Context, botID int64, id string, from int64, fromStory int, in domain.BotAPIBusinessStoryInput) (domain.BotAPIBusinessStoryView, error) {
	return domain.BotAPIBusinessStoryView{StoryID: 8, Owner: g.owner}, nil
}

func (g *fakeBusinessGateway) BotAPIEditBusinessStory(_ context.Context, botID int64, id string, storyID int, in domain.BotAPIBusinessStoryInput) (domain.BotAPIBusinessStoryView, error) {
	return domain.BotAPIBusinessStoryView{StoryID: storyID, Owner: g.owner}, nil
}

func (g *fakeBusinessGateway) BotAPIDeleteBusinessStory(_ context.Context, botID int64, id string, storyID int) (bool, error) {
	_, err := g.check(botID, id)
	return err == nil, err
}

func newBusinessHandler() (*fakeBusinessGateway, *fakeBotAPIBots, http.Handler) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	owner := domain.User{ID: 5001, FirstName: "Shop", Username: "shop"}
	gateway := &fakeBusinessGateway{
		fakeBotAPIGateway: &fakeBotAPIGateway{self: domain.User{ID: 1001, FirstName: "Echo", Username: "echo_bot", Bot: true}},
		owner:             owner,
		conn: domain.BusinessBotConnection{ID: "bcABC", OwnerUserID: owner.ID, BotUserID: 1001, Enabled: true, Date: 1700000000,
			Rights: domain.BusinessBotRights{Reply: true, ViewGifts: true}},
	}
	gateway.sendMessage = domain.Message{ID: 77, Out: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 6001}, Body: "hi", Date: 1700000001}
	return gateway, bots, (&handler{bots: bots, gateway: gateway}).routes()
}

func decodeResult(t *testing.T, body []byte) (bool, json.RawMessage, string) {
	t.Helper()
	var resp apiResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return resp.OK, resp.Result, resp.Description
}

func TestGetBusinessConnection(t *testing.T) {
	_, bots, h := newBusinessHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "getBusinessConnection", `{"business_connection_id":"bcABC"}`)
	ok, result, desc := decodeResult(t, rec.Body.Bytes())
	if !ok {
		t.Fatalf("getBusinessConnection: %s", desc)
	}
	got := roundTrip(t, result)
	if got["id"] != "bcABC" || got["user_chat_id"] != float64(5001) || got["is_enabled"] != true {
		t.Fatalf("connection = %v", got)
	}
	rights := got["rights"].(map[string]any)
	if rights["can_reply"] != true || rights["can_view_gifts_and_stars"] != true || rights["can_transfer_stars"] != nil {
		t.Fatalf("rights = %v", rights)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getBusinessConnection", `{"business_connection_id":"nope"}`)
	if ok, _, desc := decodeResult(t, rec.Body.Bytes()); ok || rec.Code != http.StatusBadRequest || desc != "Bad Request: business connection not found" {
		t.Fatalf("unknown id = %d %s", rec.Code, desc)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getBusinessConnection", `{}`)
	if ok, _, _ := decodeResult(t, rec.Body.Bytes()); ok || rec.Code != http.StatusBadRequest {
		t.Fatalf("missing id = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSendMessageThroughBusinessConnection(t *testing.T) {
	gateway, bots, h := newBusinessHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"business_connection_id":"bcABC","chat_id":6001,"text":"hi"}`)
	ok, result, desc := decodeResult(t, rec.Body.Bytes())
	if !ok {
		t.Fatalf("sendMessage: %s", desc)
	}
	if !gateway.sendBusiness || gateway.sendConn.ID != "bcABC" || gateway.sendText != "hi" {
		t.Fatalf("gateway got business=%v conn=%+v text=%q", gateway.sendBusiness, gateway.sendConn, gateway.sendText)
	}
	msg := roundTrip(t, result)
	if msg["business_connection_id"] != "bcABC" {
		t.Fatalf("message = %v", msg)
	}
	if from := msg["from"].(map[string]any); from["id"] != float64(5001) || from["is_bot"] != false {
		t.Fatalf("from = %v", from)
	}
	if bot := msg["sender_business_bot"].(map[string]any); bot["id"] != float64(1001) || bot["is_bot"] != true {
		t.Fatalf("sender_business_bot = %v", bot)
	}

	// Without a connection the plain path runs, with no business context.
	rec = performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"chat_id":6001,"text":"plain"}`)
	if ok, _, desc := decodeResult(t, rec.Body.Bytes()); !ok || gateway.sendBusiness {
		t.Fatalf("plain sendMessage ok=%v business=%v %s", ok, gateway.sendBusiness, desc)
	}

	// A disabled connection is refused before the method runs.
	gateway.conn.Enabled = false
	gateway.sendCalled = false
	rec = performBotAPIRequest(t, h, bots.profile, "sendMessage", `{"business_connection_id":"bcABC","chat_id":6001,"text":"x"}`)
	if ok, _, desc := decodeResult(t, rec.Body.Bytes()); ok || gateway.sendCalled || desc != "Bad Request: business connection not found" {
		t.Fatalf("disabled connection ok=%v sent=%v %s", ok, gateway.sendCalled, desc)
	}
}

func TestBusinessReadDeleteAndMoneyHandlers(t *testing.T) {
	gateway, bots, h := newBusinessHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "readBusinessMessage", `{"business_connection_id":"bcABC","chat_id":6001,"message_id":12}`)
	if ok, _, desc := decodeResult(t, rec.Body.Bytes()); !ok || gateway.readArgs != [2]int64{6001, 12} {
		t.Fatalf("readBusinessMessage ok=%v args=%v %s", ok, gateway.readArgs, desc)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "deleteBusinessMessages", `{"business_connection_id":"bcABC","message_ids":[3,4]}`)
	if ok, _, desc := decodeResult(t, rec.Body.Bytes()); !ok || len(gateway.deletedIDs) != 2 {
		t.Fatalf("deleteBusinessMessages ok=%v ids=%v %s", ok, gateway.deletedIDs, desc)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getBusinessAccountStarBalance", `{"business_connection_id":"bcABC"}`)
	ok, result, desc := decodeResult(t, rec.Body.Bytes())
	if !ok || roundTrip(t, result)["amount"] != float64(250) {
		t.Fatalf("balance ok=%v %s %s", ok, result, desc)
	}
	for _, bad := range []string{`0`, `10001`, `"x"`} {
		rec = performBotAPIRequest(t, h, bots.profile, "transferBusinessAccountStars", `{"business_connection_id":"bcABC","star_count":`+bad+`}`)
		if ok, _, _ := decodeResult(t, rec.Body.Bytes()); ok {
			t.Fatalf("transfer %s accepted", bad)
		}
	}
	rec = performBotAPIRequest(t, h, bots.profile, "transferBusinessAccountStars", `{"business_connection_id":"bcABC","star_count":40}`)
	if ok, _, desc := decodeResult(t, rec.Body.Bytes()); !ok || gateway.transferred != 40 {
		t.Fatalf("transfer ok=%v moved=%d %s", ok, gateway.transferred, desc)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "setBusinessAccountGiftSettings", `{"business_connection_id":"bcABC","show_gift_button":true,"accepted_gift_types":{"unlimited_gifts":true,"unique_gifts":true}}`)
	if ok, _, desc := decodeResult(t, rec.Body.Bytes()); !ok || !gateway.accepted.UnlimitedGifts || !gateway.accepted.UniqueGifts || gateway.accepted.LimitedGifts {
		t.Fatalf("gift settings ok=%v accepted=%+v %s", ok, gateway.accepted, desc)
	}
}

func TestGetBusinessAccountGiftsProjection(t *testing.T) {
	gateway, bots, h := newBusinessHandler()
	gateway.gifts = domain.BotAPIBusinessOwnedGifts{
		Total: 2, NextOffset: "next", Now: 1700000000,
		Gifts: []domain.SavedStarGift{
			{MsgID: 31, GiftID: 9, FromUserID: 6001, Date: 1699990000, ConvertStars: 15, Message: "thanks", LifecycleStatus: domain.StarGiftLifecycleActive},
			{MsgID: 32, GiftID: 9, Date: 1699990001, UniqueGiftID: 44, TransferStars: 25, CanTransferAt: 1700000500, LifecycleStatus: domain.StarGiftLifecycleActive,
				Unique: &domain.UniqueStarGift{ID: 44, GiftID: 9, Title: "Cake", Slug: "Cake-12", Num: 12,
					Model:    domain.StarGiftCollectibleAttribute{Name: "Choco", RarityPermille: 20},
					Pattern:  domain.StarGiftCollectibleAttribute{Name: "Dots", RarityPermille: 10},
					Backdrop: domain.StarGiftCollectibleAttribute{Name: "Blue", RarityPermille: 15, CenterColor: 1, EdgeColor: 2, PatternColor: 3, TextColor: 4}}},
		},
		Catalog: map[int64]domain.StarGift{9: {ID: 9, Stars: 50, Title: "Cake", UpgradeStars: -1}},
		Users:   []domain.User{{ID: 6001, FirstName: "Customer"}},
	}
	rec := performBotAPIRequest(t, h, bots.profile, "getBusinessAccountGifts", `{"business_connection_id":"bcABC"}`)
	ok, result, desc := decodeResult(t, rec.Body.Bytes())
	if !ok {
		t.Fatalf("getBusinessAccountGifts: %s", desc)
	}
	got := roundTrip(t, result)
	if got["total_count"] != float64(2) || got["next_offset"] != "next" {
		t.Fatalf("page = %v", got)
	}
	items := got["gifts"].([]any)
	regular := items[0].(map[string]any)
	if regular["type"] != "regular" || regular["owned_gift_id"] != "31" || regular["convert_star_count"] != float64(15) || regular["text"] != "thanks" {
		t.Fatalf("regular = %v", regular)
	}
	if regular["sender_user"].(map[string]any)["id"] != float64(6001) {
		t.Fatalf("sender = %v", regular["sender_user"])
	}
	unique := items[1].(map[string]any)
	if unique["type"] != "unique" || unique["transfer_star_count"] != float64(25) || unique["next_transfer_date"] != float64(1700000500) || unique["can_be_transferred"] != nil {
		t.Fatalf("unique = %v", unique)
	}
	gift := unique["gift"].(map[string]any)
	if gift["name"] != "Cake-12" || gift["base_name"] != "Cake" || gift["number"] != float64(12) {
		t.Fatalf("unique gift = %v", gift)
	}
	if rec := performBotAPIRequest(t, h, bots.profile, "getBusinessAccountGifts", `{"business_connection_id":"bcABC","limit":101}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("limit 101 = %d", rec.Code)
	}
}

func TestPostStoryParsesContent(t *testing.T) {
	gateway, bots, h := newBusinessHandler()
	rec := performBotAPIRequest(t, h, bots.profile, "postStory", `{"business_connection_id":"bcABC","content":{"type":"photo","photo":"https://example.invalid/p.jpg"},"active_period":86400}`)
	if ok, _, _ := decodeResult(t, rec.Body.Bytes()); ok {
		t.Fatalf("postStory with a URL accepted; a story needs a new upload")
	}
	rec = performBotAPIRequest(t, h, bots.profile, "postStory", `{"business_connection_id":"bcABC","content":{"type":"gif"},"active_period":86400}`)
	if ok, _, desc := decodeResult(t, rec.Body.Bytes()); ok || desc != "Bad Request: can't parse InputStoryContent JSON object" {
		t.Fatalf("bad content = %v %s", ok, desc)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "deleteStory", `{"business_connection_id":"bcABC","story_id":7}`)
	if ok, _, desc := decodeResult(t, rec.Body.Bytes()); !ok {
		t.Fatalf("deleteStory: %s", desc)
	}
	_ = gateway
}

func TestBusinessUpdateProjection(t *testing.T) {
	owner := domain.User{ID: 5001, FirstName: "Shop"}
	customer := domain.User{ID: 6001, FirstName: "Customer"}
	users := map[int64]domain.User{owner.ID: owner, customer.ID: customer}
	chat := domain.Peer{Type: domain.PeerTypeUser, ID: customer.ID}
	msg := domain.Message{ID: 15, Peer: chat, From: domain.Peer{Type: domain.PeerTypeUser, ID: customer.ID}, Body: "hello", Date: 1700000000}
	event := domain.UpdateEvent{
		BotAPIEventKind: domain.BotAPIUpdateBusinessMessage, Message: msg, Users: []domain.User{owner, customer},
		BotAPIEvent: &domain.BotAPIEvent{Chat: chat, Business: &domain.BotAPIBusinessEvent{ConnectionID: "bcABC", OwnerUserID: owner.ID, BotUserID: 1001, MessageID: 15}},
	}
	out := apiBusinessEventUpdate(event, users, nil)
	if out == nil || out["business_connection_id"] != "bcABC" || out["sender_business_bot"] != nil {
		t.Fatalf("business_message = %v", out)
	}
	if from := out["from"].(map[string]any); from["id"] != int64(customer.ID) && from["id"] != customer.ID {
		t.Fatalf("from = %v", from)
	}
	// A message that does not match the event is dropped, never shown.
	event.Message.ID = 16
	if apiBusinessEventUpdate(event, users, nil) != nil {
		t.Fatalf("mismatched message projected")
	}
	deleted := domain.UpdateEvent{
		BotAPIEventKind: domain.BotAPIUpdateDeletedBusinessMessages,
		BotAPIEvent:     &domain.BotAPIEvent{Chat: chat, Business: &domain.BotAPIBusinessEvent{ConnectionID: "bcABC", OwnerUserID: owner.ID, BotUserID: 1001, MessageIDs: []int{3, 4}}},
	}
	got := apiBusinessEventUpdate(deleted, users, nil)
	if got["business_connection_id"] != "bcABC" || len(got["message_ids"].([]int)) != 2 {
		t.Fatalf("deleted_business_messages = %v", got)
	}
	conn := domain.UpdateEvent{
		BotAPIEventKind: domain.BotAPIUpdateBusinessConnection,
		BotAPIEvent:     &domain.BotAPIEvent{ActorUserID: owner.ID, Business: &domain.BotAPIBusinessEvent{ConnectionID: "bcABC", OwnerUserID: owner.ID, BotUserID: 1001, Enabled: false, ConnectionDate: 1}},
	}
	if got := apiBusinessEventUpdate(conn, users, nil); got["is_enabled"] != false || got["rights"] != nil || got["user_chat_id"] != owner.ID {
		t.Fatalf("business_connection = %v", got)
	}
}
