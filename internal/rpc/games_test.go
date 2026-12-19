package rpc

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	appbots "telesrv/internal/app/bots"
	"telesrv/internal/domain"
)

// wave3-games tests.

func createTestGame(t *testing.T, fixture botAPIReceiveFixture, shortName string) domain.BotGame {
	t.Helper()
	bots, ok := fixture.router.deps.Bots.(*appbots.Service)
	if !ok {
		t.Fatalf("bots service = %T", fixture.router.deps.Bots)
	}
	game, err := bots.CreateBotGame(fixture.ctx, domain.BotGame{
		BotUserID: fixture.bot.ID, AccessHash: 777, ShortName: shortName, Title: "Lumberjack",
		Description: "Chop", Photo: &domain.Photo{ID: 8600, AccessHash: 86}, CreatedAt: 1,
	})
	if err != nil {
		t.Fatalf("create game: %v", err)
	}
	return game
}

func TestBotAPISendGameRules(t *testing.T) {
	fixture, _, groupID := newMsgsFixture(t)
	createTestGame(t, fixture, "lumber")

	msg, err := fixture.router.BotAPISendGame(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "lumber", nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("sendGame private: %v", err)
	}
	if !msg.Media.IsGame() || msg.Media.Game.Title != "Lumberjack" || msg.ReplyMarkup == nil ||
		msg.ReplyMarkup.Inline[0][0].Type != domain.MarkupButtonGame || msg.ReplyMarkup.Inline[0][0].Text != "Play Lumberjack" {
		t.Fatalf("sent game = %+v markup=%+v", msg.Media, msg.ReplyMarkup)
	}
	owner := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID)
	if !owner.Media.IsGame() {
		t.Fatalf("owner sees %+v, want the game", owner.Media)
	}
	if wire, ok := tgMessageMedia(owner.Media).(*tg.MessageMediaGame); !ok || wire.Game.ShortName != "lumber" {
		t.Fatalf("wire media = %#v", tgMessageMedia(owner.Media))
	}

	group, err := fixture.router.BotAPISendGame(fixture.ctx, fixture.bot.ID, groupID, "LUMBER", nil, domain.BotAPISendOptions{})
	if err != nil || !group.Media.IsGame() {
		t.Fatalf("sendGame group = %+v, %v", group, err)
	}

	_, err = fixture.router.BotAPISendGame(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "nogame", nil, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "unknown game", err, "GAME_SHORT_NAME_INVALID")

	urlFirst := &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupInline, Inline: [][]domain.MarkupButton{{
		{Type: domain.MarkupButtonURL, Text: "site", URL: "https://example.com"},
	}}}
	_, err = fixture.router.BotAPISendGame(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "lumber", urlFirst, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "markup without game button", err, "REPLY_MARKUP_GAME_EMPTY")

	gameButton := &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupInline, Inline: [][]domain.MarkupButton{{
		{Type: domain.MarkupButtonGame, Text: "Play"},
	}}}
	_, err = fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "text", nil, gameButton, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "game button on text", err, "BUTTON_TYPE_INVALID")
}

