package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	botsapp "telesrv/internal/app/bots"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
	"telesrv/internal/venuesearch"
)

type venueRPCSearcher struct{ at *venuesearch.Point }

func (s *venueRPCSearcher) Find(_ context.Context, _ string, at *venuesearch.Point) ([]venuesearch.Venue, error) {
	s.at = at
	return []venuesearch.Venue{
		{ID: "node/1", Title: "Coffee Lab", Address: "Khreshchatyk 1, Kyiv", Type: "food/coffeeshop", Lat: 50.4501, Lon: 30.5234},
		{ID: "way/2", Title: "Park", Type: "parks_outdoors/park", Lat: 50.46, Lon: 30.53},
	}, nil
}

// TestVenueBotInlineQueryWithGeoEncodes drives the iOS location picker's
// request (messages.getInlineBotResults on @geo with a geo_point, its own
// peer and an empty query) through the edge, checks the venue results, and
// encodes the whole response: a nil required TL field would panic here
// instead of leaving the client's picker stuck loading.
func TestVenueBotInlineQueryWithGeoEncodes(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	botStore := memory.NewBotStore(users)
	owner, err := users.Create(ctx, domain.User{AccessHash: 7301, Phone: "15550007301", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	search := &venueRPCSearcher{}
	bots := botsapp.NewService(users, botStore, memory.NewMessageStore(memory.NewDialogStore()), botsapp.WithVenueSearch(search, nil, 0))
	router := New(Config{DC: 2, IP: "127.0.0.1", Port: 2398}, Deps{Users: appusers.NewService(users), Bots: bots, ServiceBotInlineResults: bots}, zaptest.NewLogger(t), clock.System)

	// The bot user must carry bot_inline_geo, or iOS never attaches its location.
	wireBot := router.withBotProfileFlags(ctx, &tg.User{ID: domain.VenueBotUserID, Bot: true})
	if !wireBot.BotInlineGeo || wireBot.BotInlinePlaceholder == "" {
		t.Fatalf("@geo user flags: inline_geo=%v placeholder=%q", wireBot.BotInlineGeo, wireBot.BotInlinePlaceholder)
	}

	req := &tg.MessagesGetInlineBotResultsRequest{
		Bot:   inputUser(domain.VenueBotUser()),
		Peer:  &tg.InputPeerSelf{},
		Query: "",
	}
	req.SetGeoPoint(&tg.InputGeoPoint{Lat: 50.4501, Long: 30.5234})
	got, err := router.onMessagesGetInlineBotResults(WithUserID(ctx, owner.ID), req)
	if err != nil {
		t.Fatalf("@geo inline query: %v", err)
	}
	if search.at == nil || search.at.Lat != 50.4501 || search.at.Lon != 30.5234 {
		t.Fatalf("searcher location = %+v", search.at)
	}
	if got.QueryID == 0 || len(got.Results) != 2 {
		t.Fatalf("query_id %d, %d results", got.QueryID, len(got.Results))
	}
	res, ok := got.Results[0].(*tg.BotInlineResult)
	if !ok {
		t.Fatalf("result type = %T", got.Results[0])
	}
	msg, ok := res.SendMessage.(*tg.BotInlineMessageMediaVenue)
	if !ok {
		t.Fatalf("send_message = %T", res.SendMessage)
	}
	geo, ok := msg.Geo.(*tg.GeoPoint)
	if !ok || geo.Lat != 50.4501 || geo.Long != 30.5234 || geo.AccessHash == 0 {
		t.Fatalf("venue geo = %#v", msg.Geo)
	}
	if res.Type != "venue" || msg.Title != "Coffee Lab" || msg.Address != "Khreshchatyk 1, Kyiv" ||
		msg.Provider != venuesearch.Provider || msg.VenueID != "node/1" || msg.VenueType != "food/coffeeshop" {
		t.Fatalf("venue = type %q %+v", res.Type, msg)
	}

	var buf bin.Buffer
	if err := got.Encode(&buf); err != nil {
		t.Fatalf("encode messages.botResults: %v", err)
	}
	var decoded tg.MessagesBotResults
	if err := decoded.Decode(&bin.Buffer{Buf: buf.Buf}); err != nil {
		t.Fatalf("decode messages.botResults: %v", err)
	}
	if len(decoded.Results) != 2 {
		t.Fatalf("round trip lost results: %d", len(decoded.Results))
	}

	// The picked venue sends through the ordinary inline-result path.
	if _, _, ok := router.inlines.resultForSendContext(ctx, router.clock.Now(), owner.ID, got.QueryID, "node/1"); !ok {
		t.Fatal("venue result not registered for messages.sendInlineBotResult")
	}
}
