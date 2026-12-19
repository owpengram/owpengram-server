package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// wave4-content: widget_query and shared_widget_query rows pass the
// bot_api_updates constraints of migration 20261224100000, round-trip their
// payload, and are de-duplicated by key; a payload-less event row is still
// refused.
func TestBotAPIWidgetQueryQueueRoundTrip(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	bot, err := users.Create(ctx, domain.User{AccessHash: 941, Phone: "+1941" + suffix + "01", FirstName: "WidgetQueueBot"})
	if err != nil {
		t.Fatalf("create bot user: %v", err)
	}
	user, err := users.Create(ctx, domain.User{AccessHash: 942, Phone: "+1942" + suffix + "02", FirstName: "WidgetUser"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO bots (bot_user_id, owner_user_id, token_secret) VALUES ($1, $1, 'widget-queue-secret')`, bot.ID); err != nil {
		t.Fatalf("seed bot: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM bot_api_updates WHERE bot_user_id = $1", bot.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM bot_api_update_states WHERE bot_user_id = $1", bot.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM bots WHERE bot_user_id = $1", bot.ID)
	})

	store := NewBotAPIUpdateStore(pool)
	query := domain.BotAPIEvent{
		Key: "widget-query:1", ActorUserID: user.ID, Chat: domain.Peer{Type: domain.PeerTypeUser, ID: user.ID}, Date: 1_800_000_000,
		WidgetQuery: &domain.BotAPIWidgetQuery{QueryID: 1, MessageID: 5, ChatInstance: 9, Type: "data", Data: []byte("tap")},
	}
	first, created, err := store.EnqueueBotAPIUpdate(ctx, domain.EnqueueBotAPIUpdateRequest{BotUserID: bot.ID, Kind: domain.BotAPIUpdateWidgetQuery, Date: query.Date, Event: &query})
	if err != nil || !created {
		t.Fatalf("enqueue widget_query: created=%v err=%v", created, err)
	}
	if _, created, err := store.EnqueueBotAPIUpdate(ctx, domain.EnqueueBotAPIUpdateRequest{BotUserID: bot.ID, Kind: domain.BotAPIUpdateWidgetQuery, Date: query.Date, Event: &query}); err != nil || created {
		t.Fatalf("duplicate widget_query: created=%v err=%v", created, err)
	}
	shared := domain.BotAPIEvent{
		Key: "widget-query:2", ActorUserID: user.ID, Date: 1_800_000_001,
		WidgetQuery: &domain.BotAPIWidgetQuery{QueryID: 2, WidgetID: 77, Type: "sign_data", SignData: "{}",
			Wallet: &domain.BotAPIWidgetWallet{Address: "UQ", Amount: 3}, Data: []byte("sign")},
	}
	if _, created, err := store.EnqueueBotAPIUpdate(ctx, domain.EnqueueBotAPIUpdateRequest{BotUserID: bot.ID, Kind: domain.BotAPIUpdateSharedWidgetQuery, Date: shared.Date, Event: &shared}); err != nil || !created {
		t.Fatalf("enqueue shared_widget_query: created=%v err=%v", created, err)
	}

	items, err := store.ListBotAPIUpdates(ctx, bot.ID, first.ID, 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("list = %d items, %v", len(items), err)
	}
	got := items[0].Event
	if items[0].Kind != domain.BotAPIUpdateWidgetQuery || got == nil || got.WidgetQuery == nil ||
		got.WidgetQuery.QueryID != 1 || got.WidgetQuery.MessageID != 5 || string(got.WidgetQuery.Data) != "tap" || got.Chat.ID != user.ID {
		t.Fatalf("widget_query row = %+v / %+v", items[0], got)
	}
	got = items[1].Event
	if items[1].Kind != domain.BotAPIUpdateSharedWidgetQuery || got == nil || got.WidgetQuery == nil ||
		got.WidgetQuery.WidgetID != 77 || got.WidgetQuery.Wallet == nil || got.WidgetQuery.Wallet.Amount != 3 {
		t.Fatalf("shared_widget_query row = %+v / %+v", items[1], got)
	}

	// The generic event branch still needs a payload, and an unknown shape
	// of kind name is still refused.
	if _, err := pool.Exec(ctx, `INSERT INTO bot_api_updates (bot_user_id, update_kind, peer_type, peer_id, message_id, source_pts, date)
VALUES ($1, 'widget_query', '', 0, 0, 0, 1)`, bot.ID); err == nil {
		t.Fatal("payload-less widget_query row accepted")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO bot_api_updates (bot_user_id, update_kind, peer_type, peer_id, message_id, source_pts, date, event_payload)
VALUES ($1, 'Bad-Kind', '', 0, 0, 0, 1, '{}'::jsonb)`, bot.ID); err == nil {
		t.Fatal("malformed kind accepted")
	}
}