func TestBotAPISendGameRefusesChannels(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	createTestGame(t, fixture, "lumber")
	created, err := fixture.channels.CreateChannel(fixture.ctx, fixture.owner.ID, domain.CreateChannelRequest{
		CreatorUserID: fixture.owner.ID, Title: "News", Broadcast: true, RandomID: 4243, Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	// A user sharing the bot's game into a broadcast channel is refused too.
	ctx := WithUserID(fixture.ctx, fixture.owner.ID)
	_, err = fixture.router.onMessagesSendMedia(ctx, &tg.MessagesSendMediaRequest{
		Peer:     &tg.InputPeerChannel{ChannelID: created.Channel.ID, AccessHash: created.Channel.AccessHash},
		Media:    &tg.InputMediaGame{ID: &tg.InputGameShortName{BotID: &tg.InputUser{UserID: fixture.bot.ID, AccessHash: fixture.bot.AccessHash}, ShortName: "lumber"}},
		RandomID: 5151,
	})
	if !tgerr.Is(err, "CHAT_SEND_GAME_FORBIDDEN") {
		t.Fatalf("share game to channel err = %v, want CHAT_SEND_GAME_FORBIDDEN", err)
	}
}

func TestMTProtoUserSharesGameViaBot(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	game := createTestGame(t, fixture, "lumber")
	ctx := WithUserID(fixture.ctx, fixture.owner.ID)
	if _, err := fixture.router.onMessagesSendMedia(ctx, &tg.MessagesSendMediaRequest{
		Peer:     &tg.InputPeerUser{UserID: fixture.bot.ID, AccessHash: fixture.bot.AccessHash},
		Media:    &tg.InputMediaGame{ID: &tg.InputGameID{ID: game.ID, AccessHash: game.AccessHash}},
		RandomID: 5152,
	}); err != nil {
		t.Fatalf("share game: %v", err)
	}
	sent := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID)
	if !sent.Media.IsGame() || sent.ViaBotID != fixture.bot.ID || !domain.ReplyMarkupHasGameButton(sent.ReplyMarkup) {
		t.Fatalf("shared game = %+v via=%d markup=%+v", sent.Media, sent.ViaBotID, sent.ReplyMarkup)
	}
	// A wrong access hash is not a game.
	_, err := fixture.router.onMessagesSendMedia(ctx, &tg.MessagesSendMediaRequest{
		Peer:     &tg.InputPeerUser{UserID: fixture.bot.ID, AccessHash: fixture.bot.AccessHash},
		Media:    &tg.InputMediaGame{ID: &tg.InputGameID{ID: game.ID, AccessHash: game.AccessHash + 1}},
		RandomID: 5153,
	})
	if !tgerr.Is(err, "MEDIA_INVALID") {
		t.Fatalf("forged game id err = %v, want MEDIA_INVALID", err)
	}
}

func TestGameCallbackQueryCarriesShortNameAndHTTPSURL(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	createTestGame(t, fixture, "lumber")
	if _, err := fixture.router.BotAPISendGame(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "lumber", nil, domain.BotAPISendOptions{}); err != nil {
		t.Fatalf("sendGame: %v", err)
	}
	userMsg := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID)
	seen := map[int64]bool{}

	press := func(answerURL string) *tg.MessagesBotCallbackAnswer {
		t.Helper()
		ctx, cancel := context.WithTimeout(WithUserID(context.Background(), fixture.owner.ID), 5*time.Second)
		defer cancel()
		type result struct {
			answer *tg.MessagesBotCallbackAnswer
			err    error
		}
		ch := make(chan result, 1)
		go func() {
			answer, err := fixture.router.onMessagesGetBotCallbackAnswer(ctx, &tg.MessagesGetBotCallbackAnswerRequest{
				Game: true, Peer: &tg.InputPeerUser{UserID: fixture.bot.ID, AccessHash: fixture.bot.AccessHash}, MsgID: userMsg.ID,
			})
			ch <- result{answer, err}
		}()
		event := waitForNewGameCallback(t, ctx, fixture.router, fixture.bot.ID, seen)
		callback := event.BotCallbackQuery
		seen[callback.ID] = true
		if callback == nil || callback.GameShortName != "lumber" || len(callback.Data) != 0 || callback.MessageID <= 0 {
			t.Fatalf("game callback = %+v", callback)
		}
		if ok, err := fixture.router.BotAPIAnswerCallbackQuery(ctx, fixture.bot.ID, strconv.FormatInt(callback.ID, 10), "", answerURL, false, 0); err != nil || !ok {
			t.Fatalf("answer = %v, %v", ok, err)
		}
		select {
		case got := <-ch:
			if got.err != nil {
				t.Fatalf("press: %v", got.err)
			}
			return got.answer
		case <-ctx.Done():
			t.Fatal("press did not return")
		}
		return nil
	}
	if answer := press("https://games.example/lumber?u=1"); answer.URL != "https://games.example/lumber?u=1" {
		t.Fatalf("https answer = %+v", answer)
	}
	if answer := press("http://games.example/lumber"); answer.URL != "" || answer.Flags.Has(2) {
		t.Fatalf("http answer kept its URL: %+v", answer)
	}

	// A message without a game is not a game button.
	plain, err := fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "hi", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_ = plain
	plainUser := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID)
	_, err = fixture.router.onMessagesGetBotCallbackAnswer(WithUserID(fixture.ctx, fixture.owner.ID), &tg.MessagesGetBotCallbackAnswerRequest{
		Game: true, Peer: &tg.InputPeerUser{UserID: fixture.bot.ID, AccessHash: fixture.bot.AccessHash}, MsgID: plainUser.ID,
	})
	if !tgerr.Is(err, "MESSAGE_ID_INVALID") {
		t.Fatalf("press on text err = %v, want MESSAGE_ID_INVALID", err)
	}
}

