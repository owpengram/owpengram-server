package postgres

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// wave3-games: bot_games, bot_game_scores, the game-score service message
// and the game short name of queued callback queries.

func TestBotGamesAndScoresPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	bot, err := users.Create(ctx, domain.User{AccessHash: 941, Phone: "+1941" + suffix + "01", FirstName: "GameBot"})
	if err != nil {
		t.Fatalf("create bot user: %v", err)
	}
	player, err := users.Create(ctx, domain.User{AccessHash: 942, Phone: "+1942" + suffix + "02", FirstName: "Player"})
	if err != nil {
		t.Fatalf("create player: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO bots (bot_user_id, owner_user_id, token_secret) VALUES ($1, $2, 'games-secret')`, bot.ID, player.ID); err != nil {
		t.Fatalf("seed bot: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM bot_game_scores WHERE bot_user_id = $1`, bot.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM bot_games WHERE bot_user_id = $1`, bot.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM bots WHERE bot_user_id = $1`, bot.ID)
	})
	store := NewBotStore(pool)

	game := domain.BotGame{
		BotUserID: bot.ID, AccessHash: 4242, ShortName: "Lumber", Title: "Lumberjack", Description: "Chop",
		Photo:    &domain.Photo{ID: 77, AccessHash: 7, Sizes: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "x", W: 640, H: 360}}},
		Document: &domain.Document{ID: 78, AccessHash: 8, MimeType: "image/gif"}, CreatedAt: 100,
	}
	created, err := store.CreateBotGame(ctx, game)
	if err != nil || created.ID == 0 || created.UpdatedAt != 100 {
		t.Fatalf("create game = %+v, %v", created, err)
	}
	dup := game
	dup.ShortName = "lumber"
	if _, err := store.CreateBotGame(ctx, dup); !errors.Is(err, domain.ErrBotGameShortNameOccupied) {
		t.Fatalf("duplicate short name err = %v", err)
	}
	invalid := game
	invalid.ShortName = "1x"
	if _, err := store.CreateBotGame(ctx, invalid); !errors.Is(err, domain.ErrBotGameInvalid) {
		t.Fatalf("invalid game err = %v", err)
	}
	byName, found, err := store.BotGameByShortName(ctx, bot.ID, "LUMBER")
	if err != nil || !found || byName.ID != created.ID || byName.Photo == nil || byName.Photo.Sizes[0].W != 640 ||
		byName.Document == nil || byName.Document.MimeType != "image/gif" {
		t.Fatalf("by short name = %+v found=%v err=%v", byName, found, err)
	}
	if _, found, _ := store.BotGameByShortName(ctx, player.ID, "lumber"); found {
		t.Fatal("another bot sees the game")
	}
	edit := created
	edit.Title, edit.Document, edit.UpdatedAt = "Lumberjack 2", nil, 200
	updated, err := store.UpdateBotGame(ctx, edit)
	if err != nil || updated.Title != "Lumberjack 2" || updated.Document != nil || updated.ShortName != "Lumber" || updated.UpdatedAt != 200 {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	foreign := edit
	foreign.BotUserID = player.ID
	if _, err := store.UpdateBotGame(ctx, foreign); !errors.Is(err, domain.ErrBotGameNotFound) {
		t.Fatalf("foreign update err = %v", err)
	}
	second := game
	second.ShortName, second.AccessHash = "second_game", 4343
	if _, err := store.CreateBotGame(ctx, second); err != nil {
		t.Fatalf("second game: %v", err)
	}
	list, err := store.ListBotGames(ctx, bot.ID)
	if err != nil || len(list) != 2 || list[0].ShortName != "Lumber" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := store.DeleteBotGame(ctx, player.ID, created.ID); !errors.Is(err, domain.ErrBotGameNotFound) {
		t.Fatalf("foreign delete err = %v", err)
	}

	scope := domain.ChannelGameScoreScope(bot.ID, 555, 9)
	res, err := store.SetGameScore(ctx, domain.SetGameScoreRequest{Scope: scope, UserID: player.ID, Score: 50, Date: 10})
	if err != nil || !res.Changed || res.HadPrevious {
		t.Fatalf("first score = %+v, %v", res, err)
	}
	if _, err := store.SetGameScore(ctx, domain.SetGameScoreRequest{Scope: scope, UserID: player.ID, Score: 50, Date: 11}); !errors.Is(err, domain.ErrGameScoreNotModified) {
		t.Fatalf("equal score err = %v", err)
	}
	res, err = store.SetGameScore(ctx, domain.SetGameScoreRequest{Scope: scope, UserID: player.ID, Score: 20, Force: true, Date: 12})
	if err != nil || !res.Changed || res.Previous != 50 {
		t.Fatalf("forced score = %+v, %v", res, err)
	}
	// Concurrent raises serialize: exactly the highest one wins.
	var wg sync.WaitGroup
	for score := 21; score <= 30; score++ {
		wg.Add(1)
		go func(score int) {
			defer wg.Done()
			_, _ = store.SetGameScore(ctx, domain.SetGameScoreRequest{Scope: scope, UserID: player.ID, Score: score, Date: 13})
		}(score)
	}
	wg.Wait()
	if _, err := store.SetGameScore(ctx, domain.SetGameScoreRequest{Scope: domain.PrivateGameScoreScope(bot.ID, 123456), UserID: bot.ID, Score: 3, Date: 14}); err != nil {
		t.Fatalf("private scope score: %v", err)
	}
	scores, err := store.GameScores(ctx, scope)
	if err != nil || len(scores) != 1 || scores[0].Score != 30 || scores[0].UserID != player.ID {
		t.Fatalf("scores = %+v, %v", scores, err)
	}
	if err := store.DeleteBotGame(ctx, bot.ID, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, found, _ := store.BotGameByID(ctx, created.ID); found {
		t.Fatal("deleted game still found")
	}
}

func TestChannelGameScoreMessageAndCallbackGameShortNamePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 951, Phone: "+1951" + suffix + "01", FirstName: "GameOwner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	var channelID int64
	t.Cleanup(func() {
		if channelID != 0 {
			_, _ = pool.Exec(context.Background(), "DELETE FROM channels WHERE id = $1", channelID)
		}
		_, _ = pool.Exec(context.Background(), "DELETE FROM bot_api_updates WHERE bot_user_id = $1", owner.ID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", owner.ID)
	})
	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID, Title: "Games " + suffix, Megagroup: true, Date: 1700000600,
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	channelID = created.Channel.ID
	sent, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		UserID: owner.ID, ChannelID: channelID, RandomID: 7101, Message: "game here", Date: 1700000601,
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	res, err := channels.AppendGameScoreMessage(ctx, channelID, owner.ID, 1700000602,
		domain.ChannelMessageAction{Type: domain.ChannelActionGameScore, GameID: 31, GameScore: 120},
		&domain.MessageReply{MessageID: sent.Message.ID})
	if err != nil {
		t.Fatalf("append game score: %v", err)
	}
	if res.Message.ID <= sent.Message.ID || res.Event.Pts <= sent.Event.Pts || len(res.Recipients) == 0 {
		t.Fatalf("result = %+v", res)
	}
	history, err := channels.GetChannelMessages(ctx, owner.ID, channelID, []int{res.Message.ID})
	if err != nil || len(history.Messages) != 1 {
		t.Fatalf("history = %+v, %v", history.Messages, err)
	}
	got := history.Messages[0]
	if got.Action == nil || got.Action.Type != domain.ChannelActionGameScore || got.Action.GameID != 31 || got.Action.GameScore != 120 ||
		got.ReplyTo == nil || got.ReplyTo.MessageID != sent.Message.ID || got.SenderUserID != owner.ID {
		t.Fatalf("stored service = %+v action=%+v reply=%+v", got, got.Action, got.ReplyTo)
	}

	// The durable Bot API queue keeps the game short name of a callback.
	if _, err := pool.Exec(ctx, `INSERT INTO bots (bot_user_id, owner_user_id, token_secret) VALUES ($1, $1, 'games-queue-secret')`, owner.ID); err != nil {
		t.Fatalf("seed bot: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM bot_api_updates WHERE bot_user_id = $1", owner.ID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM bots WHERE bot_user_id = $1", owner.ID)
	})
	updates := NewBotAPIUpdateStore(pool)
	callback := &domain.BotCallbackQuery{
		ID: 880099, BotUserID: owner.ID, UserID: owner.ID,
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}, MessageID: 17,
		ChatInstance: 990099, GameShortName: "lumber",
	}
	row, _, err := updates.EnqueueBotAPIUpdate(ctx, domain.EnqueueBotAPIUpdateRequest{
		BotUserID: owner.ID, Kind: domain.BotAPIUpdateCallbackQuery,
		Peer: callback.Peer, MessageID: callback.MessageID, Date: int(time.Now().Unix()), Callback: callback,
	})
	if err != nil {
		t.Fatalf("enqueue game callback: %v", err)
	}
	items, err := updates.ListBotAPIUpdates(ctx, owner.ID, row.ID, 10)
	if err != nil || len(items) != 1 || items[0].Callback == nil || items[0].Callback.GameShortName != "lumber" || len(items[0].Callback.Data) != 0 {
		t.Fatalf("queued game callback = %+v, %v", items, err)
	}
}