func TestBotAPISetGameScorePrivate(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	createTestGame(t, fixture, "lumber")
	sent, err := fixture.router.BotAPISendGame(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "lumber", nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	edited, err := fixture.router.BotAPISetGameScore(fixture.ctx, fixture.bot.ID, fixture.owner.ID, 120, false, false, fixture.owner.ID, sent.ID, nil)
	if err != nil {
		t.Fatalf("setGameScore: %v", err)
	}
	if edited.ID != sent.ID || edited.Body != "1. Owner — 120" || !edited.Media.IsGame() {
		t.Fatalf("edited = id %d body %q", edited.ID, edited.Body)
	}
	// The owner's chat got the "scored" service message as a reply.
	service := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID)
	action, ok := tgMessageServiceAction(service).(*tg.MessageActionGameScore)
	if !ok || action.Score != 120 || service.ReplyTo == nil || service.ReplyTo.MessageID <= 0 {
		t.Fatalf("service = %+v action=%#v", service, tgMessageServiceAction(service))
	}

	_, err = fixture.router.BotAPISetGameScore(fixture.ctx, fixture.bot.ID, fixture.owner.ID, 100, false, false, fixture.owner.ID, sent.ID, nil)
	wantBotAPIErr(t, "lower score", err, "BOT_SCORE_NOT_MODIFIED")
	_, err = fixture.router.BotAPISetGameScore(fixture.ctx, fixture.bot.ID, fixture.owner.ID, 120, false, false, fixture.owner.ID, sent.ID, nil)
	wantBotAPIErr(t, "equal score", err, "BOT_SCORE_NOT_MODIFIED")
	forced, err := fixture.router.BotAPISetGameScore(fixture.ctx, fixture.bot.ID, fixture.owner.ID, 90, true, true, fixture.owner.ID, sent.ID, nil)
	if err != nil || forced.Body != "1. Owner — 120" {
		t.Fatalf("forced without edit = %q, %v (text must stay)", forced.Body, err)
	}
	rows, users, err := fixture.router.BotAPIGetGameHighScores(fixture.ctx, fixture.bot.ID, fixture.owner.ID, fixture.owner.ID, sent.ID, nil)
	if err != nil || len(rows) != 1 || rows[0].Score != 90 || rows[0].Position != 1 || len(users) != 1 {
		t.Fatalf("high scores = %+v %+v %v", rows, users, err)
	}

	// Somebody else's score in the owner's private chat is refused.
	stranger, err := fixture.users.Create(fixture.ctx, domain.User{AccessHash: 3, Phone: "15550008199", FirstName: "Stranger"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fixture.router.BotAPISetGameScore(fixture.ctx, fixture.bot.ID, stranger.ID, 5, false, false, fixture.owner.ID, sent.ID, nil)
	wantBotAPIErr(t, "stranger", err, "USER_ID_INVALID")
	// A message that is not a game.
	text, _ := fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "hi", nil, nil, domain.BotAPISendOptions{})
	_, err = fixture.router.BotAPISetGameScore(fixture.ctx, fixture.bot.ID, fixture.owner.ID, 5, false, false, fixture.owner.ID, text.ID, nil)
	wantBotAPIErr(t, "not a game", err, "MESSAGE_ID_INVALID")
}

func TestMTProtoGameScoresInSupergroup(t *testing.T) {
	fixture, _, groupID := newMsgsFixture(t)
	game := createTestGame(t, fixture, "lumber")
	sent, err := fixture.router.BotAPISendGame(fixture.ctx, fixture.bot.ID, groupID, "lumber", nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	botCtx := WithUserID(fixture.ctx, fixture.bot.ID)
	peer := &tg.InputPeerChannel{ChannelID: fixture.channel.ID, AccessHash: fixture.channel.AccessHash}
	owner := &tg.InputUser{UserID: fixture.owner.ID, AccessHash: fixture.owner.AccessHash}
	if _, err := fixture.router.onMessagesSetGameScore(botCtx, &tg.MessagesSetGameScoreRequest{
		Peer: peer, ID: sent.ID, UserID: owner, Score: 42, EditMessage: true,
	}); err != nil {
		t.Fatalf("setGameScore: %v", err)
	}
	history, err := fixture.channels.GetMessages(fixture.ctx, fixture.owner.ID, fixture.channel.ID, []int{sent.ID, sent.ID + 1})
	if err != nil || len(history.Messages) != 2 {
		t.Fatalf("history = %+v %v", history.Messages, err)
	}
	gameMsg, service := history.Messages[0], history.Messages[1]
	if gameMsg.ID != sent.ID {
		gameMsg, service = service, gameMsg
	}
	if gameMsg.Body != "1. Owner — 42" {
		t.Fatalf("game text = %q", gameMsg.Body)
	}
	if service.Action == nil || service.Action.Type != domain.ChannelActionGameScore || service.Action.GameScore != 42 ||
		service.Action.GameID != game.ID || service.SenderUserID != fixture.owner.ID || service.ReplyTo == nil || service.ReplyTo.MessageID != sent.ID {
		t.Fatalf("service = %+v action=%+v", service, service.Action)
	}
	if wire, ok := tgChannelMessageAction(*service.Action).(*tg.MessageActionGameScore); !ok || wire.Score != 42 {
		t.Fatalf("wire action = %#v", tgChannelMessageAction(*service.Action))
	}
	if _, err := fixture.router.onMessagesSetGameScore(botCtx, &tg.MessagesSetGameScoreRequest{
		Peer: peer, ID: sent.ID, UserID: owner, Score: 41,
	}); !tgerr.Is(err, "BOT_SCORE_NOT_MODIFIED") {
		t.Fatalf("lower err = %v", err)
	}
	scores, err := fixture.router.onMessagesGetGameHighScores(botCtx, &tg.MessagesGetGameHighScoresRequest{Peer: peer, ID: sent.ID, UserID: owner})
	if err != nil || len(scores.Scores) != 1 || scores.Scores[0].Score != 42 || scores.Scores[0].Pos != 1 || len(scores.Users) != 1 {
		t.Fatalf("high scores = %+v %v", scores, err)
	}
	// A member who is not in the group is refused; a user can't set scores.
	stranger, _ := fixture.users.Create(fixture.ctx, domain.User{AccessHash: 3, Phone: "15550008198", FirstName: "Stranger"})
	if _, err := fixture.router.onMessagesSetGameScore(botCtx, &tg.MessagesSetGameScoreRequest{
		Peer: peer, ID: sent.ID, UserID: &tg.InputUser{UserID: stranger.ID, AccessHash: stranger.AccessHash}, Score: 1,
	}); !tgerr.Is(err, "USER_ID_INVALID") {
		t.Fatalf("stranger err = %v", err)
	}
}

func TestBotAPIInlineGameResult(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	createTestGame(t, fixture, "lumber")
	resolved, err := fixture.router.BotAPIResolveInlineResult(fixture.ctx, fixture.bot.ID, domain.BotAPIInlineResult{Result: domain.BotInlineResult{
		ID: "g1", Type: "game", Media: &domain.MessageMedia{Kind: domain.MessageMediaKindGame, Game: &domain.MessageGame{ShortName: "lumber"}},
	}})
	if err != nil || !resolved.Media.IsGame() || resolved.Media.Game.Title != "Lumberjack" || !domain.ReplyMarkupHasGameButton(resolved.ReplyMarkup) {
		t.Fatalf("resolved = %+v, %v", resolved, err)
	}
	wire, ok := tgBotInlineResult(resolved).(*tg.BotInlineMediaResult)
	if !ok || wire.Type != "game" || wire.Title != "Lumberjack" || wire.Photo == nil {
		t.Fatalf("wire = %#v", tgBotInlineResult(resolved))
	}
	_, err = fixture.router.BotAPIResolveInlineResult(fixture.ctx, fixture.bot.ID, domain.BotAPIInlineResult{Result: domain.BotInlineResult{
		ID: "g2", Type: "game", Media: &domain.MessageMedia{Kind: domain.MessageMediaKindGame, Game: &domain.MessageGame{ShortName: "nope"}},
	}})
	wantBotAPIErr(t, "unknown inline game", err, "GAME_SHORT_NAME_INVALID")

	// MTProto setInlineBotResults with inputBotInlineResultGame.
	mt, err := fixture.router.domainInlineResultFromTG(fixture.ctx, fixture.bot.ID, &tg.InputBotInlineResultGame{
		ID: "g3", ShortName: "lumber", SendMessage: &tg.InputBotInlineMessageGame{},
	})
	if err != nil || !mt.Media.IsGame() || mt.Type != "game" {
		t.Fatalf("mtproto inline game = %+v, %v", mt, err)
	}
}

func TestBotAPIInlineGameScore(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	game := createTestGame(t, fixture, "lumber")
	// The owner shares the game into the chat with the bot: a via_bot
	// message the bot reaches by inline message id.
	ctx := WithUserID(fixture.ctx, fixture.owner.ID)
	if _, err := fixture.router.onMessagesSendMedia(ctx, &tg.MessagesSendMediaRequest{
		Peer:     &tg.InputPeerUser{UserID: fixture.bot.ID, AccessHash: fixture.bot.AccessHash},
		Media:    &tg.InputMediaGame{ID: &tg.InputGameID{ID: game.ID, AccessHash: game.AccessHash}},
		RandomID: 6161,
	}); err != nil {
		t.Fatal(err)
	}
	shared := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID)
	inlineID, ok := fixture.router.inputInlineMessageIDForPrivateMessage(fixture.bot.ID, shared).(*tg.InputBotInlineMessageID64)
	if !ok {
		t.Fatal("no inline id")
	}
	id := domainInlineMessageID(inlineID)
	if _, err := fixture.router.BotAPISetGameScore(fixture.ctx, fixture.bot.ID, fixture.owner.ID, 7, false, false, 0, 0, id); err != nil {
		t.Fatalf("inline setGameScore: %v", err)
	}
	after := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID)
	if after.ID != shared.ID || after.Body != "1. Owner — 7" {
		t.Fatalf("inline game after score = id %d body %q (no service message for inline games)", after.ID, after.Body)
	}
	rows, _, err := fixture.router.BotAPIGetGameHighScores(fixture.ctx, fixture.bot.ID, fixture.owner.ID, 0, 0, id)
	if err != nil || len(rows) != 1 || rows[0].Score != 7 {
		t.Fatalf("inline high scores = %+v %v", rows, err)
	}
}

func waitForNewGameCallback(t *testing.T, ctx context.Context, router *Router, botID int64, seen map[int64]bool) domain.UpdateEvent {
	t.Helper()
	for {
		events, err := router.BotAPIUpdates(ctx, botID, 0)
		if err != nil {
			t.Fatalf("BotAPIUpdates: %v", err)
		}
		for _, event := range events {
			if event.Type == domain.UpdateEventBotCallbackQuery && event.BotCallbackQuery != nil && !seen[event.BotCallbackQuery.ID] {
				return event
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("game callback query did not reach the Bot API queue")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestMTProtoBotSendsOwnGameOnly(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	createTestGame(t, fixture, "lumber")
	botCtx := WithUserID(fixture.ctx, fixture.bot.ID)
	ownerPeer := &tg.InputPeerUser{UserID: fixture.owner.ID, AccessHash: fixture.owner.AccessHash}
	if _, err := fixture.router.onMessagesSendMedia(botCtx, &tg.MessagesSendMediaRequest{
		Peer:     ownerPeer,
		Media:    &tg.InputMediaGame{ID: &tg.InputGameShortName{BotID: &tg.InputUserSelf{}, ShortName: "lumber"}},
		RandomID: 7171,
	}); err != nil {
		t.Fatalf("bot sends own game: %v", err)
	}
	got := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID)
	if !got.Media.IsGame() || got.ViaBotID != 0 || got.ReplyMarkup == nil || got.ReplyMarkup.Inline[0][0].Type != domain.MarkupButtonGame {
		t.Fatalf("bot game = %+v via=%d markup=%+v", got.Media, got.ViaBotID, got.ReplyMarkup)
	}
	// A keyboard that does not start with the game button is refused.
	_, err := fixture.router.onMessagesSendMedia(botCtx, &tg.MessagesSendMediaRequest{
		Peer:        ownerPeer,
		Media:       &tg.InputMediaGame{ID: &tg.InputGameShortName{BotID: &tg.InputUserSelf{}, ShortName: "lumber"}},
		RandomID:    7172,
		ReplyMarkup: &tg.ReplyInlineMarkup{Rows: []tg.KeyboardInlineButtonRow{{Buttons: []tg.KeyboardInlineButton{{Text: "x", Type: &tg.InlineButtonTypeURL{URL: "https://example.com"}}}}}},
	})
	if !tgerr.Is(err, "REPLY_MARKUP_GAME_EMPTY") {
		t.Fatalf("bad keyboard err = %v, want REPLY_MARKUP_GAME_EMPTY", err)
	}
	// Another bot's game is refused.
	other, _, err := fixture.router.deps.Bots.CreateBot(fixture.ctx, fixture.owner.ID, "Other", "other_game_bot")
	if err != nil {
		t.Fatalf("create other bot: %v", err)
	}
	_, err = fixture.router.onMessagesSendMedia(WithUserID(fixture.ctx, other.ID), &tg.MessagesSendMediaRequest{
		Peer:     ownerPeer,
		Media:    &tg.InputMediaGame{ID: &tg.InputGameShortName{BotID: &tg.InputUser{UserID: fixture.bot.ID, AccessHash: fixture.bot.AccessHash}, ShortName: "lumber"}},
		RandomID: 7173,
	})
	if !tgerr.Is(err, "GAME_BOT_INVALID") {
		t.Fatalf("foreign game err = %v, want GAME_BOT_INVALID", err)
	}
}
